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
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	summary, err := s.Infra.GetKubeSummary(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "cluster_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleListKubeResources(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	q := r.URL.Query()
	list, err := s.Infra.ListKubeResources(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"),
		pathParam(r, "kind"),
		q.Get("namespace"),
		q.Get("label_selector"),
		q.Get("field_selector"),
	)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, list)
}

// canRevealKubeSecrets checks whether the caller may read unredacted Kubernetes Secret data.
// Uses s.can so Agent run credentials are checked against their actual grants (not bypassed by authorize),
// and additionally requires the secrets scope for delegated automation credentials.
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
	if !ok || !principal.IsAutomation() {
		return true
	}
	if principal.Credential.HasScope(scope) {
		return true
	}
	s.fail(w, r, codeForbidden, map[string]any{
		"reason": "scope_required", "required_scope": scope,
	})
	return false
}

// shouldRevealKubeSecrets normalizes the requested resource kind and enforces
// Secret read authorization for any casing of "secrets".
func (s *Server) shouldRevealKubeSecrets(r *http.Request, rawKind string) bool {
	if strings.ToLower(strings.TrimSpace(rawKind)) != "secrets" {
		return true
	}
	return s.canRevealKubeSecrets(r)
}

func (s *Server) handleGetKubeResource(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	q := r.URL.Query()
	kind := strings.ToLower(strings.TrimSpace(q.Get("kind")))
	revealSecrets := s.shouldRevealKubeSecrets(r, kind)
	principal, _ := principalFrom(r.Context())
	detail, err := s.Infra.GetKubeResource(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"),
		principal.UserID,
		kind,
		q.Get("namespace"),
		q.Get("name"),
		revealSecrets,
		requestMeta(r),
	)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleUpdateKubeResource(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermNodeManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.KubeResourceUpdateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if strings.ToLower(strings.TrimSpace(body.Kind)) == "secrets" {
		if !s.requireDelegatedScope(w, r, ScopeSecrets) {
			return
		}
	}
	principal, _ := principalFrom(r.Context())
	detail, err := s.Infra.UpdateKubeResource(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"),
		principal.UserID,
		body,
		requestMeta(r),
	)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleDeleteKubeResource(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermNodeManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	q := r.URL.Query()
	kind := q.Get("kind")
	if strings.ToLower(strings.TrimSpace(kind)) == "secrets" {
		if !s.requireDelegatedScope(w, r, ScopeSecrets) {
			return
		}
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Infra.DeleteKubeResource(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"),
		principal.UserID,
		kind,
		q.Get("namespace"),
		q.Get("name"),
		requestMeta(r),
	); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleApplyKubeYAML(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermNodeManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.KubeApplyInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	containsSecret, err := infra.YAMLContainsSecret(body.YAML)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if containsSecret {
		if !s.requireDelegatedScope(w, r, ScopeSecrets) {
			return
		}
	}
	principal, _ := principalFrom(r.Context())
	results, err := s.Infra.ApplyKubeYAML(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"),
		principal.UserID,
		body,
		requestMeta(r),
	)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) handleScaleKubeWorkload(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermNodeManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.KubeWorkloadScaleInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Infra.ScaleKubeWorkload(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"),
		principal.UserID,
		body,
		requestMeta(r),
	); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRestartKubeWorkload(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermNodeManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.KubeWorkloadRestartInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Infra.RestartKubeWorkload(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"),
		principal.UserID,
		body,
		requestMeta(r),
	); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCordonKubeNode(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermNodeManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.KubeNodeCordonInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Infra.SetKubeNodeSchedulable(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"),
		principal.UserID,
		body,
		requestMeta(r),
	); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCreateKubeNamespace(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermNodeManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.KubeNamespaceCreateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	created, err := s.Infra.CreateKubeNamespace(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"),
		principal.UserID,
		body,
		requestMeta(r),
	)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleTriggerKubeCronJob(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermNodeManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.KubeCronJobTriggerInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	job, err := s.Infra.TriggerKubeCronJob(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"),
		principal.UserID,
		body,
		requestMeta(r),
	)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, job)
}

func (s *Server) handleKubePodLogs(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermNodeManage, ""); err != nil {
		s.failErr(w, r, err)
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

	stream, err := s.Infra.OpenKubePodLogs(
		r.Context(),
		pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"),
		pathParam(r, "namespace"),
		pathParam(r, "pod"),
		q.Get("container"),
		tail,
		previous,
		timestamps,
		follow,
	)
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
		trimmed := strings.TrimSuffix(string(payload), "\n")
		if trimmed != "" {
			lines = strings.Split(trimmed, "\n")
		}
		setCorrelationHeaders(w, r)
		writeJSON(w, http.StatusOK, map[string]any{
			"lines":     lines,
			"truncated": len(payload) >= 4<<20,
		})
		return
	}

	// Stream live pod log lines as Server-Sent Events.
	setCorrelationHeaders(w, r)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.Flush()

	reader := bufio.NewReaderSize(stream, 64<<10)
	for {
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
