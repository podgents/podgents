package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// handleListAuditLogs returns cursor-paginated audit records for the workspace.
func (s *Server) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	if s.Audit == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermAuditRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}

	q := r.URL.Query()
	query := audit.Query{
		WorkspaceID:  pathParam(r, "workspace_id"),
		ActorKind:    strings.TrimSpace(q.Get("actor_kind")),
		ActorID:      strings.TrimSpace(q.Get("actor_id")),
		Action:       strings.TrimSpace(q.Get("action")),
		ActionPrefix: strings.TrimSpace(q.Get("action_prefix")),
		TargetKind:   strings.TrimSpace(q.Get("target_kind")),
		TargetID:     strings.TrimSpace(q.Get("target_id")),
		Search:       strings.TrimSpace(q.Get("q")),
	}
	if raw := strings.TrimSpace(q.Get("from")); raw != "" {
		parsed, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			s.fail(w, r, codeInvalidArgument, map[string]any{"field": "from"})
			return
		}
		utc := parsed.UTC()
		query.From = &utc
	}
	if raw := strings.TrimSpace(q.Get("to")); raw != "" {
		parsed, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			s.fail(w, r, codeInvalidArgument, map[string]any{"field": "to"})
			return
		}
		utc := parsed.UTC()
		query.To = &utc
	}
	if query.From != nil && query.To != nil && query.From.After(*query.To) {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "from", "reason": "from_after_to"})
		return
	}
	if raw := strings.TrimSpace(q.Get("before_id")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed <= 0 {
			s.fail(w, r, codeInvalidArgument, map[string]any{"field": "before_id"})
			return
		}
		query.BeforeID = parsed
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 200 {
			s.fail(w, r, codeInvalidArgument, map[string]any{"field": "limit"})
			return
		}
		query.Limit = parsed
	}

	page, err := s.Audit.List(r.Context(), query)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, page)
}
