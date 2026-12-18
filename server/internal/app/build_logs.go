package app

import (
	"context"
	"unicode/utf8"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/logstore"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) buildLogs(ctx context.Context, buildID string, limit int) ([]BuildLog, error) {
	page, err := s.BuildLogs(ctx, buildID, limit, 0)
	return page.Logs, err
}

// BuildLogs reads build logs backward by beforeSeq: entries with seq < beforeSeq are returned in ascending seq order.
func (s *Service) BuildLogs(ctx context.Context, buildID string, limit int, beforeSeq int64) (BuildLogPage, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	items, err := sqlkit.QueryAllCap(ctx, s.pool, limit+1, `
		SELECT seq, at, level, coalesce(stage, ''), message
		FROM (
			SELECT seq, at, level, stage, message FROM app_build_logs
			WHERE build_id = $1 AND ($3 <= 0 OR seq < $3)
			ORDER BY seq DESC LIMIT $2
		) recent ORDER BY seq`, func(row sqlkit.Scanner) (BuildLog, error) {
		var item BuildLog
		if err := row.Scan(&item.Seq, &item.At, &item.Level, &item.Stage, &item.Message); err != nil {
			return BuildLog{}, err
		}
		item.At = item.At.UTC()
		return item, nil
	}, buildID, limit+1, beforeSeq)
	if err != nil {
		return BuildLogPage{}, errUnavailable("")
	}
	page := BuildLogPage{Logs: items}
	if len(items) > limit {
		page.Truncated = true
		page.Logs = items[1:]
	}
	if page.Truncated && len(page.Logs) > 0 {
		next := page.Logs[0].Seq
		page.NextBeforeSeq = &next
	}
	return page, nil
}

func (s *Service) appendBuildLog(ctx context.Context, buildID, level, stage, message string) error {
	if level != "warn" && level != "error" {
		level = "info"
	}
	if len(message) > 4000 {
		cut := 4000
		for cut > 0 && !utf8.RuneStart(message[cut]) {
			cut--
		}
		message = message[:cut]
	}
	now := s.now()
	seq, err := sqlkit.QueryScalar[int64](ctx, s.pool, `
		INSERT INTO app_build_logs (build_id, seq, at, level, stage, message)
		VALUES ($1, (SELECT coalesce(max(seq), 0) + 1 FROM app_build_logs WHERE build_id = $1), $2, $3, $4, $5)
		RETURNING seq`, buildID, now, level, stage, message)
	if err != nil {
		return err
	}
	if s.logs != nil {
		var wsID, appID string
		if err := s.pool.QueryRow(ctx, `SELECT workspace_id::text, app_id::text FROM app_builds WHERE id = $1`, buildID).Scan(&wsID, &appID); err == nil {
			_ = s.logs.WriteBatch(ctx, []logstore.Entry{{
				WorkspaceID: wsID,
				TS:          now,
				Source:      "build",
				ResourceID:  buildID,
				Scope:       map[string]any{"app_id": appID, "stage": stage},
				Level:       level,
				Message:     message,
			}})
		}
	}
	_, err = s.pool.Exec(ctx, `
		DELETE FROM app_build_logs
		WHERE build_id = $1 AND seq <= $2`, buildID, seq-int64(s.opts.MaxLogEntries))
	return err
}

func (s *Service) emitBuildStage(ctx context.Context, workspaceID, appID, buildID, stage, kind, retryOf string) {
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppBuildStageChanged,
		Subject:     v1.Subject{AppID: appID, BuildID: buildID},
		Causality:   v1.Causality{TraceID: buildID, CorrelationID: buildID},
		Payload:     mustPayload(v1.AppBuildStageChangedPayload{Stage: stage, Kind: kind, RetryOf: retryOf}),
	})
}

func (s *Service) emitBuildFinished(ctx context.Context, workspaceID, buildID, state, stage, versionID, code, message string) {
	appID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT app_id::text FROM app_builds WHERE workspace_id = $1 AND id = $2`,
		workspaceID, buildID)
	if err != nil {
		return
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppBuildFinished,
		Subject:     v1.Subject{AppID: appID, BuildID: buildID},
		Causality:   v1.Causality{TraceID: buildID, CorrelationID: buildID},
		Payload: mustPayload(v1.AppBuildFinishedPayload{
			State: state, Stage: stage, AppVersionID: versionID, Code: code, Message: message,
		}),
	})
}
