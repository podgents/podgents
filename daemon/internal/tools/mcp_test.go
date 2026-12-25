package tools

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverMCPServersReadsAllTools(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"playwright":{"command":"npx","args":["--secret"]},"pencil":{"type":"http","url":"https://secret.example"}}}`)
	writeFile(t, filepath.Join(home, ".pi/agent/mcp.json"), `{"mcpServers":{"computer-use":{"command":"cua"}}}`)
	writeFile(t, filepath.Join(home, ".codex/config.toml"), `
[mcp_servers.playwright]
type = "stdio"
command = "npx"
args = ["--token", "secret"]

[mcp_servers.remote]
url = "https://secret.example/mcp"
`)
	writeFile(t, filepath.Join(home, ".gemini/config/mcp_config.json"), `{"mcpServers":{"agy-docs":{"serverUrl":"https://secret.example/mcp","headers":{"Authorization":"Bearer s3cr3t"}}}}`)
	writeFile(t, filepath.Join(home, ".commandcode/mcp.json"), `{"mcpServers":{"notion":{"transport":"http","url":"https://mcp.notion.com/mcp"},"local-tool":{"transport":"stdio","command":"npx"}}}`)
	writeFile(t, filepath.Join(home, ".config/crush/crush.json"), `{"mcp":{"docs":{"type":"http","url":"https://mcp.example/docs"},"local-mcp":{"type":"stdio","command":"npx"}}}`)

	items := DiscoverMCPServers(home)
	want := map[Tool]map[string]string{
		ClaudeCode:  {"pencil": "http", "playwright": "stdio"},
		Pi:          {"computer-use": "stdio"},
		Codex:       {"playwright": "stdio", "remote": "http"},
		Antigravity: {"agy-docs": "http"},
		CommandCode: {"local-tool": "stdio", "notion": "http"},
		Crush:       {"docs": "http", "local-mcp": "stdio"},
	}
	if len(items) != 10 {
		t.Fatalf("items = %#v", items)
	}
	for _, item := range items {
		if want[item.Tool][item.Name] != item.Transport {
			t.Fatalf("transport mismatch: %#v", item)
		}
	}
}

func TestDiscoverMCPServersOmitsSecrets(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"gh":{"command":"gh-mcp","args":["--token","s3cr3t"],"env":{"TOKEN":"s3cr3t"}}}}`)
	items := DiscoverMCPServers(home)
	if len(items) != 1 || items[0].Name != "gh" || items[0].Tool != ClaudeCode {
		t.Fatalf("items = %#v", items)
	}
	// The struct holds only name, transport, and source, so no command line, URL, or env can leak.
	if items[0].Transport != "stdio" || items[0].Source != "user" {
		t.Fatalf("unexpected summary: %#v", items[0])
	}
}

func TestDiscoverMCPServersMissingConfigIsEmpty(t *testing.T) {
	if items := DiscoverMCPServers(t.TempDir()); len(items) != 0 {
		t.Fatalf("items = %#v", items)
	}
	if items := DiscoverMCPServers(""); len(items) != 0 {
		t.Fatalf("items = %#v", items)
	}
}
