package cli_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func TestResolveEndpointPrecedence(t *testing.T) {
	cfg := cli.Config{ControlPlaneURL: "https://config.example", Token: "config-token"}
	env := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}

	endpoint := cli.ResolveEndpoint("", cfg, env(map[string]string{
		"PODGENTS_SERVER": "https://env.example",
	}))
	if endpoint.URL != "https://env.example" || endpoint.Token != "config-token" {
		t.Fatalf("env server should override config: %+v", endpoint)
	}

	endpoint = cli.ResolveEndpoint("https://flag.example/", cfg, env(map[string]string{
		"PODGENTS_SERVER": "https://env.example",
		"PODGENTS_TOKEN":  "env-token",
	}))
	if endpoint.URL != "https://flag.example" || endpoint.Token != "env-token" {
		t.Fatalf("flag server and env token should win: %+v", endpoint)
	}

	endpoint = cli.ResolveEndpoint("", cli.Config{}, nil)
	if endpoint.URL != "" || endpoint.Token != "" {
		t.Fatalf("empty inputs should stay empty: %+v", endpoint)
	}
}

func TestEveryMessageHasBothLanguages(t *testing.T) {
	for key := range cli.CatalogKeys() {
		for _, language := range []cli.Language{cli.LangZH, cli.LangEN} {
			text := cli.NewMessages(language).Msg(key)
			if strings.TrimSpace(text) == "" || strings.Contains(text, "cli.message.unavailable") {
				t.Fatalf("message %s missing %s text", key, language)
			}
		}
	}
}

func TestSessionAndMachineClient(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path+" idem="+r.Header.Get("Idempotency-Key"))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/auth/session":
			_, _ = w.Write([]byte(`{"user":{"id":"u1","display_name":"Lin","email":"lin@example.dev","locale":"zh-CN","timezone":"Asia/Shanghai"},"workspaces":[{"id":"ws-1","name":"甲","role":"superadmin","member_count":1}]}`))
		case r.URL.Path == "/api/v1/workspaces/ws-1/machines":
			_, _ = w.Write([]byte(`[{"id":"m1","name":"build-mac","os":"darwin","arch":"arm64","daemon_state":"online","registrations":[{"workspace_id":"ws-1","state":"active"}],"tools":[]}]`))
		case r.URL.Path == "/api/v1/workspaces/ws-1/machines/connect-tokens":
			if r.Header.Get("Idempotency-Key") == "" {
				t.Fatal("connect token must carry an Idempotency-Key")
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"tok","expires_at":"2026-11-04T10:00:00Z","install_command":"podgents-daemon enroll --server https://x --token tok"}`))
		case r.URL.Path == "/api/v1/workspaces/ws-1/machines/m1":
			if r.Header.Get("Idempotency-Key") == "" {
				t.Fatal("revoke must carry an Idempotency-Key")
			}
			_, _ = w.Write([]byte(`{"machine_id":"m1","state":"revoked","detail":"unbound"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := cli.NewClient(server.URL, "token")
	session, err := client.Session(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if session.User.ID != "u1" || len(session.Workspaces) != 1 {
		t.Fatalf("unexpected session: %+v", session)
	}
	machines, err := client.ListMachines(context.Background(), "ws-1")
	if err != nil || len(machines) != 1 || machines[0].DaemonState != "online" {
		t.Fatalf("machines = %+v (%v)", machines, err)
	}
	token, err := client.CreateConnectToken(context.Background(), "ws-1")
	if err != nil || token.Token != "tok" || token.ExpiresAt.IsZero() {
		t.Fatalf("token = %+v (%v)", token, err)
	}
	revoked, err := client.RevokeMachine(context.Background(), "ws-1", "m1")
	if err != nil || revoked["state"] != "revoked" {
		t.Fatalf("revoke = %+v (%v)", revoked, err)
	}
	if len(paths) != 4 {
		t.Fatalf("unexpected requests: %v", paths)
	}
}

func TestMachineJSONKeysAreStable(t *testing.T) {
	payload, err := json.Marshal(cli.Machine{ID: "m1", Name: "mac", OS: "darwin", Arch: "arm64", DaemonState: "online"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"id"`, `"name"`, `"os"`, `"arch"`, `"daemon_state"`, `"tools"`, `"registrations"`} {
		if !strings.Contains(string(payload), key) {
			t.Fatalf("machine JSON missing %s: %s", key, payload)
		}
	}
}
