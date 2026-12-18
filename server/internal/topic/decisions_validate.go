package topic

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

var (
	decisionStatusValues = map[string]bool{
		DecisionStatusActive:     true,
		DecisionStatusSuperseded: true,
		DecisionStatusReverted:   true,
	}
	decisionReferenceKinds = map[string]bool{
		"pull_request": true,
		"issue":        true,
		"commit":       true,
		"link":         true,
	}
	decisionPRPathPattern     = regexp.MustCompile(`(?i)/(?:pull|pulls|merge_requests|pull-requests)/\d+`)
	decisionIssuePathPattern  = regexp.MustCompile(`(?i)/issues/\d+`)
	decisionCommitPathPattern = regexp.MustCompile(`(?i)/commits?/[0-9a-f]{7,40}`)
)

func decisionViewerUserID(actor Actor) (string, error) {
	if actor.Kind == "agent" {
		if actor.ID == "" || actor.UserID == "" {
			return "", invalid("actor", "missing_original_user")
		}
		return actor.UserID, nil
	}
	if actor.Kind == "user" && actor.ID != "" {
		return actor.ID, nil
	}
	return "", invalid("actor", "missing_actor")
}

func (s *Service) validateDecisionActor(ctx context.Context, q sqlkit.Querier, workspaceID string, in ParticipantInput) (string, string, error) {
	kind := strings.TrimSpace(in.Kind)
	id := strings.TrimSpace(in.ID)
	if !participantKinds[kind] {
		return "", "", invalid("decided_by", "invalid_actor_kind")
	}
	if _, err := uuid.Parse(id); err != nil {
		return "", "", invalid("decided_by", "invalid_actor_id")
	}
	switch kind {
	case "user":
		role, err := memberRole(ctx, q, workspaceID, id)
		if err != nil {
			return "", "", err
		}
		if role == "" {
			return "", "", invalid("decided_by", "member_not_found")
		}
	case "agent":
		brief, err := loadAgentBrief(ctx, q, workspaceID, id)
		if err != nil || brief.Deleted {
			return "", "", invalid("decided_by", "agent_not_found")
		}
	}
	return kind, id, nil
}

func defaultDeciderFromSource(info sourceMessageInfo) (string, string, bool) {
	if (info.AuthorKind == "user" || info.AuthorKind == "agent") && info.AuthorID != "" {
		if _, err := uuid.Parse(info.AuthorID); err == nil {
			return info.AuthorKind, info.AuthorID, true
		}
	}
	if info.CausedBy != "" {
		if _, err := uuid.Parse(info.CausedBy); err == nil {
			return "user", info.CausedBy, true
		}
	}
	return "", "", false
}

func validateDecisionTitle(raw string) (string, error) {
	title := strings.TrimSpace(raw)
	if title == "" {
		return "", invalid("title", "title_required")
	}
	if hasControlChars(title) {
		return "", invalid("title", "invalid_control_chars")
	}
	if utf8.RuneCountInString(title) > maxDecisionTitle {
		return "", invalid("title", "title_too_long")
	}
	return title, nil
}

func validateDecisionRationale(raw string) (string, error) {
	rationale := strings.TrimSpace(raw)
	if utf8.RuneCountInString(rationale) > maxDecisionRationale {
		return "", invalid("rationale", "rationale_too_long")
	}
	return rationale, nil
}

func validateDecisionExcerpt(raw string) (string, error) {
	excerpt := strings.TrimSpace(raw)
	if utf8.RuneCountInString(excerpt) > maxDecisionExcerpt {
		return "", invalid("source_excerpt", "excerpt_too_long")
	}
	return excerpt, nil
}

func normalizeDecisionReferences(in []DecisionReference) ([]DecisionReference, error) {
	if len(in) == 0 {
		return []DecisionReference{}, nil
	}
	if len(in) > maxDecisionReferences {
		return nil, invalid("references", "too_many_references")
	}
	out := make([]DecisionReference, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, ref := range in {
		rawURL := strings.TrimSpace(ref.URL)
		if rawURL == "" {
			return nil, invalid("references", "reference_url_required")
		}
		if len(rawURL) > maxDecisionReferenceURL || hasControlChars(rawURL) {
			return nil, invalid("references", "invalid_reference_url")
		}
		parsed, err := url.Parse(rawURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, invalid("references", "invalid_reference_url")
		}
		if _, dup := seen[rawURL]; dup {
			continue
		}
		seen[rawURL] = struct{}{}

		title := strings.TrimSpace(ref.Title)
		if hasControlChars(title) || utf8.RuneCountInString(title) > maxDecisionReferenceTitle {
			return nil, invalid("references", "invalid_reference_title")
		}
		kind := strings.TrimSpace(ref.Kind)
		if kind == "" {
			kind = classifyDecisionReferenceKind(parsed.Path)
		} else if !decisionReferenceKinds[kind] {
			return nil, invalid("references", "invalid_reference_kind")
		}
		out = append(out, DecisionReference{URL: rawURL, Title: title, Kind: kind})
	}
	return out, nil
}

func classifyDecisionReferenceKind(path string) string {
	switch {
	case decisionPRPathPattern.MatchString(path):
		return "pull_request"
	case decisionIssuePathPattern.MatchString(path):
		return "issue"
	case decisionCommitPathPattern.MatchString(path):
		return "commit"
	default:
		return "link"
	}
}

func deriveDecisionExcerpt(body string) string {
	collapsed := strings.Join(strings.Fields(body), " ")
	if collapsed == "" {
		return ""
	}
	runes := []rune(collapsed)
	if len(runes) <= autoDecisionExcerpt {
		return collapsed
	}
	return strings.TrimSpace(string(runes[:autoDecisionExcerpt-1])) + "…"
}
