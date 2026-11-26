// Package workspace defines the Daemon's workspace directory layout and permissions.
//
// Layout: <workspace_root>/<workspace_id>/topics/<topic_id>/agents/<agent_id>/
//   - One level each for workspace, topic, and agent, so sessions and files from different topics do not overwrite each other.
//   - Directory mode 0700; files are created by tool processes, and credentials are never written into the workspace.
//   - Identifiers allow only [A-Za-z0-9_-]; "..", separators, and empty identifiers are rejected to prevent path traversal.
package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

var identifierPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// ErrInvalidIdentifier indicates an invalid workspace/topic/agent identifier.
var ErrInvalidIdentifier = errors.New("invalid identifier")

// Layout is the root of the workspace directory layout.
type Layout struct {
	Root string
}

// New constructs a Layout.
func New(root string) Layout { return Layout{Root: root} }

// WorkspaceDir returns the workspace directory.
func (l Layout) WorkspaceDir(workspaceID string) (string, error) {
	if err := validate(workspaceID); err != nil {
		return "", err
	}
	return filepath.Join(l.Root, workspaceID), nil
}

// TopicDir returns the topic directory.
func (l Layout) TopicDir(workspaceID, topicID string) (string, error) {
	workspaceDir, err := l.WorkspaceDir(workspaceID)
	if err != nil {
		return "", err
	}
	if err := validate(topicID); err != nil {
		return "", err
	}
	return filepath.Join(workspaceDir, "topics", topicID), nil
}

// AgentDir returns an agent's execution directory within a topic.
func (l Layout) AgentDir(workspaceID, topicID, agentID string) (string, error) {
	topicDir, err := l.TopicDir(workspaceID, topicID)
	if err != nil {
		return "", err
	}
	if err := validate(agentID); err != nil {
		return "", err
	}
	return filepath.Join(topicDir, "agents", agentID), nil
}

// EnsureAgentDir creates the directory (including parents) and tightens its mode to 0700.
func (l Layout) EnsureAgentDir(workspaceID, topicID, agentID string) (string, error) {
	dir, err := l.AgentDir(workspaceID, topicID, agentID)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create agent dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", fmt.Errorf("chmod agent dir: %w", err)
	}
	return dir, nil
}

// Exists reports whether dir exists; used during recovery to tell a missing directory from a reusable one.
func (l Layout) Exists(dir string) (bool, error) {
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%s is not a directory", dir)
	}
	return true, nil
}

func validate(identifier string) error {
	if !identifierPattern.MatchString(identifier) {
		return fmt.Errorf("%w: %q", ErrInvalidIdentifier, identifier)
	}
	return nil
}
