package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/shell"
	"github.com/podgents/podgents/server/internal/store"
)

// TestMachineShellProtocol exercises the machine-facing HTTP contract end to end: machine
// credential auth, claim, input ack, output, exit and the session state returned by the API.
func TestMachineShellProtocol(t *testing.T) {
	const schema = "podgents_shell_http_it"
	dsn := pgtest.DSN(t, schema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	workspaceID, userID, machineID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id,name) VALUES ($1,'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id,email,display_name) VALUES ($1,$2,'user')`,
		userID, userID[:8]+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state, last_seen_at)
		VALUES ($1,$2,'box','linux','arm64','online',now())`, machineID, workspaceID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	token := "shell-machine-token"
	digest := sha256.Sum256([]byte(token))
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_credentials (workspace_id, machine_id, token_hash)
		VALUES ($1,$2,$3)`, workspaceID, machineID, digest[:]); err != nil {
		t.Fatalf("seed credential: %v", err)
	}

	shellService := shell.New(pool, shell.Options{
		Logger:       slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
		OfflineAfter: time.Minute,
		ExecCredential: func(context.Context, string, string) (shell.ExecCredential, error) {
			return shell.ExecCredential{APIServer: "https://kube.example.test:6443", Token: "exec"}, nil
		},
	})
	server := New(config.Default(), nil, nil, nil, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	server.Machines = machine.New(pool, machine.Options{})
	server.Shell = shellService
	handler := server.Routes()

	session, err := shellService.Create(ctx, shell.CreateInput{
		Target:    shell.Target{Kind: shell.KindMachine, WorkspaceID: workspaceID, MachineID: machineID, MachineName: "box"},
		CreatedBy: userID, ActorKind: "user", ActorID: userID,
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	claim := doMachineRequest(t, handler, http.MethodPost, "/api/v1/machines/shells/claim", token, map[string]any{"wait_seconds": 1})
	var claimed struct {
		Session *struct {
			ID     string `json:"id"`
			Target string `json:"target"`
		} `json:"session"`
	}
	decode(t, claim, &claimed)
	if claimed.Session == nil || claimed.Session.ID != session.ID || claimed.Session.Target != "machine" {
		t.Fatalf("claim = %+v", claimed)
	}

	input := doMachineRequest(t, handler, http.MethodGet,
		"/api/v1/machines/shells/"+session.ID+"/input?after=0&wait=1", token, nil)
	var inputBody struct {
		Frames []shell.Frame `json:"frames"`
		State  string        `json:"state"`
	}
	decode(t, input, &inputBody)
	if inputBody.State != "claimed" || len(inputBody.Frames) != 0 {
		t.Fatalf("input = %+v", inputBody)
	}

	output := doMachineRequest(t, handler, http.MethodPost,
		"/api/v1/machines/shells/"+session.ID+"/output", token,
		map[string]any{"frames": []map[string]any{{"stream": "stdout", "payload": "aGk="}}})
	var outputBody struct {
		Accepted bool   `json:"accepted"`
		State    string `json:"state"`
	}
	decode(t, output, &outputBody)
	if !outputBody.Accepted || outputBody.State != "claimed" {
		t.Fatalf("output = %+v", outputBody)
	}

	exit := doMachineRequest(t, handler, http.MethodPost,
		"/api/v1/machines/shells/"+session.ID+"/exit", token,
		map[string]any{"exit_code": 0})
	if exit.Code != http.StatusNoContent {
		t.Fatalf("exit status = %d body=%s", exit.Code, exit.Body.String())
	}
	stored, err := shellService.Get(ctx, session.ID)
	if err != nil || stored.State != "closed" || stored.ExitCode == nil {
		t.Fatalf("stored session = %+v, %v", stored, err)
	}

	// Unknown machine token must not read sessions.
	unauthorized := doMachineRequest(t, handler, http.MethodGet,
		"/api/v1/machines/shells/"+session.ID+"/input?wait=0", "wrong-token", nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", unauthorized.Code)
	}
}

func TestPublicShellGatewayRoute(t *testing.T) {
	server := New(config.Config{}, nil, nil, nil, nil)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/shell/gateway", nil)
	server.Routes().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if !bytes.Contains(recorder.Body.Bytes(), []byte(`"enabled":false`)) {
		t.Fatalf("body = %s", recorder.Body.String())
	}
}

func doMachineRequest(t *testing.T, handler http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(payload)
	} else {
		reader = bytes.NewReader(nil)
	}
	request := httptest.NewRequest(method, path, reader)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Idempotency-Key", "test-"+uuid.NewString())
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func decode(t *testing.T, recorder *httptest.ResponseRecorder, target any) {
	t.Helper()
	if recorder.Code < 200 || recorder.Code >= 300 {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), target); err != nil {
		t.Fatalf("decode %s: %v", recorder.Body.String(), err)
	}
}
