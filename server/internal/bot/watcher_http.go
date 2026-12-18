package bot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

type watcherProbeOutcome struct {
	Digest   string
	RawBody  []byte
	Snapshot string
	Diff     string
	Error    string
}

var headSnapshotHeaderKeys = []string{"Content-Length", "Content-Type", "ETag", "Last-Modified"}

func (s *Service) fetchHTTPWatcher(ctx context.Context, w Watcher) watcherProbeOutcome {
	parsed, err := ValidateWatcherURL(w.Target)
	if err != nil {
		return watcherProbeOutcome{Error: "ssrf_blocked_url"}
	}
	method := w.Config.Method
	if method != http.MethodHead {
		method = http.MethodGet
	}
	timeoutSec := w.Config.TimeoutSeconds
	if timeoutSec <= 0 || timeoutSec > MaxHTTPWatcherTimeoutSeconds {
		timeoutSec = DefaultHTTPWatcherTimeoutSeconds
	}
	timeout := time.Duration(timeoutSec) * time.Second
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, method, parsed.String(), nil)
	if err != nil {
		return watcherProbeOutcome{Error: "invalid_request"}
	}
	req.Header.Set("User-Agent", "PodGents-BotWatcher/1.0")
	for k, v := range w.Config.Headers {
		if !blockedWatcherHeaderKeys[strings.ToLower(k)] {
			req.Header.Set(k, v)
		}
	}

	client := s.httpClient
	if client == nil {
		client = newSafeWatcherHTTPClient(timeout)
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || reqCtx.Err() != nil {
			return watcherProbeOutcome{Error: "request_timeout"}
		}
		return watcherProbeOutcome{Error: truncateRunes(err.Error(), MaxWatcherErrorRunes)}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return watcherProbeOutcome{Error: fmt.Sprintf("http_status_%d", resp.StatusCode)}
	}

	var body []byte
	if method == http.MethodHead {
		body = []byte(formatHeadSnapshot(resp))
	} else {
		limited, rErr := io.ReadAll(io.LimitReader(resp.Body, MaxHTTPWatcherBytes+1))
		if rErr != nil {
			if errors.Is(rErr, context.DeadlineExceeded) || reqCtx.Err() != nil {
				return watcherProbeOutcome{Error: "request_timeout"}
			}
			return watcherProbeOutcome{Error: "response_read_failed"}
		}
		if len(limited) > MaxHTTPWatcherBytes {
			return watcherProbeOutcome{Error: "response_too_large"}
		}
		body = limited
	}
	sum := sha256.Sum256(body)
	return watcherProbeOutcome{
		Digest:   hex.EncodeToString(sum[:]),
		RawBody:  body,
		Snapshot: sanitizeSnapshotUTF8(body, MaxWatcherSnapshotBytes),
	}
}

func formatHeadSnapshot(resp *http.Response) string {
	var b strings.Builder
	fmt.Fprintf(&b, "status: %d\n", resp.StatusCode)
	for _, k := range headSnapshotHeaderKeys {
		if v := strings.TrimSpace(resp.Header.Get(k)); v != "" {
			fmt.Fprintf(&b, "%s: %s\n", strings.ToLower(k), v)
		}
	}
	return b.String()
}

func (s *Service) scanDueHTTPWatchers(ctx context.Context) error {
	now := s.now().UTC()
	leaseCutoff := now.Add(-WatcherClaimLease)
	type candidate struct{ workspaceID, agentID, watcherID string }
	candidates, err := sqlkit.QueryAllCap(ctx, s.pool, 20, `
		SELECT w.workspace_id::text, w.agent_id::text, w.id::text
		FROM agent_bot_watchers w
		JOIN agent_bots b ON b.workspace_id = w.workspace_id AND b.agent_id = w.agent_id
		JOIN agents a ON a.workspace_id = w.workspace_id AND a.id = w.agent_id
		WHERE w.enabled AND w.kind = 'http'
		  AND w.next_check_at IS NOT NULL AND w.next_check_at <= $1
		  AND (w.claimed_at IS NULL OR w.claimed_at <= $2)
		  AND b.enabled AND NOT b.autonomy_paused
		  AND a.enabled AND a.deleted_at IS NULL AND a.archived_at IS NULL
		ORDER BY w.next_check_at ASC, w.id ASC
		LIMIT 20`,
		func(sc sqlkit.Scanner) (candidate, error) {
			var c candidate
			err := sc.Scan(&c.workspaceID, &c.agentID, &c.watcherID)
			return c, err
		}, now, leaseCutoff)
	if err != nil || len(candidates) == 0 {
		return err
	}

	const httpWatcherConcurrency = 4
	workers := min(httpWatcherConcurrency, len(candidates))
	jobs := make(chan candidate)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range jobs {
				if err := s.processDueHTTPWatcher(ctx, c.workspaceID, c.agentID, c.watcherID); err != nil {
					s.logger.Warn("bot_http_watcher_check_failed",
						"workspace_id", c.workspaceID, "agent_id", c.agentID, "watcher_id", c.watcherID, "error", err)
				}
			}
		}()
	}
	for _, c := range candidates {
		select {
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return ctx.Err()
		case jobs <- c:
		}
	}
	close(jobs)
	wg.Wait()
	return nil
}

func (s *Service) processDueHTTPWatcher(ctx context.Context, workspaceID, agentID, watcherID string) error {
	now := s.now().UTC()
	leaseCutoff := now.Add(-WatcherClaimLease)
	claimed, err := sqlkit.QueryOne(ctx, s.pool, `
		UPDATE agent_bot_watchers
		SET claimed_at = $4
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		  AND enabled AND kind = 'http'
		  AND next_check_at IS NOT NULL AND next_check_at <= $4
		  AND (claimed_at IS NULL OR claimed_at <= $5)
		RETURNING `+watcherColumns, scanWatcherRow, workspaceID, agentID, watcherID, now, leaseCutoff)
	if sqlkit.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	probe := s.fetchHTTPWatcher(ctx, claimed.Watcher)
	_, err = s.applyWatcherProbe(ctx, workspaceID, agentID, watcherID, "", probe, systemWatcherSource(), RequestMeta{})
	return err
}
