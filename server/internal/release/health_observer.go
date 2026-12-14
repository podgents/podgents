package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
)

// app_env_changes.result is the durable, per-attempt part of the release record.
// The queue only accelerates delivery. A restart resumes from the last saved sample.
func (s *Service) enqueueHealth(id string) {
	select {
	case s.healthQueue <- id:
	default:
	}
}

func (h HealthReceipt) interval() time.Duration {
	return min(15*time.Second, max(100*time.Millisecond, h.EndsAt.Sub(h.StartedAt)/4))
}

func (s *Service) RunHealthObserver(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	workers := make(chan struct{}, 4)
	// Drain active cluster reads before the service and its database pool shut down.
	defer func() {
		for range cap(workers) {
			workers <- struct{}{}
		}
	}()
	restore := func() {
		rows, err := s.pool.Query(ctx, `SELECT id::text FROM app_env_changes
			WHERE result->>'health_pending' = 'true'
			AND (NOT (result ? 'health_retry') OR updated_at <= now() - interval '1 minute')
			ORDER BY updated_at, id LIMIT 256`)
		if err != nil {
			s.opts.Logger.Error("health_resume_failed", "error", err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				s.enqueueHealth(id)
			}
		}
	}
	restore()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			restore()
		case id := <-s.healthQueue:
			select {
			case <-ctx.Done():
				return
			case workers <- struct{}{}:
			}
			go func() {
				defer func() { <-workers }()
				delay, err := s.observeHealth(ctx, id)
				if err != nil {
					s.opts.Logger.Warn("health_observation_failed", "change_id", id, "error", err)
					// A failed row must yield its place in the bounded recovery batch.
					if _, retryErr := s.pool.Exec(ctx, `UPDATE app_env_changes SET updated_at=now(),
						result=result || '{"health_retry":true}'::jsonb WHERE id=$1 AND result->>'health_pending'='true'`, id); retryErr != nil && ctx.Err() == nil {
						s.opts.Logger.Warn("health_retry_failed", "change_id", id, "error", retryErr)
					}
					return
				}
				if delay > 0 {
					time.AfterFunc(delay, func() {
						if ctx.Err() == nil {
							s.enqueueHealth(id)
						}
					})
				}
			}()
		}
	}
}

type healthJob struct {
	workspace, app, env, release, topic, user string
	partial                                   bool
	targets                                   []Target
	components                                []app.ComponentConfig
	receipt                                   HealthReceipt
}

func (s *Service) observeHealth(ctx context.Context, id string) (time.Duration, error) {
	var j healthJob
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT c.workspace_id, c.app_id, c.environment_id, c.release_id, c.state='partial',
		coalesce(u.topic_id::text,''), coalesce(u.origin_user_id::text,''), c.result->'health_receipt',
		r.snapshot->'config'->'components'
		FROM app_env_changes c JOIN releases r ON r.id=c.release_id AND r.workspace_id=c.workspace_id
		LEFT JOIN runs u ON u.workspace_id=c.workspace_id AND u.id=coalesce(c.agent_run_id,r.agent_run_id)
		WHERE c.id=$1 AND c.result->>'health_pending'='true'
		AND (NOT (c.result ? 'health_retry') OR c.updated_at <= now() - interval '1 minute')`, id).Scan(&j.workspace, &j.app, &j.env, &j.release,
		&j.partial, &j.topic, &j.user, &raw, &j.components)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	h := &j.receipt
	if err := json.Unmarshal(raw, h); err != nil {
		return 0, err
	}
	if h.Status == "observing" {
		if h.ObservedAt != nil {
			next := h.ObservedAt.Add(h.interval())
			if next.After(h.EndsAt) {
				next = h.EndsAt
			}
			if delay := next.Sub(s.now()); delay > 0 {
				return delay, nil
			}
		}
		j.targets, err = s.loadTargets(ctx, j.workspace, j.release)
		if err != nil {
			return 0, err
		}
		current, err := currentChange(ctx, s.pool, id, "")
		if err != nil {
			return 0, err
		}
		if current {
			sampleCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			s.sampleHealth(sampleCtx, &j, s.now())
			cancel()
			current, err = currentChange(ctx, s.pool, id, "")
			if err != nil {
				return 0, err
			}
		}
		if !current {
			*h = HealthReceipt{ID: id, StartedAt: h.StartedAt, EndsAt: h.EndsAt, Status: "superseded"}
		}
		// Optimistic comparison prevents overlapping workers from counting a log interval twice.
		tag, err := s.pool.Exec(ctx, `UPDATE app_env_changes SET updated_at=now(),
			result=jsonb_set(result-'health_retry','{health_receipt}',$2::jsonb)
			WHERE id=$1 AND result->'health_receipt'=$3::jsonb AND result->>'health_pending'='true'`, id, marshaled(h), raw)
		if err != nil || tag.RowsAffected() == 0 {
			return 0, err
		}
		if h.Status == "observing" {
			return max(time.Millisecond, min(h.interval(), h.EndsAt.Sub(s.now()))), nil
		}
	}
	if j.topic != "" && s.opts.PostNotice != nil {
		// Only references and the verdict travel with the topic. Its readers fetch details as themselves.
		label := map[string]string{"healthy": "健康", "degraded": "退化", "inconclusive": "采样不足", "superseded": "已被后续变更取代"}[h.Status]
		body := fmt.Sprintf("发布 %s · 健康回执：%s", j.release[:8], label)
		err = s.opts.PostNotice(ctx, j.workspace, j.topic, j.user, "release-health:"+id, body, map[string]any{
			"type": "release_health", "app_id": j.app, "release_id": j.release, "receipt_id": id,
		})
		if err != nil {
			if retryHealthNotice(err) {
				return 0, err
			}
			s.opts.Logger.Warn("health_notice_undeliverable", "change_id", id, "error", err)
		}
	}
	_, err = s.pool.Exec(ctx, `UPDATE app_env_changes SET result=result-'health_pending'-'health_retry' WHERE id=$1`, id)
	return 0, err
}

func retryHealthNotice(err error) bool {
	var apiErr v1.APIError
	return !errors.As(err, &apiErr) || apiErr.Retryable
}

// A later release, retry, restart or scale invalidates attribution, including when it began
// during a cluster read. The guarded rollback checks again under the environment change lock.
func currentChange(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id, except string) (bool, error) {
	var current bool
	err := q.QueryRow(ctx, `SELECT NOT EXISTS (
		SELECT 1 FROM app_env_changes n WHERE n.workspace_id=c.workspace_id AND n.app_id=c.app_id
		AND n.environment_id=c.environment_id AND n.started_at>c.started_at AND n.id::text<>$2
		AND NOT (n.state='failed' AND n.result->>'reason' IS NOT DISTINCT FROM 'stale_receipt'))
		AND NOT EXISTS (SELECT 1 FROM release_targets t WHERE t.release_id=c.release_id AND t.state='succeeded'
		AND NOT EXISTS (SELECT 1 FROM deployment_targets d WHERE d.workspace_id=c.workspace_id AND d.app_id=c.app_id
		AND d.environment_id=c.environment_id AND d.cluster_id=t.cluster_id AND d.last_release_id=c.release_id AND d.state='succeeded'))
		FROM app_env_changes c WHERE c.id=$1`, id, except).Scan(&current)
	return current, err
}

func (s *Service) loadHealth(ctx context.Context, workspace string, r *Release) error {
	var appName, envName string
	err := s.pool.QueryRow(ctx, `SELECT c.result->'health_receipt', a.name, e.name FROM app_env_changes c
		JOIN apps a ON a.id=c.app_id JOIN environments e ON e.id=c.environment_id
		WHERE c.workspace_id=$1 AND c.app_id=$2 AND c.environment_id=$3 AND c.release_id=$4
		ORDER BY c.started_at DESC LIMIT 1`, workspace, r.AppID, r.EnvironmentID, r.ID).Scan(&r.HealthReceipt, &appName, &envName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errUnavailable("")
	}
	h := r.HealthReceipt
	if h == nil {
		return nil
	}
	h.AppName, h.EnvironmentName = appName, envName
	if h.Status != "degraded" {
		return nil
	}
	current, err := currentChange(ctx, s.pool, h.ID, "")
	if err != nil {
		return errUnavailable("")
	}
	if current {
		h.RollbackID, err = s.rollbackCandidate(ctx, workspace, r.AppID, r.EnvironmentID, h.ID)
	}
	return err
}

// Use the preceding successful snapshot in this environment, never a partial, known
// degraded, or identical deployment. Existing rollback prechecks still apply.
func (s *Service) rollbackCandidate(ctx context.Context, workspace, appID, env, receiptID string) (string, error) {
	var candidate string
	err := s.pool.QueryRow(ctx, `SELECT prev.id FROM app_env_changes c
		JOIN releases r ON r.id=c.release_id JOIN app_env_changes p ON p.workspace_id=c.workspace_id
		AND p.app_id=c.app_id AND p.environment_id=c.environment_id AND p.started_at<c.started_at
		JOIN releases prev ON prev.id=p.release_id
		WHERE c.id=$1 AND c.workspace_id=$2 AND c.app_id=$3 AND c.environment_id=$4
		AND c.result->'health_receipt'->>'status'='degraded' AND p.state='succeeded' AND prev.state='succeeded'
		AND prev.snapshot_digest<>r.snapshot_digest AND coalesce(p.result->'health_receipt'->>'status','')<>'degraded'
		ORDER BY p.started_at DESC LIMIT 1`, receiptID, workspace, appID, env).Scan(&candidate)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", errUnavailable("")
	}
	return candidate, nil
}
