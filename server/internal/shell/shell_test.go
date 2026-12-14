package shell

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

func TestParseTarget(t *testing.T) {
	cases := []struct {
		raw       string
		wantKind  string
		wantRef   string
		wantError bool
	}{
		{raw: "machine/build-01", wantKind: KindMachine, wantRef: "build-01"},
		{raw: "build-01", wantKind: KindMachine, wantRef: "build-01"},
		{raw: "pod/prod/apps/api:web", wantKind: KindPod, wantRef: "prod/apps/api"},
		{raw: "workspace/11111111-1111-1111-1111-111111111111/pod/prod/apps/api", wantKind: KindPod, wantRef: "prod/apps/api"},
		{raw: "pod/prod/Apps/api", wantError: true},
		{raw: "pod/prod/apps/api:Bad_Name", wantError: true},
		{raw: "machine/a/b", wantError: true},
		{raw: "workspace/not-a-uuid/machine/x", wantError: true},
		{raw: "", wantError: true},
	}
	for _, item := range cases {
		spec, err := parseTarget(item.raw)
		if item.wantError {
			if err == nil {
				t.Fatalf("%q: expected an error", item.raw)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%q: %v", item.raw, err)
		}
		if spec.kind != item.wantKind {
			t.Fatalf("%q: kind = %s, want %s", item.raw, spec.kind, item.wantKind)
		}
		gotRef := spec.machine
		if spec.kind == KindPod {
			gotRef = spec.cluster + "/" + spec.namespace + "/" + spec.pod
		}
		if gotRef != item.wantRef {
			t.Fatalf("%q: ref = %s, want %s", item.raw, gotRef, item.wantRef)
		}
	}
}

// TestSessionLifecycle exercises the real SQL: create, claim, input ack, output backlog, exit and close.
func TestSessionLifecycle(t *testing.T) {
	fixture := newShellFixture(t, "podgents_shell_lifecycle_it")
	ctx := context.Background()
	target := fixture.machineTarget(t, "box")

	session, err := fixture.service.Create(ctx, CreateInput{
		Target: target, Term: "xterm-256color", TTY: true, Cols: 120, Rows: 32,
		CreatedBy: fixture.userID, ActorKind: "user", ActorID: fixture.userID,
		ClientAddr: "127.0.0.1:1234",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if session.State != stateQueued {
		t.Fatalf("state = %s, want queued", session.State)
	}

	claim, err := fixture.service.Claim(ctx, fixture.machineID, fixture.workspaceID, time.Second)
	if err != nil || claim == nil {
		t.Fatalf("claim: %v %v", claim, err)
	}
	if claim.Session.ID != session.ID || claim.Session.Target.Kind != KindMachine {
		t.Fatalf("unexpected claim: %+v", claim.Session)
	}
	if claim.Credential != nil {
		t.Fatal("a machine session must not carry cluster credentials")
	}

	if _, err := fixture.service.AppendInput(ctx, session.ID, []InputFrame{
		{Stream: "stdin", Payload: []byte("echo hi\n")},
		{Stream: "resize", Payload: []byte(`{"cols":100,"rows":40}`)},
	}); err != nil {
		t.Fatalf("append input: %v", err)
	}
	input, err := fixture.service.Input(ctx, fixture.machineID, session.ID, 0, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("input: %v", err)
	}
	if len(input.Frames) != 2 || string(input.Frames[1].Payload) != `{"cols":100,"rows":40}` {
		t.Fatalf("input frames = %+v", input.Frames)
	}
	acked := input.Frames[len(input.Frames)-1].Seq
	next, err := fixture.service.Input(ctx, fixture.machineID, session.ID, acked, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("input after ack: %v", err)
	}
	if len(next.Frames) != 0 {
		t.Fatalf("acked frames were redelivered: %+v", next.Frames)
	}
	var remaining int
	if err := fixture.pool.QueryRow(ctx, `SELECT count(*) FROM shell_frames WHERE session_id = $1 AND direction = 'in'`, session.ID).Scan(&remaining); err != nil {
		t.Fatalf("count frames: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("acked input frames remain: %d", remaining)
	}

	output, err := fixture.service.AppendOutput(ctx, fixture.machineID, session.ID, []InputFrame{
		{Stream: "stdout", Payload: []byte("hi\n")},
	})
	if err != nil || !output.Accepted {
		t.Fatalf("append output: %+v %v", output, err)
	}
	batch, err := fixture.service.ReadOutput(ctx, session.ID, 0)
	if err != nil || len(batch.Frames) != 1 {
		t.Fatalf("read output: %+v %v", batch, err)
	}
	if err := fixture.service.AckOutput(ctx, session.ID, batch.Frames[0].Seq); err != nil {
		t.Fatalf("ack output: %v", err)
	}
	batch, _ = fixture.service.ReadOutput(ctx, session.ID, batch.Frames[0].Seq)
	if len(batch.Frames) != 0 {
		t.Fatalf("output was redelivered: %+v", batch.Frames)
	}

	if err := fixture.service.Exit(ctx, fixture.machineID, session.ID, 3, "", ""); err != nil {
		t.Fatalf("exit: %v", err)
	}
	var auditedExit string
	if err := fixture.pool.QueryRow(ctx, `
		SELECT details->>'exit_code' FROM audit_log
		WHERE workspace_id = $1 AND action = 'shell.close' AND target_id = $2
		  AND details->>'reason' = 'exited'`, fixture.workspaceID, session.ID).Scan(&auditedExit); err != nil {
		t.Fatalf("read exit audit: %v", err)
	}
	if auditedExit != "3" {
		t.Fatalf("audited exit code = %q, want 3", auditedExit)
	}
	batch, err = fixture.service.ReadOutput(ctx, session.ID, 0)
	if err != nil {
		t.Fatalf("read after exit: %v", err)
	}
	if batch.State != stateClosed || batch.ExitCode == nil || *batch.ExitCode != 3 {
		t.Fatalf("exit state = %+v", batch)
	}
	if err := fixture.service.Close(ctx, session.ID, "client_closed"); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := fixture.service.Get(ctx, session.ID); err != nil {
		t.Fatalf("get after close: %v", err)
	}
	var openFrames int
	if err := fixture.pool.QueryRow(ctx, `SELECT count(*) FROM shell_frames WHERE session_id = $1`, session.ID).Scan(&openFrames); err != nil {
		t.Fatalf("count frames: %v", err)
	}
	if openFrames != 0 {
		t.Fatalf("frames remain after close: %d", openFrames)
	}
}

func TestClaimWakesOnCommitWithoutIdleWrites(t *testing.T) {
	f := newShellFixture(t, "podgents_shell_claim_signal_it")
	target := f.machineTarget(t, "box")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	var once sync.Once
	f.service.opts.Now = func() time.Time {
		once.Do(func() { close(started) })
		return time.Now()
	}
	before := f.pool.Stat().AcquireCount()
	done := make(chan *Claim, 1)
	go func() {
		claim, err := f.service.Claim(ctx, f.machineID, f.workspaceID, 5*time.Second)
		if err != nil {
			t.Errorf("claim: %v", err)
		}
		done <- claim
	}()
	<-started
	// An unrelated machine must not trigger another claim query.
	f.service.hub.publish(claimSignalKey(f.workspaceID, "another-machine"))
	time.Sleep(550 * time.Millisecond)
	if got := f.pool.Stat().AcquireCount() - before; got != 1 {
		t.Fatalf("idle claim acquired %d connections, want one initial query", got)
	}
	session, err := f.service.Create(ctx, CreateInput{Target: target, CreatedBy: f.userID})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case claim := <-done:
		if claim == nil || claim.Session.ID != session.ID {
			t.Fatalf("unexpected claim: %+v", claim)
		}
	case <-time.After(time.Second):
		t.Fatal("claim did not wake on commit")
	}
	if len(f.service.hub.waiter) != 0 {
		t.Fatal("claim subscription leaked")
	}
}

func TestCreateRejectsOfflineMachineAndLimit(t *testing.T) {
	fixture := newShellFixture(t, "podgents_shell_limits_it")
	ctx := context.Background()
	offline := fixture.addMachine(t, "offline-box", time.Now().Add(-time.Hour))
	if _, err := fixture.service.Create(ctx, CreateInput{
		Target:    Target{Kind: KindMachine, WorkspaceID: fixture.workspaceID, MachineID: offline, MachineName: "offline-box"},
		CreatedBy: fixture.userID,
	}); err == nil {
		t.Fatal("offline machine must not accept a session")
	}

	target := fixture.machineTarget(t, "box")
	for index := 0; index < 4; index++ {
		if _, err := fixture.service.Create(ctx, CreateInput{Target: target, CreatedBy: fixture.userID}); err != nil {
			t.Fatalf("create %d: %v", index, err)
		}
	}
	if _, err := fixture.service.Create(ctx, CreateInput{Target: target, CreatedBy: fixture.userID}); err == nil {
		t.Fatal("machine shell limit was not enforced")
	}
	var apiErr v1.APIError
	err := fixture.createError(t, target)
	if !asAPIError(err, &apiErr) || apiErr.Details["reason"] != "machine_shell_limit" {
		t.Fatalf("error = %v", err)
	}
}

func TestPodSessionLimitPerCluster(t *testing.T) {
	fixture := newShellFixture(t, "podgents_shell_pod_limit_it")
	ctx := context.Background()
	fixture.addAdoptedCluster(t, "hk-hongkong")
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	fixture.service.opts.PodExec = func(context.Context, Session, ExecCredential) (int, string, string) {
		<-release
		return 0, "", ""
	}
	target, err := fixture.service.ResolveTarget(ctx, []string{fixture.workspaceID}, "pod/hk-hongkong/apps/api")
	if err != nil {
		t.Fatalf("resolve pod: %v", err)
	}
	for index := 0; index < 4; index++ {
		if _, err := fixture.service.Create(ctx, CreateInput{Target: target, CreatedBy: fixture.userID}); err != nil {
			t.Fatalf("create %d: %v", index, err)
		}
	}
	var apiErr v1.APIError
	if err := fixture.createError(t, target); !asAPIError(err, &apiErr) || apiErr.Details["reason"] != "cluster_shell_limit" {
		t.Fatalf("error = %v", err)
	}
}

func TestPodSessionLimitPerClusterIsAtomic(t *testing.T) {
	fixture := newShellFixture(t, "podgents_shell_pod_limit_atomic_it")
	ctx := context.Background()
	fixture.addAdoptedCluster(t, "hk-hongkong")
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	fixture.service.opts.PodExec = func(context.Context, Session, ExecCredential) (int, string, string) {
		<-release
		return 0, "", ""
	}
	target, err := fixture.service.ResolveTarget(ctx, []string{fixture.workspaceID}, "pod/hk-hongkong/apps/api")
	if err != nil {
		t.Fatalf("resolve pod: %v", err)
	}
	const attempts = 12
	var group sync.WaitGroup
	var mu sync.Mutex
	created, limited, other := 0, 0, 0
	for index := 0; index < attempts; index++ {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := fixture.service.Create(ctx, CreateInput{Target: target, CreatedBy: fixture.userID})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				created++
				return
			}
			var apiErr v1.APIError
			if asAPIError(err, &apiErr) && apiErr.Details["reason"] == "cluster_shell_limit" {
				limited++
				return
			}
			other++
			t.Errorf("unexpected create error: %v", err)
		}()
	}
	group.Wait()
	if created != 4 || limited != attempts-4 || other != 0 {
		t.Fatalf("created=%d limited=%d other=%d, want 4/%d/0", created, limited, other, attempts-4)
	}
}

func TestPodSessionConnectsDirectlyWithoutNodeMachine(t *testing.T) {
	fixture := newShellFixture(t, "podgents_shell_pod_it")
	ctx := context.Background()
	clusterID := fixture.addAdoptedCluster(t, "hk-hongkong")

	type wsEvent struct {
		resize string
		stdin  string
		query  string
		auth   string
	}
	events := make(chan wsEvent, 4)
	upgrader := websocket.Upgrader{Subprotocols: []string{kubeProtoV5, kubeProtoV4}}
	kubeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/namespaces/apps/pods/api/exec" {
			http.NotFound(w, r)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		ev := wsEvent{query: r.URL.RawQuery, auth: r.Header.Get("Authorization")}
		for {
			_, payload, err := conn.ReadMessage()
			if err != nil || len(payload) == 0 {
				return
			}
			switch payload[0] {
			case kubeChannelResize:
				ev.resize = string(payload[1:])
			case kubeChannelStdin:
				ev.stdin = string(payload[1:])
				events <- ev
				_ = conn.WriteMessage(websocket.BinaryMessage, append([]byte{kubeChannelStdout}, []byte("out: "+ev.stdin)...))
				_ = conn.WriteMessage(websocket.BinaryMessage, append([]byte{kubeChannelStderr}, []byte("err-line\n")...))
				statusPayload, _ := json.Marshal(map[string]any{
					"status": "Failure",
					"reason": "NonZeroExitCode",
					"details": map[string]any{
						"causes": []map[string]any{{"reason": "ExitCode", "message": "42"}},
					},
				})
				_ = conn.WriteMessage(websocket.BinaryMessage, append([]byte{kubeChannelError}, statusPayload...))
				_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
				return
			}
		}
	}))
	defer kubeServer.Close()

	fixture.service.opts.ExecCredential = func(context.Context, string, string) (ExecCredential, error) {
		return ExecCredential{APIServer: kubeServer.URL, Token: "adopted-token"}, nil
	}

	target, err := fixture.service.ResolveTarget(ctx, []string{fixture.workspaceID}, "pod/hk-hongkong/apps/api:web")
	if err != nil {
		t.Fatalf("resolve pod: %v", err)
	}
	session, err := fixture.service.Create(ctx, CreateInput{
		Target: target, TTY: true, Cols: 120, Rows: 40, CreatedBy: fixture.userID,
	})
	if err != nil {
		t.Fatalf("create pod session without node machine: %v", err)
	}
	if session.Target.MachineID != "" || session.Target.ClusterID != clusterID || session.Target.Container != "web" {
		t.Fatalf("pod target = %+v", session.Target)
	}

	// Wait until the control-plane proxy claims the session.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		current, getErr := fixture.service.Get(ctx, session.ID)
		if getErr == nil && current.State == stateClaimed {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if _, err := fixture.service.AppendInput(ctx, session.ID, []InputFrame{
		{Stream: streamStdin, Payload: []byte("id\n")},
	}); err != nil {
		t.Fatalf("append input: %v", err)
	}

	select {
	case got := <-events:
		if got.auth != "Bearer adopted-token" {
			t.Fatalf("auth header = %q", got.auth)
		}
		if !strings.Contains(got.query, "container=web") || !strings.Contains(got.query, "tty=1") || strings.Contains(got.query, "stderr=1") {
			t.Fatalf("exec query = %q", got.query)
		}
		if got.resize != `{"Width":120,"Height":40}` {
			t.Fatalf("resize = %q", got.resize)
		}
		if got.stdin != "id\n" {
			t.Fatalf("stdin = %q", got.stdin)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for kube pods/exec websocket traffic")
	}

	var stdout, stderr strings.Builder
	var after int64
	var final OutputBatch
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		batch, readErr := fixture.service.ReadOutput(ctx, session.ID, after)
		if readErr != nil {
			t.Fatalf("read output: %v", readErr)
		}
		for _, frame := range batch.Frames {
			if frame.Stream == streamStdout {
				stdout.Write(frame.Payload)
			} else if frame.Stream == streamStderr {
				stderr.Write(frame.Payload)
			}
			after = frame.Seq
		}
		final = batch
		if batch.State == stateClosed && len(batch.Frames) == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if final.State != stateClosed || final.ExitCode == nil || *final.ExitCode != 42 {
		t.Fatalf("final batch = %+v", final)
	}
	if stdout.String() != "out: id\n" || stderr.String() != "err-line\n" {
		t.Fatalf("stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}

func TestPodSessionSurfacesKubeDialError(t *testing.T) {
	fixture := newShellFixture(t, "podgents_shell_pod_err_it")
	ctx := context.Background()
	fixture.addAdoptedCluster(t, "hk-hongkong")

	kubeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"kind":"Status","status":"Failure","message":"pods \"api\" is forbidden: pods/exec denied"}`))
	}))
	defer kubeServer.Close()

	fixture.service.opts.ExecCredential = func(context.Context, string, string) (ExecCredential, error) {
		return ExecCredential{APIServer: kubeServer.URL, Token: "adopted-token"}, nil
	}
	target, err := fixture.service.ResolveTarget(ctx, []string{fixture.workspaceID}, "pod/hk-hongkong/apps/api")
	if err != nil {
		t.Fatalf("resolve pod: %v", err)
	}
	session, err := fixture.service.Create(ctx, CreateInput{Target: target, TTY: true, CreatedBy: fixture.userID})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	var closed Session
	for time.Now().Before(deadline) {
		current, getErr := fixture.service.Get(ctx, session.ID)
		if getErr == nil && current.State == stateClosed {
			closed = current
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if closed.State != stateClosed || closed.ErrorCode != "pod_exec_failed" || !strings.Contains(closed.ErrorDetail, "pods/exec denied") {
		t.Fatalf("closed session = %+v", closed)
	}
}

func TestResolveTargetAmbiguousAndScoped(t *testing.T) {
	fixture := newShellFixture(t, "podgents_shell_resolve_it")
	ctx := context.Background()
	otherWorkspace := uuid.NewString()
	otherUser := uuid.NewString()
	if _, err := fixture.pool.Exec(ctx, `INSERT INTO workspaces (id,name) VALUES ($1,'other')`, otherWorkspace); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := fixture.pool.Exec(ctx, `INSERT INTO users (id,email,display_name) VALUES ($1,$2,'other')`, otherUser, otherUser[:8]+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := fixture.pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state, last_seen_at)
		VALUES ($1,$2,'box','linux','arm64','online',now())`, uuid.NewString(), otherWorkspace); err != nil {
		t.Fatalf("seed duplicate machine: %v", err)
	}
	if _, err := fixture.service.ResolveTarget(ctx, []string{fixture.workspaceID, otherWorkspace}, "machine/box"); err == nil {
		t.Fatal("same-named machines in two workspaces must be ambiguous")
	}
	if target, err := fixture.service.ResolveTarget(ctx, []string{fixture.workspaceID, otherWorkspace},
		"workspace/"+fixture.workspaceID+"/machine/box"); err != nil || target.WorkspaceID != fixture.workspaceID {
		t.Fatalf("qualified resolve: %+v %v", target, err)
	}
	if _, err := fixture.service.ResolveTarget(ctx, []string{fixture.workspaceID}, "workspace/"+otherWorkspace+"/machine/box"); err == nil {
		t.Fatal("a workspace outside the caller's memberships must be rejected")
	}
}

func TestOfficialRuntimeHostIsNotATerminalTarget(t *testing.T) {
	fixture := newShellFixture(t, "podgents_shell_official_it")
	ctx := context.Background()
	officialID := uuid.NewString()
	if _, err := fixture.pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state, last_seen_at, kind)
		VALUES ($1,$2,'official-runtime','darwin','arm64','online',now(),'official')`,
		officialID, fixture.workspaceID); err != nil {
		t.Fatalf("seed official machine: %v", err)
	}
	if _, err := fixture.service.ResolveTarget(ctx, []string{fixture.workspaceID}, "machine/official-runtime"); err == nil {
		t.Fatal("the official runtime host must not resolve as a terminal target")
	}
	_, err := fixture.service.Create(ctx, CreateInput{
		Target:    Target{Kind: KindMachine, WorkspaceID: fixture.workspaceID, MachineID: officialID, MachineName: "official-runtime"},
		CreatedBy: fixture.userID,
	})
	var apiErr v1.APIError
	if !asAPIError(err, &apiErr) || apiErr.Details["reason"] != "official_runtime_host" {
		t.Fatalf("create error = %v", err)
	}
}

func TestReaperClosesExpiredSessions(t *testing.T) {
	fixture := newShellFixture(t, "podgents_shell_reaper_it")
	ctx := context.Background()
	target := fixture.machineTarget(t, "box")
	now := time.Now().UTC()
	fixture.service.opts.Now = func() time.Time { return now }
	session, err := fixture.service.Create(ctx, CreateInput{Target: target, CreatedBy: fixture.userID})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	fixture.service.opts.Now = func() time.Time { return now.Add(9 * time.Hour) }
	fixture.service.ReapOnce(ctx)
	reaped, err := fixture.service.Get(ctx, session.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if reaped.State != stateClosed || reaped.CloseReason != "expired" {
		t.Fatalf("reaped = %+v", reaped)
	}
	var audited int
	if err := fixture.pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_log
		WHERE workspace_id = $1 AND action = 'shell.close' AND target_id = $2
		  AND details->>'reason' = 'expired'`, fixture.workspaceID, session.ID).Scan(&audited); err != nil {
		t.Fatalf("read reaper audit: %v", err)
	}
	if audited != 1 {
		t.Fatalf("reaper close audits = %d, want 1", audited)
	}
}

type shellFixture struct {
	pool        *pgxpool.Pool
	service     *Service
	workspaceID string
	userID      string
	machineID   string
	otherUserID string
}

func newShellFixture(t *testing.T, schema string) *shellFixture {
	t.Helper()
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
	fixture := &shellFixture{
		pool: pool, workspaceID: uuid.NewString(), userID: uuid.NewString(), otherUserID: uuid.NewString(),
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id,name) VALUES ($1,'ws')`, fixture.workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	for _, userID := range []string{fixture.userID, fixture.otherUserID} {
		if _, err := pool.Exec(ctx, `INSERT INTO users (id,email,display_name) VALUES ($1,$2,'user')`,
			userID, userID[:8]+"@example.test"); err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}
	fixture.machineID = fixture.addMachine(t, "box", time.Now().UTC())
	fixture.service = New(pool, Options{
		Now:          func() time.Time { return time.Now().UTC() },
		OfflineAfter: time.Minute,
		SessionTTL:   time.Hour,
		ExecCredential: func(ctx context.Context, workspaceID, clusterID string) (ExecCredential, error) {
			return ExecCredential{APIServer: "https://kube.example.test:6443", CAPEM: "ca", Token: "exec-token"}, nil
		},
	})
	return fixture
}

func (f *shellFixture) addMachine(t *testing.T, name string, seen time.Time) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := f.pool.Exec(context.Background(), `
		INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state, last_seen_at)
		VALUES ($1,$2,$3,'linux','arm64','online',$4)`, id, f.workspaceID, name, seen); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	return id
}

func (f *shellFixture) addAdoptedCluster(t *testing.T, name string) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := f.pool.Exec(context.Background(), `
		INSERT INTO clusters (id, workspace_id, name, origin, state, api_server, created_by)
		VALUES ($1,$2,$3,'adopted','ready','https://kube.example.test:6443',$4)`,
		id, f.workspaceID, name, f.userID); err != nil {
		t.Fatalf("seed cluster: %v", err)
	}
	return id
}

func (f *shellFixture) machineTarget(t *testing.T, name string) Target {
	t.Helper()
	target, err := f.service.ResolveTarget(context.Background(), []string{f.workspaceID}, "machine/"+name)
	if err != nil {
		t.Fatalf("resolve machine: %v", err)
	}
	return target
}

func (f *shellFixture) createError(t *testing.T, target Target) error {
	t.Helper()
	_, err := f.service.Create(context.Background(), CreateInput{Target: target, CreatedBy: f.userID})
	return err
}

func asAPIError(err error, target *v1.APIError) bool {
	return errors.As(err, target)
}
