// Runtime MCP discovery: reads the MCP server lists from each tool's own config.
//
// Boundaries:
//   - Only reads each tool's user-level config (Claude `~/.claude.json`, Pi `~/.pi/agent/mcp.json`,
//     Codex `~/.codex/config.toml`); no path guessing, no subprocess probing.
//   - Only reports **non-secret** information: name, transport, and source tool. Command lines, URLs, headers,
//     and environment variables never leave the machine—they stay local for import/execution.
package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// MCPServer is an MCP server discovered on the machine (non-secret info).
type MCPServer struct {
	Tool      Tool   `json:"tool"`
	Name      string `json:"name"`
	Transport string `json:"transport,omitempty"`
	// Source records which config file this entry came from (user / plugin), for troubleshooting.
	Source string `json:"source,omitempty"`
}

const (
	maxMCPServers     = 100
	maxMCPServerName  = 120
	mcpConfigMaxBytes = 4 << 20
)

// MCPConfigPaths returns candidate MCP config paths for each tool.
func MCPConfigPaths(home string) map[Tool][]string {
	if strings.TrimSpace(home) == "" {
		return map[Tool][]string{}
	}
	return map[Tool][]string{
		ClaudeCode: {filepath.Join(home, ".claude.json")},
		Pi:         {filepath.Join(home, ".pi", "agent", "mcp.json")},
		Codex:      {filepath.Join(home, ".codex", "config.toml")},
		Cursor:     {filepath.Join(home, ".cursor", "mcp.json")},
		CodeBuddy: {
			filepath.Join(home, ".codebuddy", ".mcp.json"),
			filepath.Join(home, ".codebuddy", "mcp.json"),
			filepath.Join(home, ".codebuddy.json"),
		},
		Qwen:        {filepath.Join(home, ".qwen", "settings.json")},
		Qoder:       {filepath.Join(home, ".qoder.json")},
		QoderCN:     {filepath.Join(home, ".qoder-cn.json")},
		OpenCode:    {filepath.Join(home, ".config", "opencode", "opencode.json")},
		CodeArts:    {filepath.Join(home, ".codeartsdoer", "codearts_cli.json")},
		OpenClaw:    {filepath.Join(home, ".openclaw", "openclaw.json")},
		Antigravity: {filepath.Join(home, ".gemini", "config", "mcp_config.json")},
		CommandCode: {filepath.Join(home, ".commandcode", "mcp.json")},
		Crush:       {filepath.Join(home, ".config", "crush", "crush.json")},
	}
}

// DiscoverMCPServers reads MCP servers from each tool's config, deduplicated and sorted by tool and name.
// Missing or unrecognized configs are treated as having no servers and do not affect other tools.
func DiscoverMCPServers(home string) []MCPServer {
	paths := MCPConfigPaths(home)
	out := make([]MCPServer, 0)
	seen := make(map[string]bool)
	for _, tool := range All() {
		for _, configPath := range paths[tool] {
			info, err := os.Stat(configPath)
			if err != nil || info.IsDir() || info.Size() > mcpConfigMaxBytes {
				continue
			}
			data, err := os.ReadFile(configPath)
			if err != nil {
				continue
			}
			var items []MCPServer
			if tool == Codex {
				items = parseCodexMCPServers(data)
			} else {
				items = parseJSONMCPServers(data)
			}
			for _, item := range items {
				if len(out) >= maxMCPServers {
					return sortMCPServers(out)
				}
				item.Tool = tool
				if item.Source == "" {
					item.Source = "user"
				}
				key := string(item.Tool) + "\u0000" + item.Name
				if seen[key] {
					continue
				}
				seen[key] = true
				out = append(out, item)
			}
		}
	}
	return sortMCPServers(out)
}

func sortMCPServers(items []MCPServer) []MCPServer {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Tool != items[j].Tool {
			return items[i].Tool < items[j].Tool
		}
		return items[i].Name < items[j].Name
	})
	return items
}

type jsonMCPEntry struct {
	Type      string          `json:"type"`
	Transport string          `json:"transport"`
	Command   json.RawMessage `json:"command"`
	URL       string          `json:"url"`
	ServerURL string          `json:"serverUrl"`
}

// parseJSONMCPServers reads {"mcpServers": ...}, {"mcp": ...} (OpenCode/CodeArts), or {"mcp": {"servers": ...}} (OpenClaw).
func parseJSONMCPServers(data []byte) []MCPServer {
	var document struct {
		McpServers map[string]jsonMCPEntry `json:"mcpServers"`
		Mcp        json.RawMessage         `json:"mcp"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return nil
	}
	entries := document.McpServers
	if len(entries) == 0 && len(document.Mcp) > 0 {
		var nested struct {
			Servers map[string]jsonMCPEntry `json:"servers"`
		}
		if err := json.Unmarshal(document.Mcp, &nested); err == nil && len(nested.Servers) > 0 {
			entries = nested.Servers
		} else {
			var flat map[string]jsonMCPEntry
			if err := json.Unmarshal(document.Mcp, &flat); err == nil {
				entries = flat
			}
		}
	}
	out := make([]MCPServer, 0, len(entries))
	for name, entry := range entries {
		name = strings.TrimSpace(name)
		if name == "" || len([]rune(name)) > maxMCPServerName {
			continue
		}
		transport := strings.TrimSpace(entry.Type)
		if transport == "" {
			transport = strings.TrimSpace(entry.Transport)
		}
		switch {
		case transport == "remote":
			transport = "http"
		case transport == "local":
			transport = "stdio"
		case transport != "":
		case entry.URL != "" || entry.ServerURL != "":
			transport = "http"
		case len(entry.Command) > 0 && string(entry.Command) != "null" && string(entry.Command) != `""` && string(entry.Command) != "[]":
			transport = "stdio"
		}
		out = append(out, MCPServer{Name: name, Transport: transport})
	}
	return out
}

// parseCodexMCPServers reads `[mcp_servers.<name>]` table headers and infers transport from type / url / command.
//
// Line-level parsing for listing purposes only: no TOML dependency and no table values are read.
func parseCodexMCPServers(data []byte) []MCPServer {
	type entry struct {
		transport string
		http      bool
		command   bool
	}
	entries := map[string]*entry{}
	order := make([]string, 0)
	current := ""

	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			table := strings.Trim(line, "[]")
			table = strings.TrimSpace(table)
			if rest, ok := strings.CutPrefix(table, "mcp_servers."); ok {
				name := strings.Trim(strings.TrimSpace(rest), `"'`)
				// Sub-tables (e.g. mcp_servers.foo.env) reuse the parent table name.
				if idx := strings.IndexAny(name, ".\""); idx > 0 {
					name = name[:idx]
				}
				if name == "" || len([]rune(name)) > maxMCPServerName {
					current = ""
					continue
				}
				if _, ok := entries[name]; !ok {
					entries[name] = &entry{}
					order = append(order, name)
				}
				current = name
				continue
			}
			current = ""
			continue
		}
		if current == "" {
			continue
		}
		item := entries[current]
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "type":
			item.transport = strings.Trim(strings.TrimSpace(value), `"'`)
		case "url":
			item.http = true
		case "command":
			item.command = true
		}
	}

	out := make([]MCPServer, 0, len(order))
	for _, name := range order {
		item := entries[name]
		transport := item.transport
		if transport == "" {
			switch {
			case item.http:
				transport = "http"
			case item.command:
				transport = "stdio"
			}
		}
		out = append(out, MCPServer{Name: name, Transport: transport})
	}
	return out
}
