package httpapi

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/infra"
)

func (s *Server) handleGetKubeSummary(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	summary, err := s.Infra.GetKubeSummary(r.Context(), wsID, pathParam(r, "cluster_id"))
	s.respondOK(w, r, summary, err)
}

func (s *Server) handleListKubeResources(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	q := r.URL.Query()
	list, err := s.Infra.ListKubeResources(r.Context(), wsID, pathParam(r, "cluster_id"),
		pathParam(r, "kind"), q.Get("namespace"), q.Get("label_selector"), q.Get("field_selector"))
	s.respondOK(w, r, list, err)
}

// canRevealKubeSecrets checks whether the caller may read unredacted Kubernetes Secret data.
func (s *Server) canRevealKubeSecrets(r *http.Request) bool {
	if !s.can(r, v1.PermNodeManage, "") {
		return false
	}
	if principal, ok := principalFrom(r.Context()); ok && principal.IsAutomation() {
		return principal.Credential.HasScope(ScopeSecrets)
	}
	return true
}

// requireDelegatedScope enforces an additional payload-dependent scope for delegated credentials.
func (s *Server) requireDelegatedScope(w http.ResponseWriter, r *http.Request, scope string) bool {
	principal, ok := principalFrom(r.Context())
	if !ok || !principal.IsAutomation() || principal.Credential.HasScope(scope) {
		return true
	}
	s.fail(w, r, codeForbidden, map[string]any{"reason": "scope_required", "required_scope": scope})
	return false
}

func (s *Server) shouldRevealKubeSecrets(r *http.Request, rawKind string) bool {
	if strings.ToLower(strings.TrimSpace(rawKind)) != "secrets" {
		return true
	}
	return s.canRevealKubeSecrets(r)
}

func (s *Server) handleGetKubeResource(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	q := r.URL.Query()
	kind := strings.ToLower(strings.TrimSpace(q.Get("kind")))
	detail, err := s.Infra.GetKubeResource(r.Context(), wsID, pathParam(r, "cluster_id"), principal.UserID,
		kind, q.Get("namespace"), q.Get("name"), s.shouldRevealKubeSecrets(r, kind), requestMeta(r))
	s.respondOK(w, r, detail, err)
}

func (s *Server) handleUpdateKubeResource(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermNodeManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.KubeResourceUpdateInput](s, w, r)
	if !ok {
		return
	}
	if strings.ToLower(strings.TrimSpace(body.Kind)) == "secrets" && !s.requireDelegatedScope(w, r, ScopeSecrets) {
		return
	}
	detail, err := s.Infra.UpdateKubeResource(r.Context(), wsID, pathParam(r, "cluster_id"), principal.UserID, body, requestMeta(r))
	s.respondOK(w, r, detail, err)
}

func (s *Server) handleDeleteKubeResource(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermNodeManage)
	if !ok {
		return
	}
	q := r.URL.Query()
	kind := q.Get("kind")
	if strings.ToLower(strings.TrimSpace(kind)) == "secrets" && !s.requireDelegatedScope(w, r, ScopeSecrets) {
		return
	}
	s.respondNoContent(w, r, s.Infra.DeleteKubeResource(r.Context(), wsID, pathParam(r, "cluster_id"),
		principal.UserID, kind, q.Get("namespace"), q.Get("name"), requestMeta(r)))
}

func (s *Server) handleApplyKubeYAML(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermNodeManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.KubeApplyInput](s, w, r)
	if !ok {
		return
	}
	containsSecret, err := infra.YAMLContainsSecret(body.YAML)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if containsSecret && !s.requireDelegatedScope(w, r, ScopeSecrets) {
		return
	}
	results, err := s.Infra.ApplyKubeYAML(r.Context(), wsID, pathParam(r, "cluster_id"), principal.UserID, body, requestMeta(r))
	s.respondOK(w, r, map[string]any{"results": results}, err)
}

func (s *Server) handleScaleKubeWorkload(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermNodeManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.KubeWorkloadScaleInput](s, w, r)
	if !ok {
		return
	}
	s.respondOK(w, r, map[string]any{"ok": true},
		s.Infra.ScaleKubeWorkload(r.Context(), wsID, pathParam(r, "cluster_id"), principal.UserID, body, requestMeta(r)))
}

func (s *Server) handleRestartKubeWorkload(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermNodeManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.KubeWorkloadRestartInput](s, w, r)
	if !ok {
		return
	}
	s.respondOK(w, r, map[string]any{"ok": true},
		s.Infra.RestartKubeWorkload(r.Context(), wsID, pathParam(r, "cluster_id"), principal.UserID, body, requestMeta(r)))
}

func (s *Server) handleCordonKubeNode(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermNodeManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.KubeNodeCordonInput](s, w, r)
	if !ok {
		return
	}
	s.respondOK(w, r, map[string]any{"ok": true},
		s.Infra.SetKubeNodeSchedulable(r.Context(), wsID, pathParam(r, "cluster_id"), principal.UserID, body, requestMeta(r)))
}

func (s *Server) handleCreateKubeNamespace(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermNodeManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.KubeNamespaceCreateInput](s, w, r)
	if !ok {
		return
	}
	created, err := s.Infra.CreateKubeNamespace(r.Context(), wsID, pathParam(r, "cluster_id"), principal.UserID, body, requestMeta(r))
	s.respondCreated(w, r, created, err)
}

func (s *Server) handleTriggerKubeCronJob(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermNodeManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.KubeCronJobTriggerInput](s, w, r)
	if !ok {
		return
	}
	job, err := s.Infra.TriggerKubeCronJob(r.Context(), wsID, pathParam(r, "cluster_id"), principal.UserID, body, requestMeta(r))
	s.respondCreated(w, r, job, err)
}

func (s *Server) handleKubePodLogs(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermNodeManage)
	if !ok {
		return
	}
	q := r.URL.Query()
	tail := 200
	if raw := strings.TrimSpace(q.Get("tail")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			tail = parsed
		}
	}
	previous := q.Get("previous") == "true" || q.Get("previous") == "1"
	timestamps := q.Get("timestamps") != "false" && q.Get("timestamps") != "0"
	follow := q.Get("follow") == "true" || q.Get("follow") == "1"
	if follow {
		var finish func()
		r, finish = s.streamRequest(w, r)
		defer finish()
	}

	stream, err := s.Infra.OpenKubePodLogs(r.Context(), wsID, pathParam(r, "cluster_id"),
		pathParam(r, "namespace"), pathParam(r, "pod"), q.Get("container"), tail, previous, timestamps, follow)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	defer func() { _ = stream.Close() }()

	if !follow {
		payload, readErr := io.ReadAll(io.LimitReader(stream, 4<<20))
		if readErr != nil {
			s.failErr(w, r, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "log_read_failed", "detail": readErr.Error()}))
			return
		}
		lines := []string{}
		if trimmed := strings.TrimSuffix(string(payload), "\n"); trimmed != "" {
			lines = strings.Split(trimmed, "\n")
		}
		s.respondJSON(w, r, http.StatusOK, map[string]any{"lines": lines, "truncated": len(payload) >= 4<<20})
		return
	}

	setCorrelationHeaders(w, r)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.Flush()

	reader := bufio.NewReaderSize(stream, 64<<10)
	for {
		if r.Context().Err() != nil {
			return
		}
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			clean := strings.TrimRight(line, "\r\n")
			encoded, _ := json.Marshal(map[string]string{"line": clean})
			if _, err := fmt.Fprintf(w, "data: %s\n\n", encoded); err != nil {
				return
			}
			_ = rc.Flush()
		}
		if readErr != nil {
			return
		}
	}
}
