package httpapi

import (
	"encoding/base64"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/runtoken"
)

// runTokenTTL is the run token lifetime. Runs are bounded by leases and terminal-state checks,
// so a generous cap keeps long tasks from losing platform access if the token expires first;
// run state rejects tokens after the run ends.
const runTokenTTL = 12 * time.Hour

// runTokenSecret derives the run token signing key from the validated envelope encryption key.
// It returns nil when the config is missing or invalid: no token is issued then, and the agent
// can only do local work that needs no platform access. This fails closed instead of falling
// back to allowing platform calls without credentials.
func (s *Server) runTokenSecret() []byte {
	encoded := strings.TrimSpace(s.Config.Secrets.EncryptionKey)
	if encoded == "" {
		return nil
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(decoded) == 0 {
		return nil
	}
	return decoded
}

// mintRunToken issues a run token for a lease. An empty lease means there is no work, so no token is issued.
//
// workspaceID comes from the machine credentials, not a client-writable field: the run token's workspace matches the machine's.
func (s *Server) mintRunToken(lease *v1.RunLease, workspaceID string) {
	if lease == nil || lease.RunID == "" || lease.OriginUserID == "" || workspaceID == "" {
		return
	}
	secret := s.runTokenSecret()
	if secret == nil {
		return
	}
	lease.RunToken = runtoken.Sign(secret, runtoken.Claims{
		RunID:        lease.RunID,
		AttemptID:    lease.AttemptID,
		AgentID:      lease.AgentID,
		WorkspaceID:  workspaceID,
		OriginUserID: lease.OriginUserID,
		ExpiresAt:    s.now().Add(runTokenTTL).Unix(),
	})
}
