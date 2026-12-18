package app

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	binaryConflictKeepOurs   = "__podgents_binary__:ours"
	binaryConflictKeepTheirs = "__podgents_binary__:theirs"
)

// ResolveDeployConflict stores user-resolved file contents for the conflicting branch and resumes the build.
func (s *Service) ResolveDeployConflict(ctx context.Context, workspaceID, appID, deployID, actorUserID string,
	in ResolveConflictInput, meta RequestMeta) (Deploy, error) {
	if _, err := uuid.Parse(deployID); err != nil {
		return Deploy{}, errNotFound("")
	}
	if len(in.Files) == 0 {
		return Deploy{}, errInvalid("files", "resolutions_required")
	}
	item, err := s.Get(ctx, workspaceID, appID)
	if err != nil {
		return Deploy{}, err
	}
	if item.Git == nil {
		return Deploy{}, errUnavailable("app_source_missing")
	}
	machineID, _, err := s.resolveBuildMachine(ctx, workspaceID)
	if err != nil {
		return Deploy{}, err
	}

	var branch, buildID string
	if err := s.runTx(ctx, func(tx pgx.Tx) error {
		var (
			state, trunkBranch, trunkSHA          string
			mergeBranches                         []string
			headsRaw, conflictRaw, resolutionsRaw []byte
		)
		err := tx.QueryRow(ctx, `
			SELECT state, trunk_branch, trunk_sha, merge_branches, merge_heads, conflict, conflict_resolutions
			FROM app_deploys
			WHERE workspace_id = $1 AND app_id = $2 AND id = $3
			FOR UPDATE`, workspaceID, appID, deployID).Scan(
			&state, &trunkBranch, &trunkSHA, &mergeBranches, &headsRaw, &conflictRaw, &resolutionsRaw,
		)
		if sqlkit.IsNotFound(err) {
			return errNotFound("")
		}
		if err != nil {
			return errUnavailable("")
		}
		var conflict *MergeConflict
		if len(conflictRaw) > 0 {
			var parsed MergeConflict
			if json.Unmarshal(conflictRaw, &parsed) == nil {
				conflict = &parsed
			}
		}
		if state != "conflict" || conflict == nil {
			return errConflict("deploy_not_in_conflict")
		}
		branch = strings.TrimSpace(firstNonEmptyStr(in.Branch, conflict.Branch))
		if branch != conflict.Branch {
			return errInvalid("branch", "conflict_branch_mismatch")
		}
		for _, cf := range conflict.Files {
			content, ok := in.Files[cf.Path]
			if !ok {
				return errInvalid("files", "missing_resolution_for_"+cf.Path)
			}
			if cf.Binary {
				if content != binaryConflictKeepOurs && content != binaryConflictKeepTheirs {
					return errInvalid("files", "binary_conflict_requires_side_selection")
				}
				continue
			}
			if hasConflictMarkers(content) {
				return errInvalid("files", "conflict_markers_remaining")
			}
		}

		existingResolutions := sqlkit.UnmarshalJSONOr(resolutionsRaw, map[string]map[string]string{})
		resolutions := cloneNestedStringMap(existingResolutions)
		if resolutions[branch] == nil {
			resolutions[branch] = map[string]string{}
		}
		for path, content := range in.Files {
			resolutions[branch][path] = content
		}

		git := *item.Git
		git.Branch = firstNonEmptyStr(trunkBranch, item.TrunkBranch, item.Git.Branch, "main")
		git.Commit = ""
		git.ImageTag = "int-" + strings.ReplaceAll(deployID, "-", "")[:8]

		existingHeads := sqlkit.UnmarshalJSONOr(headsRaw, map[string]string{})
		resolvedTrunkSHA := firstNonEmptyStr(trunkSHA, conflict.TrunkSHA)
		mergeHeads := mergeStringMaps(existingHeads, conflict.MergeHeads)
		params := BuildParams{
			Kind: "build", Git: &git,
			Integration: &IntegrationSpec{
				TrunkBranch: git.Branch, TrunkSHA: resolvedTrunkSHA,
				MergeBranches: mergeBranches, MergeHeads: mergeHeads, ConflictResolutions: resolutions,
			},
		}
		buildID, err = s.queueBuildTx(ctx, tx, workspaceID, appID, actorUserID, machineID, params, "")
		if err != nil {
			return err
		}
		resRaw, _ := json.Marshal(resolutions)
		newHeadsRaw, _ := json.Marshal(mergeHeads)
		tag, err := tx.Exec(ctx, `
			UPDATE app_deploys
			SET state = 'building', build_id = $3, conflict = NULL, error = NULL,
			    trunk_sha = $4, merge_heads = $5, conflict_resolutions = $6,
			    finished_at = NULL, updated_at = $7
			WHERE workspace_id = $1 AND id = $2 AND state = 'conflict'`,
			workspaceID, deployID, buildID, resolvedTrunkSHA, newHeadsRaw, resRaw, s.now())
		if err != nil {
			return errUnavailable("")
		}
		if tag.RowsAffected() == 0 {
			return errConflict("deploy_not_in_conflict")
		}
		return nil
	}); err != nil {
		return Deploy{}, err
	}

	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
		Action: "app.deploy.conflict_resolved", TargetKind: "app_deploy", TargetID: deployID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"branch": branch, "file_count": len(in.Files), "build_id": buildID},
	})
	return s.GetDeploy(ctx, workspaceID, appID, deployID)
}

// RetryDeploy creates a new deploy attempt using the same parameters and pinned integration heads if any.
func (s *Service) RetryDeploy(ctx context.Context, workspaceID, appID, deployID, actorUserID string,
	meta RequestMeta) (Deploy, error) {
	prev, err := s.GetDeploy(ctx, workspaceID, appID, deployID)
	if err != nil {
		return Deploy{}, err
	}
	if prev.State != "failed" && prev.State != "cancelled" && prev.State != "partial" {
		return Deploy{}, errConflict("deploy_not_retryable")
	}
	item, err := s.Get(ctx, workspaceID, appID)
	if err != nil {
		return Deploy{}, err
	}
	newID := s.newID()
	var params BuildParams
	commitSHA := prev.CommitSHA
	var platform string
	if prev.Mode == "image" {
		if item.Image == nil {
			return Deploy{}, errUnavailable("app_source_missing")
		}
		img := *item.Image
		if prev.ImageRef != "" {
			img.Reference = prev.ImageRef
		}
		if prev.Platform != "" {
			img.Platform = prev.Platform
		}
		platform = img.Platform
		params = BuildParams{Kind: "image", Image: &img}
	} else {
		if item.Git == nil {
			return Deploy{}, errUnavailable("app_source_missing")
		}
		git := *item.Git
		if prev.Mode == "integration" {
			git.Branch = firstNonEmptyStr(prev.TrunkBranch, item.TrunkBranch, item.Git.Branch, "main")
			git.Commit = ""
			git.ImageTag = "int-" + strings.ReplaceAll(newID, "-", "")[:8]
			commitSHA = ""
			params = BuildParams{
				Kind: "build", Git: &git,
				Integration: &IntegrationSpec{
					TrunkBranch: git.Branch, TrunkSHA: prev.TrunkSHA,
					MergeBranches: prev.MergeBranches, MergeHeads: prev.MergeHeads,
					ConflictResolutions: prev.ConflictResolutions,
				},
			}
		} else {
			git.Branch = firstNonEmptyStr(prev.Ref, item.TrunkBranch, item.Git.Branch)
			git.Commit = prev.CommitSHA
			params = BuildParams{Kind: "build", Git: &git}
		}
	}

	machineID, _, err := s.resolveBuildMachine(ctx, workspaceID)
	if err != nil {
		return Deploy{}, err
	}

	if err := s.runTx(ctx, func(tx pgx.Tx) error {
		buildID, err := s.queueBuildTx(ctx, tx, workspaceID, appID, actorUserID, machineID, params, commitSHA)
		if err != nil {
			return err
		}
		headsRaw, _ := json.Marshal(prev.MergeHeads)
		resRaw, _ := json.Marshal(prev.ConflictResolutions)
		branches := nonNilSlice(prev.MergeBranches)
		if _, err := tx.Exec(ctx, `
			INSERT INTO app_deploys (
				id, workspace_id, app_id, environment_id, mode, state, ref, commit_sha,
				trunk_branch, trunk_sha, merge_branches, merge_heads, image_ref, platform,
				conflict_resolutions, build_id, actor_kind, actor_id, trace_id, created_at, updated_at
			) VALUES (
				$1,$2,$3,$4,$5,'building',$6,$7,
				$8,$9,$10,$11,$12,$13,
				$14,$15,'user',$16,$17,$18,$18
			)`,
			newID, workspaceID, appID, prev.EnvironmentID, prev.Mode, prev.Ref, commitSHA,
			prev.TrunkBranch, prev.TrunkSHA, branches, headsRaw, prev.ImageRef, platform,
			resRaw, buildID, actorUserID, traceOr(meta.TraceID, meta.RequestID), s.now()); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return Deploy{}, err
	}
	return s.GetDeploy(ctx, workspaceID, appID, newID)
}

func normalizeBranchList(branches []string, trunk string) []string {
	out := make([]string, 0, len(branches))
	seen := map[string]bool{trunk: true}
	for _, raw := range branches {
		b := strings.TrimSpace(raw)
		if b == "" || seen[b] {
			continue
		}
		seen[b] = true
		out = append(out, b)
	}
	return out
}

func stripImageTagOrDigest(reference string) string {
	ref := strings.TrimSpace(reference)
	if at := strings.Index(ref, "@"); at >= 0 {
		return ref[:at]
	}
	if lastSlash, lastColon := strings.LastIndex(ref, "/"), strings.LastIndex(ref, ":"); lastColon > lastSlash {
		return ref[:lastColon]
	}
	return ref
}

func hasConflictMarkers(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "<<<<<<< ") || line == "=======" || strings.HasPrefix(line, ">>>>>>> ") {
			return true
		}
	}
	return false
}

func cloneNestedStringMap(in map[string]map[string]string) map[string]map[string]string {
	out := make(map[string]map[string]string, len(in))
	for k, v := range in {
		out[k] = cloneStringMap(v)
	}
	return out
}

func mergeStringMaps(base, overlay map[string]string) map[string]string {
	out := cloneStringMap(base)
	for k, v := range overlay {
		if strings.TrimSpace(v) != "" {
			out[k] = v
		}
	}
	return out
}
