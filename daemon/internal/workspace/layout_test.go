package workspace_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/podgents/podgents/daemon/internal/workspace"
)

func TestLayoutSeparatesTopicsAndAgents(t *testing.T) {
	root := t.TempDir()
	layout := workspace.New(root)

	first, err := layout.EnsureAgentDir("ws-jia", "topic-1", "agent-forge")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	second, err := layout.EnsureAgentDir("ws-jia", "topic-2", "agent-forge")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if first == second {
		t.Fatal("different topics must not share the same agent directory")
	}
	otherWorkspace, err := layout.EnsureAgentDir("ws-yi", "topic-1", "agent-forge")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if otherWorkspace == first {
		t.Fatal("different workspaces must not share directories")
	}

	info, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o700 {
		t.Errorf("agent dir mode = %o, want 700", mode)
	}
	exists, err := layout.Exists(first)
	if err != nil || !exists {
		t.Fatalf("exists = %v, %v", exists, err)
	}
	missing, err := layout.Exists(filepath.Join(root, "ws-jia", "topics", "missing"))
	if err != nil || missing {
		t.Fatalf("missing dir should report false: %v %v", missing, err)
	}
}

func TestLayoutRejectsTraversal(t *testing.T) {
	layout := workspace.New(t.TempDir())
	cases := []struct{ workspaceID, topicID, agentID string }{
		{"..", "topic-1", "agent-1"},
		{"ws-jia", "../../etc", "agent-1"},
		{"ws-jia", "topic-1", "agent/../../x"},
		{"", "topic-1", "agent-1"},
		{"ws jia", "topic-1", "agent-1"},
		{"ws-jia", "topic-1", ".hidden"},
	}
	for _, tc := range cases {
		if _, err := layout.AgentDir(tc.workspaceID, tc.topicID, tc.agentID); !errors.Is(err, workspace.ErrInvalidIdentifier) {
			t.Errorf("ids %q/%q/%q: expected ErrInvalidIdentifier, got %v", tc.workspaceID, tc.topicID, tc.agentID, err)
		}
	}
}
