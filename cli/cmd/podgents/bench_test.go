package main

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func BenchmarkLookupCommand(b *testing.B) {
	paths := [][]string{
		{"version"},
		{"cluster", "k8s", "pod-logs"},
		{"bot", "webhook", "rotate-secret"},
		{"app", "config", "save-and-restart"},
		{"alert", "subscription", "batch"},
		{"unknown", "command", "path"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _ = lookupCommand(paths[i%len(paths)])
	}
}

func BenchmarkDispatchVersion(b *testing.B) {
	args := []string{"version", "--output", "json"}
	emptyEnv := func(string) string { return "" }
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		code := runWithIO(args, bytes.NewReader(nil), io.Discard, io.Discard, emptyEnv)
		if code != cli.ExitOK {
			b.Fatalf("exit = %d", code)
		}
	}
}

func BenchmarkHelpCatalogJSON(b *testing.B) {
	out := cli.NewOutput("json", cli.NewMessages(cli.LangEN), io.Discard, io.Discard)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		printHelp(out, nil)
	}
}

func BenchmarkRenderTable(b *testing.B) {
	items := make([]json.RawMessage, 100)
	for i := range items {
		items[i] = json.RawMessage(`{"id":"item-0001","name":"service-alpha","status":"running","visibility":"public","mode":"directed","updated_at":"2026-12-18T00:00:00Z"}`)
	}
	columns := []string{"id", "name", "status", "visibility", "mode", "updated_at"}
	inv := &invocation{
		out: cli.NewOutput("table", cli.NewMessages(cli.LangEN), io.Discard, io.Discard),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		inv.printRecords(items, columns)
	}
}
