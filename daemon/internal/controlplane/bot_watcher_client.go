package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// BotWatcherConfig holds optional command/file probe parameters received in a watcher claim.
type BotWatcherConfig struct {
	CWD            string `json:"cwd,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

// BotWatcherTask describes one command or file Bot watcher leased to this Daemon.
type BotWatcherTask struct {
	ID             string           `json:"id"`
	AgentID        string           `json:"agent_id"`
	Name           string           `json:"name"`
	Kind           string           `json:"kind"`
	Target         string           `json:"target"`
	Config         BotWatcherConfig `json:"config"`
	LastDigest     string           `json:"last_digest,omitempty"`
	LastSnapshot   string           `json:"last_snapshot,omitempty"`
	MaxBytes       int              `json:"max_bytes"`
	TimeoutSeconds int              `json:"timeout_seconds"`
}

// BotWatcherClaim is returned by POST /api/v1/machines/bot-watchers/claim.
type BotWatcherClaim struct {
	Assigned bool            `json:"assigned"`
	Watcher  *BotWatcherTask `json:"watcher,omitempty"`
}

// BotWatcherReport submits the SHA-256 digest and bounded snapshot/diff from a local probe.
type BotWatcherReport struct {
	Digest   string `json:"digest,omitempty"`
	Snapshot string `json:"snapshot,omitempty"`
	Diff     string `json:"diff,omitempty"`
	Bytes    int    `json:"bytes,omitempty"`
	Error    string `json:"error,omitempty"`
}

// ClaimBotWatcher claims one due command or file watcher assigned to this machine.
func (c *Client) ClaimBotWatcher(ctx context.Context) (BotWatcherClaim, error) {
	var claim BotWatcherClaim
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/machines/bot-watchers/claim", bytes.NewReader([]byte("{}")), &claim)
	return claim, err
}

// ReportBotWatcher reports the outcome of a claimed local Bot watcher probe.
func (c *Client) ReportBotWatcher(ctx context.Context, watcherID string, report BotWatcherReport) error {
	payload, err := json.Marshal(report)
	if err != nil {
		return err
	}
	path := "/api/v1/machines/bot-watchers/" + url.PathEscape(watcherID) + "/report"
	return c.doJSON(ctx, http.MethodPost, path, bytes.NewReader(payload), nil)
}
