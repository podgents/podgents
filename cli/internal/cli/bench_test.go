package cli_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func BenchmarkFlagParse(b *testing.B) {
	defs := []cli.FlagDef{
		{Name: "output", Kind: cli.FlagString, Default: "table"},
		{Name: "workspace", Kind: cli.FlagString},
		{Name: "limit", Kind: cli.FlagInt},
		{Name: "all", Kind: cli.FlagBool},
		{Name: "yes", Kind: cli.FlagBool},
		{Name: "timeout", Kind: cli.FlagDuration, Default: "30s"},
		{Name: "label", Kind: cli.FlagString},
		{Name: "name", Kind: cli.FlagString},
	}
	args := []string{
		"monitor", "query", "--workspace", "ws-1", "--output", "json",
		"--limit", "100", "--all", "--label", "env=prod", "--label", "app=api", "--name", "cpu",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fs := cli.NewFlagSet(defs...)
		fs.Repeatable("label")
		if err := fs.Parse(args); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkOutputJSON(b *testing.B) {
	out := cli.NewOutput("json", cli.NewMessages(cli.LangEN), io.Discard, io.Discard)
	payload := map[string]any{
		"id":      "res-12345",
		"name":    "production-cluster",
		"status":  "ready",
		"version": 12,
		"tags":    []string{"prod", "us-east", "k3s"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out.JSON(payload)
	}
}

func BenchmarkClientDoReuse(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"item-1","status":"ok","version":3}`))
	}))
	defer srv.Close()

	client := cli.NewClient(srv.URL, "token-bench")
	req := cli.Request{
		Method: http.MethodPost,
		Path:   "/api/v1/workspaces/ws-1/ping",
		Body:   map[string]any{"name": "bench", "enabled": true},
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var dst map[string]any
		if _, err := client.Do(ctx, req, &dst); err != nil {
			b.Fatal(err)
		}
	}
}
