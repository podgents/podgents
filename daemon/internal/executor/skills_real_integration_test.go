package executor

import (
	"bufio"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestCodexDiscoversMaterializedSkills uses a locally installed codex app-server
// to read skills/list once and confirm:
//
//  1. <workdir>/.codex/skills/<slug>/SKILL.md written by the executor is discovered by Codex as a repo-scoped skill;
//  2. `-c skills.config=[{path=…/SKILL.md,enabled=false}]` actually disables that skill (enabled=false).
//
// No model call is made: only the protocol skill catalog is read. Skipped when codex is not installed.
func TestCodexDiscoversMaterializedSkills(t *testing.T) {
	binary, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("codex not installed: real skill discovery not verified")
	}
	dir := t.TempDir()
	if _, root, err := materializeSkills(dir, "codex", []v1.RunSkill{{
		ID: "s1", Name: "PodGents Probe", Version: 1,
		Content: "---\nname: podgents-probe\ndescription: skill delivery probe\n---\n只用于验证投递。",
	}}); err != nil {
		t.Fatalf("materialize: %v", err)
	} else if root != filepath.Join(dir, ".codex", "skills") {
		t.Fatalf("skills root = %q", root)
	}
	skillFile := filepath.Join(dir, ".codex", "skills", "podgents-probe", "SKILL.md")

	entries, errEntries := codexSkillsList(t, binary, dir, nil)
	if errEntries != nil {
		t.Fatalf("skills/list: %v", errEntries)
	}
	probe := findSkill(entries, skillFile)
	if probe == nil {
		t.Fatalf("materialized skill not discovered by codex: %+v", entries)
	}
	if scope, _ := probe["scope"].(string); scope != "repo" {
		t.Fatalf("skill scope = %q, want repo", scope)
	}
	if enabled, ok := probe["enabled"].(bool); !ok || !enabled {
		t.Fatalf("delivered skill must start enabled: %+v", probe)
	}

	disabled, errEntries := codexSkillsList(t, binary, dir, []string{"-c", `skills.config=[{path="` + skillFile + `",enabled=false}]`})
	if errEntries != nil {
		t.Fatalf("skills/list with override: %v", errEntries)
	}
	probe = findSkill(disabled, skillFile)
	if probe == nil {
		t.Fatalf("disabled skill disappeared from the catalog: %+v", disabled)
	}
	if enabled, _ := probe["enabled"].(bool); enabled {
		t.Fatalf("skills.config override did not disable the skill: %+v", probe)
	}
}

// codexSkillsList starts an app-server, performs the initialize handshake, and calls skills/list.
func codexSkillsList(t *testing.T, binary, cwd string, extraArgs []string) ([]map[string]any, error) {
	t.Helper()
	// Match production: place -c overrides after the app-server subcommand (as codexAdapter.command does).
	args := append([]string{"app-server"}, extraArgs...)
	command := exec.Command(binary, args...)
	command.Dir = cwd
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatalf("stdin: %v", err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout: %v", err)
	}
	command.Stderr = nil
	if err := command.Start(); err != nil {
		t.Fatalf("start codex: %v", err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	})

	frames := make(chan map[string]any, 64)
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
		for scanner.Scan() {
			var frame map[string]any
			if err := json.Unmarshal(scanner.Bytes(), &frame); err != nil {
				continue
			}
			frames <- frame
		}
		close(frames)
	}()
	send := func(payload map[string]any) {
		data, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("encode request: %v", err)
		}
		if _, err := stdin.Write(append(data, '\n')); err != nil {
			t.Fatalf("write request: %v", err)
		}
	}
	wait := func(id int) (map[string]any, bool) {
		deadline := time.After(60 * time.Second)
		for {
			select {
			case frame, ok := <-frames:
				if !ok {
					return nil, false
				}
				if frameID, ok := frame["id"].(float64); ok && int(frameID) == id {
					result, _ := frame["result"].(map[string]any)
					return result, true
				}
			case <-deadline:
				return nil, false
			}
		}
	}

	send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"clientInfo": map[string]any{"name": "podgents-probe", "version": "0.0.1"}}})
	if _, ok := wait(1); !ok {
		t.Fatal("codex app-server initialize timed out")
	}
	send(map[string]any{"jsonrpc": "2.0", "method": "initialized", "params": map[string]any{}})
	send(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "skills/list",
		"params": map[string]any{"cwds": []string{cwd}, "forceReload": true}})
	result, ok := wait(2)
	if !ok {
		t.Fatal("codex app-server skills/list timed out")
	}
	groups, _ := result["data"].([]any)
	out := make([]map[string]any, 0, 16)
	for _, group := range groups {
		groupMap, _ := group.(map[string]any)
		items, _ := groupMap["skills"].([]any)
		for _, item := range items {
			if entry, ok := item.(map[string]any); ok {
				out = append(out, entry)
			}
		}
	}
	if len(out) == 0 {
		// If there are no entries, include the raw response so assertions show more context.
		out = append(out, map[string]any{"raw": result})
	}
	return out, nil
}

// findSkill finds an entry by SKILL.md path; Codex may return the resolved real path.
func findSkill(entries []map[string]any, want string) map[string]any {
	names := map[string]bool{want: true}
	if resolved, err := filepath.EvalSymlinks(want); err == nil {
		names[resolved] = true
	}
	base := filepath.Base(filepath.Dir(want))
	for _, entry := range entries {
		path, _ := entry["path"].(string)
		if path == "" {
			continue
		}
		if names[path] || strings.Contains(path, string(filepath.Separator)+base+string(filepath.Separator)+"SKILL.md") {
			return entry
		}
	}
	return nil
}
