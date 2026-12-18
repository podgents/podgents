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
	wsID, _, ok := s.guard(w, r, s.Audit != nil, v1.PermAuditRead)
	if !ok {
		return
	}
	q := r.URL.Query()
	query := audit.Query{
		WorkspaceID:  wsID,
		ActorKind:    strings.TrimSpace(q.Get("actor_kind")),
		ActorID:      strings.TrimSpace(q.Get("actor_id")),
		Action:       strings.TrimSpace(q.Get("action")),
		ActionPrefix: strings.TrimSpace(q.Get("action_prefix")),
		TargetKind:   strings.TrimSpace(q.Get("target_kind")),
		TargetID:     strings.TrimSpace(q.Get("target_id")),
		Search:       strings.TrimSpace(q.Get("q")),
	}
	var err error
	if query.From, err = parseOptionalQueryTime(q.Get("from"), time.RFC3339Nano, "from"); err != nil {
		s.failErr(w, r, err)
		return
	}
	if query.To, err = parseOptionalQueryTime(q.Get("to"), time.RFC3339Nano, "to"); err != nil {
		s.failErr(w, r, err)
		return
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
	s.respondOK(w, r, page, err)
}
