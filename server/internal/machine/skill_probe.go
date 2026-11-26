// Runtime skill probing.
//
// Design: the skill list is not reported with heartbeats. The control plane
// triggers a probe when needed (opening the import dialog, the agent skills
// page, importing a single skill), and the Daemon claims the request through
// an independent lightweight poll, then reports a snapshot after scanning the
// local tool skill directories.
//
//   - When idle the Daemon performs a single empty poll (no request returns
//     requested=false) and sends no skill content;
//   - Snapshots have a freshness window, so reopening a page does not make the
//     machine rescan every time;
//   - When the cache is stale, the read endpoint triggers a probe and waits
//     briefly for the report; on timeout it returns the previous snapshot
//     (the UI shows "probing").
package machine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	// SkillProbeFreshAfter is the snapshot freshness window; reads after it expires trigger a new probe.
	SkillProbeFreshAfter = 60 * time.Second
	// SkillProbeWait is the maximum time the read endpoint waits for a Daemon report; on timeout it returns the previous snapshot.
	SkillProbeWait = 8 * time.Second
	// SkillProbePoll is the poll interval while waiting for a report.
	SkillProbePoll = 250 * time.Millisecond
	// maxProbePaths is the maximum number of skills whose content is attached to one probe.
	maxProbePaths = 20
)

// SkillProbeClaim is the result of a Daemon claiming a probe request.
// A non-empty Paths means the report must include the content of those skills
// (when importing a single skill).
type SkillProbeClaim struct {
	Requested bool     `json:"requested"`
	Paths     []string `json:"paths,omitempty"`
}

// SkillProbeReport is the probe result reported by the Daemon: runtime skills plus the runtime MCP list.
type SkillProbeReport struct {
	Skills     []RuntimeSkill     `json:"skills"`
	MCPServers []RuntimeMCPServer `json:"mcp_servers,omitempty"`
}

// RequestSkillProbe marks the machine as having a pending probe request and
// records the paths whose content is needed.
// Repeated requests keep the earliest request time and union the paths.
func (s *Service) RequestSkillProbe(ctx context.Context, workspaceID, machineID string, paths ...string) error {
	if _, err := uuid.Parse(machineID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	clean, err := normalizeProbePaths(paths)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE machines
		SET skill_probe_requested_at = COALESCE(skill_probe_requested_at, now()),
		    skill_probe_paths = CASE WHEN cardinality($3::text[]) = 0 THEN skill_probe_paths ELSE (
		        SELECT coalesce(jsonb_agg(DISTINCT path), '[]'::jsonb)
		        FROM unnest(
		            ARRAY(SELECT jsonb_array_elements_text(skill_probe_paths)) || $3::text[]
		        ) AS path
		    ) END
		WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`, workspaceID, machineID, clean)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return nil
}

// normalizeProbePaths limits the count and length of requested content paths; content is fetched only by explicit path.
func normalizeProbePaths(paths []string) ([]string, error) {
	out := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, raw := range paths {
		path := strings.TrimSpace(raw)
		if path == "" {
			continue
		}
		if len([]rune(path)) > maxRuntimeSkillPath {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "path"})
		}
		if seen[path] {
			continue
		}
		if len(out) >= maxProbePaths {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "paths"})
		}
		seen[path] = true
		out = append(out, path)
	}
	return out, nil
}

// ClaimSkillProbe lets the Daemon claim a pending probe; it returns
// requested=false when there is none.
// Credential validation matches the heartbeat: revoked or expired machines are
// rejected, and the Daemon uses that to delete its local registration.
func (s *Service) ClaimSkillProbe(ctx context.Context, machineToken string) (SkillProbeClaim, error) {
	credential, err := s.Authenticate(ctx, machineToken)
	if err != nil {
		return SkillProbeClaim{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SkillProbeClaim{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var rawPaths []byte
	err = tx.QueryRow(ctx, `
		SELECT skill_probe_paths FROM machines
		WHERE id = $1 AND workspace_id = $2 AND revoked_at IS NULL
		  AND skill_probe_requested_at IS NOT NULL
		FOR UPDATE`, credential.MachineID, credential.WorkspaceID).Scan(&rawPaths)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SkillProbeClaim{}, nil
		}
		return SkillProbeClaim{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	paths := []string{}
	if len(rawPaths) > 0 {
		_ = json.Unmarshal(rawPaths, &paths)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE machines SET skill_probe_requested_at = NULL, skill_probe_paths = '[]'::jsonb
		WHERE id = $1 AND workspace_id = $2`, credential.MachineID, credential.WorkspaceID); err != nil {
		return SkillProbeClaim{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return SkillProbeClaim{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return SkillProbeClaim{Requested: true, Paths: paths}, nil
}

// ReportSkillProbe stores the snapshot reported by the Daemon, replacing the whole list with only the skills found by this probe.
func (s *Service) ReportSkillProbe(ctx context.Context, machineToken string, in SkillProbeReport) error {
	credential, err := s.Authenticate(ctx, machineToken)
	if err != nil {
		return err
	}
	skills, err := normalizeRuntimeSkills(in.Skills)
	if err != nil {
		return err
	}
	previous, _, err := s.RuntimeSkillSnapshot(ctx, credential.WorkspaceID, credential.MachineID)
	if err != nil {
		var apiErr v1.APIError
		if errors.As(err, &apiErr) && apiErr.Code == v1.ErrNotFound {
			return err
		}
		previous = nil
	}
	merged := mergeRuntimeSkills(previous, skills, s.now())
	payload, err := json.Marshal(merged)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	mcpServers, err := normalizeRuntimeMCPServers(in.MCPServers)
	if err != nil {
		return err
	}
	mcpPayload, err := json.Marshal(mcpServers)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE machines
		SET runtime_skills = $3, runtime_mcp_servers = $4, runtime_skills_probed_at = now(),
		    skill_probe_requested_at = NULL, updated_at = now()
		WHERE id = $1 AND workspace_id = $2 AND revoked_at IS NULL`,
		credential.MachineID, credential.WorkspaceID, payload, mcpPayload); err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return nil
}

// RuntimeMCPServer is an MCP server discovered on the machine (non-secret).
type RuntimeMCPServer struct {
	Tool      string `json:"tool"`
	Name      string `json:"name"`
	Transport string `json:"transport,omitempty"`
	Source    string `json:"source,omitempty"`
}

const (
	maxRuntimeMCPServers    = 100
	maxRuntimeMCPServerName = 120
)

// normalizeRuntimeMCPServers validates and normalizes the reported MCP list; duplicates are deduplicated by tool+name.
func normalizeRuntimeMCPServers(items []RuntimeMCPServer) ([]RuntimeMCPServer, error) {
	if len(items) > maxRuntimeMCPServers {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "mcp_servers"})
	}
	seen := make(map[string]bool, len(items))
	out := make([]RuntimeMCPServer, 0, len(items))
	for _, item := range items {
		tool := strings.TrimSpace(item.Tool)
		if !knownTools[tool] {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "mcp_servers.tool"})
		}
		name := strings.TrimSpace(item.Name)
		if name == "" || len([]rune(name)) > maxRuntimeMCPServerName {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "mcp_servers.name"})
		}
		key := tool + "\u0000" + name
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, RuntimeMCPServer{
			Tool: tool, Name: name,
			Transport: strings.TrimSpace(item.Transport),
			Source:    strings.TrimSpace(item.Source),
		})
	}
	return out, nil
}

// RuntimeMCPServers returns the MCP servers found by the machine's latest probe (non-secret only).
func (s *Service) RuntimeMCPServers(ctx context.Context, workspaceID, machineID string) ([]RuntimeMCPServer, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	// The MCP list is reported in the same probe as the skill list: probe on demand first when the cache is stale.
	if _, _, err := s.ProbeRuntimeSkills(ctx, workspaceID, machineID); err != nil {
		var apiErr v1.APIError
		if errors.As(err, &apiErr) && apiErr.Code == v1.ErrNotFound {
			return nil, err
		}
	}
	var raw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT runtime_mcp_servers FROM machines
		WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`, workspaceID, machineID).Scan(&raw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	out := []RuntimeMCPServer{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_runtime_mcp"})
		}
	}
	if out == nil {
		out = []RuntimeMCPServer{}
	}
	return out, nil
}

// RuntimeSkillSnapshot reads the cached probe snapshot (with content) and its probe time.
func (s *Service) RuntimeSkillSnapshot(ctx context.Context, workspaceID, machineID string) ([]RuntimeSkill, *time.Time, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return nil, nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	var raw []byte
	var probedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT runtime_skills, runtime_skills_probed_at FROM machines
		WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`, workspaceID, machineID).Scan(&raw, &probedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return nil, nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	out := []RuntimeSkill{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, nil, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_runtime_skills"})
		}
	}
	if out == nil {
		out = []RuntimeSkill{}
	}
	if probedAt != nil {
		utc := probedAt.UTC()
		probedAt = &utc
	}
	return out, probedAt, nil
}

// ProbeRuntimeSkills returns the freshest possible skill metadata snapshot:
// when the cache is stale it triggers a probe and waits briefly for the report.
// A wait timeout is not an error: it returns the previous snapshot and probe
// time, and the UI indicates "probing".
func (s *Service) ProbeRuntimeSkills(ctx context.Context, workspaceID, machineID string) ([]RuntimeSkill, *time.Time, error) {
	skills, probedAt, err := s.RuntimeSkillSnapshot(ctx, workspaceID, machineID)
	if err != nil {
		return nil, nil, err
	}
	if probedAt != nil && s.now().Sub(*probedAt) < SkillProbeFreshAfter {
		return skills, probedAt, nil
	}
	return s.probeAndWait(ctx, workspaceID, machineID, nil)
}

// ProbeSkillContents requests the content for the given paths and waits for
// that report to complete.
// Content is only fetched by path when importing skills; regular probes carry
// no content. Paths are batched by maxProbePaths to keep each request small.
func (s *Service) ProbeSkillContents(ctx context.Context, workspaceID, machineID string, paths []string) error {
	clean, err := normalizeProbePaths(paths)
	if err != nil {
		return err
	}
	if len(clean) == 0 {
		return nil
	}
	for start := 0; start < len(clean); start += maxProbePaths {
		end := start + maxProbePaths
		if end > len(clean) {
			end = len(clean)
		}
		if _, _, err := s.probeAndWait(ctx, workspaceID, machineID, clean[start:end]); err != nil {
			return err
		}
	}
	return nil
}

// probeAndWait triggers a probe and waits for the Daemon report; a non-empty paths requires the report to include content for those paths.
func (s *Service) probeAndWait(ctx context.Context, workspaceID, machineID string, paths []string) ([]RuntimeSkill, *time.Time, error) {
	skills, probedAt, err := s.RuntimeSkillSnapshot(ctx, workspaceID, machineID)
	if err != nil {
		return nil, nil, err
	}
	if err := s.RequestSkillProbe(ctx, workspaceID, machineID, paths...); err != nil {
		return nil, nil, err
	}
	requestedAt := time.Now()
	deadline := requestedAt.Add(SkillProbeWait)
	for {
		next, nextProbedAt, err := s.RuntimeSkillSnapshot(ctx, workspaceID, machineID)
		if err == nil {
			skills, probedAt = next, nextProbedAt
			if probedAt != nil && probedAt.After(requestedAt) {
				return skills, probedAt, nil
			}
		}
		if time.Now().After(deadline) {
			return skills, probedAt, nil
		}
		select {
		case <-ctx.Done():
			return skills, probedAt, nil
		case <-time.After(SkillProbePoll):
		}
	}
}
