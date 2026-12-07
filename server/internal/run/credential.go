package run

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// CredentialSubject is the run fact a run credential is bound to.
//
// All entry points (CLI commands, tool proxies and interactive sessions) share one
// rule set: the token expires as soon as the run ends, a lost lease rejects with
// lease_lost, and a request may only touch the topic its own run belongs to.
type CredentialSubject struct {
	RunID      string
	TopicID    string
	Provenance string
}

// AuthorizeCredential checks that a run credential may still perform platform
// operations and returns the run fact it is bound to.
//
// Checks run in the same order as run.Service.AuthorizeTool (run terminal state,
// then current attempt, then lease); only the credential source differs, since here
// it is a control-plane issued token with no machine credential behind it.
// Stateless HMAC tokens cannot be revoked, so every request must re-read the run
// fact instead of trusting the token's expiry alone.
func (s *Service) AuthorizeCredential(ctx context.Context, workspaceID, runID, attemptID string) (CredentialSubject, error) {
	item, err := s.loadRun(ctx, s.pool, workspaceID, runID, false)
	if err != nil {
		return CredentialSubject{}, err
	}
	if v1.IsTerminalRun(v1.RunState(item.State)) {
		return CredentialSubject{}, v1.NewAPIError(v1.ErrOperationVoided, map[string]any{
			"reason": "run_finished", "run_id": item.ID,
		})
	}
	if item.CurrentAttemptID == "" || attemptID != item.CurrentAttemptID {
		return CredentialSubject{}, v1.NewAPIError(v1.ErrAttemptSuperseded, map[string]any{
			"attempt_id": attemptID, "current_attempt_id": item.CurrentAttemptID,
			"reason": "attempt_superseded",
		})
	}
	var leaseExpiresAt *time.Time
	if err := s.pool.QueryRow(ctx, `
		SELECT lease_expires_at FROM run_attempts
		WHERE workspace_id = $1 AND run_id = $2 AND id = $3`,
		workspaceID, runID, attemptID).Scan(&leaseExpiresAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CredentialSubject{}, v1.NewAPIError(v1.ErrAttemptSuperseded, map[string]any{
				"attempt_id": attemptID, "reason": "attempt_superseded",
			})
		}
		return CredentialSubject{}, unavailable()
	}
	if leaseExpiresAt != nil && !s.now().Before(*leaseExpiresAt) {
		return CredentialSubject{}, leaseLost(item.ID)
	}
	return CredentialSubject{RunID: item.ID, TopicID: item.TopicID, Provenance: item.Provenance}, nil
}
