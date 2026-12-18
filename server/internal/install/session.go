package install

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ProgressInput is the progress and failure reason reported by the script.
type ProgressInput struct {
	Stage        string          `json:"stage"`
	MachineID    string          `json:"machine_id"`
	Failure      *ProgressFailed `json:"failure"`
	ArtifactSize int64           `json:"-"`
}

// ProgressFailed is the failure stage and stable reason code.
type ProgressFailed struct {
	Stage  string `json:"stage"`
	Reason string `json:"reason"`
}

// Session is the connect session state polled by the page.
type Session struct {
	SessionID        string          `json:"session_id"`
	ExpiresAt        time.Time       `json:"expires_at"`
	State            string          `json:"state"`
	MachineID        *string         `json:"machine_id"`
	MachineState     *string         `json:"machine_state"`
	LastSeenAt       *time.Time      `json:"last_seen_at"`
	Stage            *string         `json:"stage"`
	Failure          *ProgressFailed `json:"failure"`
	ArtifactsVersion string          `json:"artifacts_version,omitempty"`
}

// tokenRecord is the session view of a connect token.
type tokenRecord struct {
	ID              string
	WorkspaceID     string
	ExpiresAt       time.Time
	UsedAt          *time.Time
	MachineID       *string
	Stage           *string
	FailureStage    *string
	FailureReason   *string
	ProgressAt      *time.Time
	ArtifactVersion *string
}

// Token usage modes: download endpoints require an unused token; progress may
// continue after enroll.
const (
	tokenMustBeUnused = false
	tokenMayBeUsed    = true
)

// Progress records progress reported by the install script. The script authenticates
// by token, so no session_id is needed.
func (s *Service) Progress(ctx context.Context, plainToken string, in ProgressInput) error {
	record, err := s.authorizeToken(ctx, plainToken, tokenMayBeUsed, true)
	if err != nil {
		return err
	}
	stage := strings.TrimSpace(in.Stage)
	var failureStage, failureReason string
	if in.Failure != nil {
		failureStage = strings.TrimSpace(in.Failure.Stage)
		failureReason = strings.TrimSpace(in.Failure.Reason)
		if !validFailureStages[failureStage] || !validReasons[failureReason] {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "failure"})
		}
	}
	if stage == "" && failureStage == "" {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "stage"})
	}
	if stage != "" && !validStages[stage] {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "stage"})
	}
	if stage == StageReusedExisting {
		if record.UsedAt != nil {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "connect_token_used"})
		}
		if strings.TrimSpace(in.MachineID) == "" {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
		}
		if err := s.assertReusableMachine(ctx, record.WorkspaceID, in.MachineID); err != nil {
			return err
		}
	} else if stage != "" && strings.TrimSpace(in.MachineID) != "" {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}

	machineID := record.MachineID
	if stage == StageReusedExisting {
		id := strings.TrimSpace(in.MachineID)
		machineID = &id
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE machine_connect_tokens
		SET progress_stage = COALESCE(NULLIF($2, ''), progress_stage),
		    failure_stage = $3,
		    failure_reason = $4,
		    progress_at = $5,
		    machine_id = COALESCE($6, machine_id)
		WHERE id = $1`,
		record.ID, stage, sqlkit.NullString(failureStage), sqlkit.NullString(failureReason), s.now(), machineID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return nil
}

func (s *Service) assertReusableMachine(ctx context.Context, workspaceID, machineID string) error {
	revokedAt, err := sqlkit.QueryScalar[*time.Time](ctx, s.pool,
		`SELECT revoked_at FROM machines WHERE id = $1 AND workspace_id = $2`, machineID, workspaceID)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
		}
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if revokedAt != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id", "reason": "machine_revoked"})
	}
	return nil
}

// authorizeToken validates a connect token. Error semantics match enroll: unknown
// token 401, used/expired 409.
func (s *Service) authorizeToken(ctx context.Context, plainToken string, allowUsed, forUpdate bool) (tokenRecord, error) {
	if s.pool == nil {
		return tokenRecord{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	token := strings.TrimSpace(plainToken)
	if token == "" {
		return tokenRecord{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "connect_token_invalid"})
	}
	query := `
		SELECT id, workspace_id, expires_at, used_at, machine_id, progress_stage,
		       failure_stage, failure_reason, progress_at, artifacts_version
		FROM machine_connect_tokens WHERE token_hash = $1`
	if forUpdate {
		query += " FOR UPDATE"
	}
	record, err := sqlkit.QueryOne(ctx, s.pool, query, func(row sqlkit.Scanner) (tokenRecord, error) {
		var r tokenRecord
		err := row.Scan(&r.ID, &r.WorkspaceID, &r.ExpiresAt, &r.UsedAt, &r.MachineID,
			&r.Stage, &r.FailureStage, &r.FailureReason, &r.ProgressAt, &r.ArtifactVersion)
		return r, err
	}, hashToken(token))
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return tokenRecord{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "connect_token_invalid"})
		}
		return tokenRecord{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if record.UsedAt != nil && !allowUsed {
		return tokenRecord{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "connect_token_used"})
	}
	if !record.ExpiresAt.After(s.now()) {
		return tokenRecord{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "connect_token_expired", "expires_at": record.ExpiresAt,
		})
	}
	return record, nil
}

type sessionRow struct {
	record      tokenRecord
	machineID   *string
	daemonState *string
	lastSeenAt  *time.Time
	revokedAt   *time.Time
}

// Session returns the state of one connect session in workspaces visible to the caller.
func (s *Service) Session(ctx context.Context, allowedWorkspaces []string, sessionID string) (Session, error) {
	if s.pool == nil {
		return Session{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if _, err := uuid.Parse(sessionID); err != nil || len(allowedWorkspaces) == 0 {
		return Session{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	row, err := sqlkit.QueryOne(ctx, s.pool, `
		SELECT t.id, t.expires_at, t.used_at, t.machine_id, t.progress_stage,
		       t.failure_stage, t.failure_reason, t.artifacts_version,
		       m.id, m.daemon_state, m.last_seen_at, m.revoked_at
		FROM machine_connect_tokens t
		LEFT JOIN machines m ON m.id = t.machine_id
		WHERE t.id = $1 AND t.workspace_id = ANY($2)`,
		func(sc sqlkit.Scanner) (sessionRow, error) {
			var out sessionRow
			err := sc.Scan(&out.record.ID, &out.record.ExpiresAt, &out.record.UsedAt, &out.record.MachineID, &out.record.Stage,
				&out.record.FailureStage, &out.record.FailureReason, &out.record.ArtifactVersion,
				&out.machineID, &out.daemonState, &out.lastSeenAt, &out.revokedAt)
			return out, err
		}, sessionID, allowedWorkspaces)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return Session{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Session{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	session := Session{SessionID: row.record.ID, ExpiresAt: row.record.ExpiresAt, Stage: row.record.Stage}
	if row.record.ArtifactVersion != nil {
		session.ArtifactsVersion = *row.record.ArtifactVersion
	}
	if row.record.FailureStage != nil || row.record.FailureReason != nil {
		failure := &ProgressFailed{}
		if row.record.FailureStage != nil {
			failure.Stage = *row.record.FailureStage
		}
		if row.record.FailureReason != nil {
			failure.Reason = *row.record.FailureReason
		}
		session.Failure = failure
	}
	session.MachineID = row.machineID
	if row.machineID != nil {
		state := deriveMachineState(row.daemonState, row.lastSeenAt, row.revokedAt, s.now(), s.opts.OfflineAfter)
		session.MachineState = &state
		session.LastSeenAt = row.lastSeenAt
	}
	session.State = deriveSessionState(row.record, row.machineID, row.revokedAt, s.now())
	return session, nil
}

// deriveSessionState derives the session state in priority order:
// revoked > reused > enrolled > expired > pending.
func deriveSessionState(record tokenRecord, machineID *string, revokedAt *time.Time, now time.Time) string {
	switch {
	case machineID != nil && revokedAt != nil:
		return StateRevoked
	case record.Stage != nil && *record.Stage == StageReusedExisting:
		return StateReused
	case record.UsedAt != nil:
		return StateEnrolled
	case !record.ExpiresAt.After(now):
		return StateExpired
	default:
		return StatePending
	}
}

// deriveMachineState derives online state from server-side observations; clients
// cannot claim to be online.
func deriveMachineState(stored *string, lastSeenAt *time.Time, revokedAt *time.Time, now time.Time, offlineAfter time.Duration) string {
	if revokedAt != nil {
		return "offline"
	}
	if lastSeenAt == nil {
		return "unknown"
	}
	if now.Sub(*lastSeenAt) <= offlineAfter {
		return "online"
	}
	return "offline"
}
