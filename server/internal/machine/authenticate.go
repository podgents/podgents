package machine

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Credential is the result of a machine credential authentication. It is only used for Daemon endpoints:
// all user operations are still decided by workspace membership and unified authorization; a machine credential cannot replace a user session (SEC-01).
type Credential struct {
	MachineID   string
	WorkspaceID string
	// Capacity is the number of runs the machine can execute in parallel; NULL/0 is treated as 1 so a machine that reports no capacity cannot run unbounded in parallel.
	Capacity int
	// Tools is the tool matrix reported by the latest heartbeat; it is used to judge tool capabilities rather than trusting claims made when claiming a run.
	Tools []Tool
	// DaemonVersion is the version reported by the latest heartbeat; the runtime minimum-version gate uses it.
	DaemonVersion string
	// OS/Arch is the platform recorded at registration; artifact downloads are limited to this platform so registration errors are not masked.
	OS   string
	Arch string
}

// Authenticate verifies a machine credential and returns its workspace and capacity.
// Errors match the heartbeat: unbinding or workspace deletion yields machine_revoked, and an expired credential is reported separately.
func (s *Service) Authenticate(ctx context.Context, machineToken string) (Credential, error) {
	token := strings.TrimSpace(machineToken)
	if token == "" {
		return Credential{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "machine_token_missing"})
	}
	var credential Credential
	var capacity *int
	var revokedAt, expiresAt, credentialRevokedAt, workspaceDeletedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT m.id, m.workspace_id, m.capacity, m.tools, coalesce(m.daemon_version, ''), m.os, m.arch, m.revoked_at,
		       c.revoked_at, c.expires_at, w.deleted_at
		FROM machine_credentials c
		JOIN machines m ON m.id = c.machine_id
		JOIN workspaces w ON w.id = c.workspace_id
		WHERE c.token_hash = $1`, hashToken(token),
	).Scan(&credential.MachineID, &credential.WorkspaceID, &capacity, &credential.Tools,
		&credential.DaemonVersion, &credential.OS, &credential.Arch,
		&revokedAt, &credentialRevokedAt, &expiresAt, &workspaceDeletedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Credential{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "machine_token_invalid"})
		}
		return Credential{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if revokedAt != nil || credentialRevokedAt != nil || workspaceDeletedAt != nil {
		return Credential{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "machine_revoked"})
	}
	now := s.now()
	if expiresAt != nil && !expiresAt.After(now) {
		return Credential{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{
			"reason": "machine_credential_expired", "expires_at": expiresAt,
		})
	}
	if capacity != nil && *capacity > 0 {
		credential.Capacity = *capacity
	} else {
		credential.Capacity = 1
	}
	if credential.Tools == nil {
		credential.Tools = []Tool{}
	}
	return credential, nil
}

// SupportsCapability reports whether a tool capability reported by the machine is supported.
// unverified/missing both return false: without evidence it is not treated as supported (AG-01, EX-05).
func (c Credential) SupportsCapability(tool, capability string) bool {
	for _, item := range c.Tools {
		if item.Tool != tool {
			continue
		}
		for _, candidate := range item.Capabilities {
			if candidate.Name == capability {
				return candidate.Status == "supported"
			}
		}
	}
	return false
}
