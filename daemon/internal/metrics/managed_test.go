package metrics

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/prometheus/prometheus/prompb"
)

func TestManagedWorkspaceControlsCategrafOnlyAndPlugins(t *testing.T) {
	r := &Runner{
		opts:   Options{ManagedWorkspace: "allowed", HostID: "fixture"},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		write:  func(context.Context, []prompb.TimeSeries) error { return nil },
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("collector did not stop")
		}
	})

	cfg := v1.CollectorConfig{
		CollectorSettings: v1.CollectorSettings{
			Enabled:         true,
			Engine:          "categraf",
			IntervalSeconds: 5,
		},
		Revision: 1,
	}
	r.Offer("other", &cfg)
	if r.Report("other") != nil {
		t.Fatal("unselected workspace controls collector")
	}

	wait := func(rev int64, want string) {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for time.Now().Before(until) {
			if s := r.Report("allowed"); s != nil && s.Revision == rev && s.State == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("revision %d not %s: %+v", rev, want, r.Report("allowed"))
	}

	r.Offer("allowed", &cfg)
	wait(1, "applied")

	// Add a custom HTTP probe plugin alongside defaults.
	cfg.Revision = 2
	cfg.Plugins = []v1.CollectorPluginConfig{
		{
			ID:              "cfg-http-1",
			Name:            "Health check",
			Plugin:          "http_response",
			ScopeKind:       "app",
			ScopeID:         "app-1",
			IntervalSeconds: 15,
			TOML:            "interval = 15\n[[instances]]\ntargets = [\"http://127.0.0.1:18080/healthz\"]\n",
		},
	}
	r.Offer("allowed", &cfg)
	wait(2, "applied")
	if got := r.Report("allowed").ActivePlugins; got < len(defaultHostInputs)+1 {
		t.Fatalf("active plugins = %d, want >= %d", got, len(defaultHostInputs)+1)
	}

	// Invalid plugin config is isolated without stopping default host metrics or valid plugins.
	cfg.Revision = 3
	cfg.Plugins = append(cfg.Plugins, v1.CollectorPluginConfig{
		ID:              "cfg-broken-1",
		Name:            "Broken Plugin",
		Plugin:          "http_response",
		IntervalSeconds: 15,
		TOML:            "not = [valid toml",
	})
	r.Offer("allowed", &cfg)
	wait(3, "applied")
	status := r.Report("allowed")
	if status.ActivePlugins < len(defaultHostInputs)+1 {
		t.Fatalf("active plugins = %d, want >= %d", status.ActivePlugins, len(defaultHostInputs)+1)
	}
	if status.Error == "" {
		t.Fatal("expected non-empty collector status error for isolated broken plugin")
	}

	// Legacy telegraf engine must be rejected.
	cfg.Engine = "telegraf"
	cfg.Revision = 4
	r.Offer("allowed", &cfg)
	wait(4, "rejected")

	// Expiring lease stops managed collectors cleanly.
	r.managed.mu.Lock()
	r.managed.slots["allowed"].expires = time.Now().Add(-time.Second)
	r.managed.mu.Unlock()
	wait(0, "idle")
}

func TestRegisterWorkspaceReusesWriterAcrossHeartbeats(t *testing.T) {
	r := &Runner{
		opts:   Options{HostID: "fixture"},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	r.RegisterWorkspace("ws-1", "https://cp.example", "tok-1", "m-1")
	r.managed.mu.Lock()
	first := r.managed.slots["ws-1"].writer
	r.managed.mu.Unlock()
	if first == nil {
		t.Fatal("expected controlPlaneWriter to be initialized")
	}

	// Repeated heartbeats with unchanged credentials must reuse the same writer and HTTP transport.
	for i := 0; i < 10; i++ {
		r.RegisterWorkspace("ws-1", "https://cp.example", "tok-1", "m-1")
	}
	r.managed.mu.Lock()
	second := r.managed.slots["ws-1"].writer
	r.managed.mu.Unlock()
	if second != first {
		t.Fatal("RegisterWorkspace recreated controlPlaneWriter for identical credentials")
	}

	// Credential rotation replaces the writer cleanly.
	r.RegisterWorkspace("ws-1", "https://cp.example", "tok-2", "m-1")
	r.managed.mu.Lock()
	third := r.managed.slots["ws-1"].writer
	r.managed.mu.Unlock()
	if third == nil || third == first {
		t.Fatal("RegisterWorkspace did not replace controlPlaneWriter on token rotation")
	}
	r.UnregisterWorkspace("ws-1")
}

func BenchmarkControlPlaneWriterGzip(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	writer := newControlPlaneWriter(srv.URL, "tok", "m-1")
	defer writer.close()

	series := []prompb.TimeSeries{
		{
			Labels: []prompb.Label{
				{Name: "__name__", Value: "cpu_usage_idle"},
				{Name: "podgents_plugin", Value: "cpu"},
			},
			Samples: []prompb.Sample{{Value: 92.5, Timestamp: time.Now().UnixMilli()}},
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := writer.write(context.Background(), series); err != nil {
			b.Fatal(err)
		}
	}
}
