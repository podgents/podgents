package httpapi

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/identity"
)

// maxJSONBody limits the JSON request body; secrets and file content do not use this path.
const maxJSONBody = 1 << 20

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func requestMeta(r *http.Request) identity.RequestMeta {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	return identity.RequestMeta{
		RequestID: requestID(r.Context()),
		TraceID:   traceID(r.Context()),
		ClientIP:  host,
	}
}

// authRequestMeta scopes login limits to the first untrusted hop. Only X-Forwarded-For
// is accepted: other headers may pass through a proxy unmodified.
func (s *Server) authRequestMeta(r *http.Request) identity.RequestMeta {
	meta := requestMeta(r)
	peer, err := netip.ParseAddr(meta.ClientIP)
	if err != nil {
		return meta
	}
	peer = peer.Unmap()
	meta.ClientIP = peer.String()
	trusted := func(ip netip.Addr) bool {
		for _, prefix := range s.Config.HTTP.TrustedProxyCIDRs {
			if prefix.Contains(ip) {
				return true
			}
		}
		return false
	}
	if !trusted(peer) {
		return meta
	}
	// Walk all header lines from the socket inward. Never skip a malformed hop
	// or accept a client-supplied prefix to the left of the trust boundary.
	lines := r.Header.Values("X-Forwarded-For")
	const maxHops = 32
	hops := 0
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		for {
			hops++
			if hops > maxHops {
				return meta
			}
			comma := strings.LastIndexByte(line, ',')
			ip, err := netip.ParseAddr(strings.TrimSpace(line[comma+1:]))
			if err != nil || ip.Zone() != "" {
				return meta
			}
			ip = ip.Unmap()
			if !trusted(ip) {
				meta.ClientIP = ip.String()
				return meta
			}
			if comma < 0 {
				break
			}
			line = line[:comma]
		}
	}
	return meta
}

// decodeBody decodes the JSON request body; failures return invalid_argument without leaking parse details.
func decodeBody(r *http.Request, dst any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxJSONBody))
	if err := decoder.Decode(dst); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_json_body"})
	}
	if decoder.More() {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_json_body"})
	}
	return nil
}

// decodeOptionalBody decodes an optional JSON request body; an empty body leaves dst untouched while malformed JSON fails.
func decodeOptionalBody(r *http.Request, dst any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody))
	if err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_json_body"})
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	if err := decoder.Decode(dst); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_json_body"})
	}
	if decoder.More() {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_json_body"})
	}
	return nil
}

// membershipFrom reads the membership placed in context by requireWorkspace.
func membershipFrom(r *http.Request) (auth.Membership, bool) {
	value, ok := r.Context().Value(contextKeyMembership).(auth.Membership)
	return value, ok
}

// authorize is the unified authorization entry for all business endpoints.
func (s *Server) authorize(r *http.Request, point v1.PermissionPoint, appID string) error {
	principal, ok := principalFrom(r.Context())
	if !ok {
		return v1.NewAPIError(v1.ErrUnauthorized, nil)
	}
	if principal.Run != nil {
		return nil
	}
	membership, ok := membershipFrom(r)
	if !ok {
		return v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	decision := authz.Decide(authz.Actor{
		Kind:        authz.ActorUser,
		ID:          principal.UserID,
		WorkspaceID: membership.WorkspaceID,
		Role:        membership.Role,
		Permissions: membership.Permissions,
		AppIDs:      membership.AppIDs,
	}, authz.Request{
		WorkspaceID: membership.WorkspaceID,
		Point:       point,
		AppID:       appID,
	}, s.now())
	if decision.Allowed {
		return nil
	}
	details := map[string]any{"permission_point": string(point)}
	if apiErr := v1.NewAPIError(decision.Code, details); decision.Code != "" {
		return apiErr
	}
	return v1.NewAPIError(v1.ErrForbidden, details)
}

// can reports whether the caller holds the permission point now without writing a response.
func (s *Server) can(r *http.Request, point v1.PermissionPoint, appID string) bool {
	principal, ok := principalFrom(r.Context())
	if !ok {
		return false
	}
	if principal.Run != nil {
		return s.agentHasPoint(r.Context(), principal.Run, point, appID)
	}
	membership, ok := membershipFrom(r)
	if !ok {
		return false
	}
	decision := authz.Decide(authz.Actor{
		Kind:        authz.ActorUser,
		ID:          principal.UserID,
		WorkspaceID: membership.WorkspaceID,
		Role:        membership.Role,
		Permissions: membership.Permissions,
		AppIDs:      membership.AppIDs,
	}, authz.Request{
		WorkspaceID: membership.WorkspaceID,
		Point:       point,
		AppID:       appID,
	}, s.now())
	return decision.Allowed
}

// canAny reports whether the caller holds at least one of the listed points.
func (s *Server) canAny(r *http.Request, points ...v1.PermissionPoint) bool {
	for _, point := range points {
		if s.can(r, point, "") {
			return true
		}
	}
	return false
}

func (s *Server) serviceUnavailable() error {
	return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "service_not_configured"})
}

func (s *Server) requireIdentity() error {
	if s.Identity == nil {
		return s.serviceUnavailable()
	}
	return nil
}

func (s *Server) requireTeam() error {
	if s.Team == nil {
		return s.serviceUnavailable()
	}
	return nil
}

func (s *Server) invalidateAuthUser(userID string) {
	if s.Identity != nil && userID != "" {
		s.Identity.InvalidateUser(userID)
	}
}

func (s *Server) invalidateAuthWorkspace(workspaceID string) {
	if s.Identity != nil && workspaceID != "" {
		s.Identity.InvalidateWorkspace(workspaceID)
	}
}

// pathParam reads a path parameter so handlers do not each import chi.
func pathParam(r *http.Request, name string) string { return chi.URLParam(r, name) }
