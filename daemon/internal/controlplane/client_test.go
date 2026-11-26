package controlplane_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

func TestFetchMeta(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/meta" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"product":"podgents","api_version":"v1","schema_version":"v1",
			"instance_mode":"self_hosted","locales":["zh-CN","en"],"default_locale":"en",
			"features":{"password_login":true},
			"support":{"min_daemon_version":"0.2.0","min_web_version":"0.1.0"},
			"limits":{"event_replay_max":2000}
		}`))
	}))
	defer server.Close()

	client := controlplane.New(server.URL+"/", "", 2*time.Second)
	meta, err := client.FetchMeta(context.Background())
	if err != nil {
		t.Fatalf("fetch meta: %v", err)
	}
	if meta.InstanceMode != "self_hosted" || meta.Support.MinDaemonVersion != "0.2.0" {
		t.Fatalf("meta = %+v", meta)
	}
	if meta.Compliant("0.1.0") {
		t.Error("daemon 0.1.0 must be below the announced minimum 0.2.0")
	}
	if !meta.Compliant("0.2.1") {
		t.Error("daemon 0.2.1 should satisfy minimum 0.2.0")
	}
	if !meta.Compliant("0.2.0.1") {
		t.Error("daemon 0.2.0.1 should satisfy minimum 0.2.0")
	}
	if meta.Compliant("0.1.9.9") {
		t.Error("daemon 0.1.9.9 must remain below minimum 0.2.0")
	}
}

func TestIsSemver(t *testing.T) {
	for _, value := range []string{"0.1.0", "1.2.3-beta.1", "v2.0.0", "0.1", "0.1.2.6"} {
		if !controlplane.IsSemver(value) {
			t.Errorf("%q should be semver-comparable", value)
		}
	}
	for _, value := range []string{"d0813ca", "d0813ca-dirty", "dev", "", "1.x.0"} {
		if controlplane.IsSemver(value) {
			t.Errorf("%q must not be treated as semver", value)
		}
	}
}

func TestUnsupportedAPIVersionIsRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"api_version":"v2","support":{}}`))
	}))
	defer server.Close()

	client := controlplane.New(server.URL, "", 2*time.Second)
	if _, err := client.FetchMeta(context.Background()); err == nil {
		t.Fatal("daemon must reject an unknown control-plane api version instead of guessing")
	}
}

func TestErrorEnvelopeIsDecoded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"workspace_scope_mismatch","message_key":"error.workspace_scope_mismatch","schema_version":"v1","retryable":false,"request_id":"req-1","trace_id":"trace-1"}}`))
	}))
	defer server.Close()

	client := controlplane.New(server.URL, "token", 2*time.Second)
	_, err := client.FetchMeta(context.Background())
	var contractErr *controlplane.Error
	if !errors.As(err, &contractErr) {
		t.Fatalf("expected contract error, got %v", err)
	}
	if contractErr.Code != "workspace_scope_mismatch" || contractErr.Retryable {
		t.Fatalf("error = %+v", contractErr)
	}
	if contractErr.RequestID != "req-1" {
		t.Errorf("request id = %s", contractErr.RequestID)
	}
}

func TestNonJSONErrorFallsBackToUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("bad gateway"))
	}))
	defer server.Close()

	client := controlplane.New(server.URL, "", 2*time.Second)
	_, err := client.FetchMeta(context.Background())
	var contractErr *controlplane.Error
	if !errors.As(err, &contractErr) {
		t.Fatalf("expected contract error, got %v", err)
	}
	if contractErr.Code != "unavailable" {
		t.Errorf("code = %s", contractErr.Code)
	}
}

// TestControlAndAttachmentEndpoints covers executor control and attachment retrieval:
// paths, machine credentials, query params and binary streams follow the contract; attachments are not JSON.
func TestControlAndAttachmentEndpoints(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer machine-token" {
			t.Errorf("authorization = %q", got)
		}
		switch r.URL.Path {
		case "/api/v1/machines/runs/run-1/control":
			if r.URL.Query().Get("attempt_id") != "attempt-1" {
				t.Errorf("attempt_id query = %q", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"run_state":"running","cancel_requested":true}`))
		case "/api/v1/machines/runs/run-1/attachments/file-1":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("\x89PNG"))
		case "/api/v1/machines/runs/run-1/attachments/missing":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message_key":"error.not_found","retryable":false,"schema_version":"v1","details":{}}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := controlplane.New(server.URL+"/", "machine-token", 2*time.Second)
	control, err := client.Control(context.Background(), "run-1", "attempt-1")
	if err != nil {
		t.Fatalf("control: %v", err)
	}
	if !control.CancelRequested || control.RunState != "running" {
		t.Fatalf("control = %+v", control)
	}

	body, contentType, err := client.OpenAttachment(context.Background(), "run-1", "file-1")
	if err != nil {
		t.Fatalf("open attachment: %v", err)
	}
	payload, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read attachment: %v", err)
	}
	_ = body.Close()
	if contentType != "image/png" || string(payload) != "\x89PNG" {
		t.Fatalf("attachment = %q (%s)", payload, contentType)
	}

	if _, _, err := client.OpenAttachment(context.Background(), "run-1", "missing"); err == nil {
		t.Fatal("missing attachment must return an error the executor can report")
	} else if controlplane.ReasonOf(err) == "not_allowed" {
		t.Fatalf("unexpected reason: %v", err)
	}
}

