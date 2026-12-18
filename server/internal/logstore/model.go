// Package logstore provides unified, business-agnostic log storage backed by
// PostgreSQL daily range partitions and pg_trgm trigram search.
package logstore

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// DefaultRetentionDays is the default workspace log retention window.
	DefaultRetentionDays = 7
	// MinRetentionDays is the minimum allowed retention window.
	MinRetentionDays = 1
	// MaxRetentionDays is the maximum allowed retention window.
	MaxRetentionDays = 90
	defaultPageLimit = 200
	maxPageLimit     = 1000
	maxMessageLength = 16384
)

// Entry represents a single structured log line in unified storage.
type Entry struct {
	ID            int64          `json:"id"`
	WorkspaceID   string         `json:"workspace_id"`
	TS            time.Time      `json:"ts"`
	Source        string         `json:"source"`
	ResourceID    string         `json:"resource_id"`
	EnvironmentID string         `json:"environment_id,omitempty"`
	Scope         map[string]any `json:"scope,omitempty"`
	Level         string         `json:"level"`
	Message       string         `json:"message"`
	Attrs         map[string]any `json:"attrs,omitempty"`
}

// Query specifies filter and cursor parameters for reading log history.
type Query struct {
	WorkspaceID   string
	Source        string
	ResourceID    string
	EnvironmentID string
	ClusterID     string
	Instance      string
	Container     string
	Level         string
	Keyword       string
	From          *time.Time
	To            *time.Time
	BeforeTS      *time.Time
	BeforeID      *int64
	Limit         int
}

// Page is a single page of log entries ordered chronologically (oldest first).
type Page struct {
	Items         []Entry    `json:"items"`
	HasMore       bool       `json:"has_more"`
	NextBeforeTS  *time.Time `json:"next_before_ts,omitempty"`
	NextBeforeID  *int64     `json:"next_before_id,omitempty"`
	RetentionDays int        `json:"retention_days"`
}

// StreamFilter selects live log entries delivered to an SSE subscriber.
type StreamFilter struct {
	WorkspaceID   string
	Source        string
	ResourceID    string
	EnvironmentID string
	ClusterID     string
	Instance      string
	Container     string
	Level         string
	Keyword       string
}

// Matches reports whether an entry satisfies all non-empty stream filter fields.
func (f StreamFilter) Matches(e Entry) bool {
	if f.WorkspaceID != "" && e.WorkspaceID != f.WorkspaceID {
		return false
	}
	if f.Source != "" && e.Source != f.Source {
		return false
	}
	if f.ResourceID != "" && e.ResourceID != f.ResourceID {
		return false
	}
	if f.EnvironmentID != "" && e.EnvironmentID != f.EnvironmentID {
		return false
	}
	if f.ClusterID != "" {
		cid, _ := e.Scope["cluster_id"].(string)
		if cid != f.ClusterID {
			return false
		}
	}
	if f.Instance != "" {
		pod, _ := e.Scope["pod"].(string)
		if pod != f.Instance {
			return false
		}
	}
	if f.Container != "" {
		container, _ := e.Scope["container"].(string)
		if container != f.Container {
			return false
		}
	}
	if f.Level != "" && !strings.EqualFold(e.Level, f.Level) {
		return false
	}
	if f.Keyword != "" && !strings.Contains(strings.ToLower(e.Message), strings.ToLower(f.Keyword)) {
		return false
	}
	return true
}

// Store defines the pluggable unified log storage backend contract.
type Store interface {
	WriteBatch(ctx context.Context, entries []Entry) error
	Query(ctx context.Context, q Query) (Page, error)
	QueryAfter(ctx context.Context, q Query, afterTS time.Time, afterID int64) ([]Entry, error)
	ListInstances(ctx context.Context, workspaceID, source, resourceID, environmentID string, since time.Time) ([]string, error)
	Subscribe(filter StreamFilter) (<-chan Entry, func())
	EnsurePartitions(ctx context.Context, now time.Time) error
	PurgeExpired(ctx context.Context, now time.Time) error
	WorkspaceRetentionDays(ctx context.Context, workspaceID string) int
}

// NormalizeLevel canonicalizes a log level string, returning empty for unknown values.
func NormalizeLevel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug", "trace":
		return "debug"
	case "info":
		return "info"
	case "warn", "warning":
		return "warn"
	case "error", "err", "fatal", "panic", "critical":
		return "error"
	default:
		return ""
	}
}

// ParseLevel infers a log level from JSON or plain-text log lines, defaulting to info.
func ParseLevel(line string) string {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil {
			for _, key := range []string{"level", "lvl", "severity"} {
				if raw, ok := obj[key].(string); ok {
					if lvl := NormalizeLevel(raw); lvl != "" {
						return lvl
					}
				}
			}
		}
	}
	upper := strings.ToUpper(truncateRunes(trimmed, 120))
	switch {
	case strings.Contains(upper, "FATAL") || strings.Contains(upper, "PANIC") ||
		strings.Contains(upper, "ERROR") || strings.Contains(upper, "[ERR]") || strings.Contains(upper, " ERR "):
		return "error"
	case strings.Contains(upper, "WARN"):
		return "warn"
	case strings.Contains(upper, "DEBUG") || strings.Contains(upper, "TRACE"):
		return "debug"
	default:
		return "info"
	}
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func escapeLike(value string) string {
	return likeEscaper.Replace(value)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}
