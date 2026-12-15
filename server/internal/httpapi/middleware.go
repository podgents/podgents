package httpapi

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/runtoken"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

type contextKey string

const (
	contextKeyRequestID   contextKey = "request_id"
	contextKeyTraceID     contextKey = "trace_id"
	contextKeyPrincipal   contextKey = "principal"
	contextKeyMembership  contextKey = "membership"
	contextKeyRequestInfo contextKey = "request_info"
)

// requestInfo holds mutable observation data for the current request, read by the access log after the handler returns.
// It stores only the credential row ID and kind, never the token plaintext.
type requestInfo struct {
	CredentialID   string
	CredentialKind string
}

// requestInfoFrom returns the current request's observation data, or nil if absent.
func requestInfoFrom(ctx context.Context) *requestInfo {
	value, _ := ctx.Value(contextKeyRequestInfo).(*requestInfo)
	return value
}

func requestID(ctx context.Context) string {
	value, _ := ctx.Value(contextKeyRequestID).(string)
	return value
}

func traceID(ctx context.Context) string {
	value, _ := ctx.Value(contextKeyTraceID).(string)
	return value
}

func principalFrom(ctx context.Context) (auth.Principal, bool) {
	value, ok := ctx.Value(contextKeyPrincipal).(auth.Principal)
	return value, ok
}

// withRequestContext creates the request and trace identifiers. Upstream X-Request-Id/X-Trace-Id values are kept
// for cross-service correlation; oversized values are truncated to avoid log injection.
func (s *Server) withRequestContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestIdentifier := sanitizeID(r.Header.Get("X-Request-Id"))
		if requestIdentifier == "" {
			requestIdentifier = uuid.NewString()
		}
		traceIdentifier := sanitizeID(r.Header.Get("X-Trace-Id"))
		if traceIdentifier == "" {
			traceIdentifier = uuid.NewString()
		}
		ctx := context.WithValue(r.Context(), contextKeyRequestID, requestIdentifier)
		ctx = context.WithValue(ctx, contextKeyTraceID, traceIdentifier)
		ctx = context.WithValue(ctx, contextKeyRequestInfo, &requestInfo{})
		setCorrelationHeaders(w, r.WithContext(ctx))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func sanitizeID(value string) string {
	if len(value) > 128 {
		return value[:128]
	}
	return value
}

// resolveRunToken verifies a run token and builds the Agent principal.
//
// Visibility follows the run initiator (OriginUserID): the Agent cannot see topics or runs the initiator cannot see;
// authorization ignores the initiator's roles and app grants and uses only the Agent's current permission points (AG-04).
func (s *Server) resolveRunToken(token string) (auth.Principal, error) {
	secret := s.runTokenSecret()
	if secret == nil {
		return auth.Principal{}, runtoken.ErrInvalid
	}
	claims, err := runtoken.Verify(secret, token, s.now())
	if err != nil {
		return auth.Principal{}, err
	}
	return auth.Principal{
		UserID:      claims.OriginUserID,
		DisplayName: "agent:" + claims.AgentID,
		Memberships: []auth.Membership{{WorkspaceID: claims.WorkspaceID, Role: v1.RoleMember}},
		Run: &auth.RunActor{
			RunID: claims.RunID, AttemptID: claims.AttemptID, AgentID: claims.AgentID,
			WorkspaceID: claims.WorkspaceID, OriginUserID: claims.OriginUserID,
		},
	}, nil
}

// requireAuth validates the Bearer token; on failure it returns unauthorized without distinguishing
// "token missing" from "token expired".
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := auth.BearerToken(r.Header.Get("Authorization"))
		if !ok {
			s.fail(w, r, codeUnauthorized, nil)
			return
		}
		// Run tokens (Agent) skip session resolution: there is no user identity, only the Agent permission points bound to the run.
		if strings.HasPrefix(token, runtoken.Prefix) {
			principal, err := s.resolveRunToken(token)
			if err != nil {
				s.fail(w, r, codeUnauthorized, nil)
				return
			}
			if info := requestInfoFrom(r.Context()); info != nil {
				info.CredentialKind = "run"
			}
			ctx := context.WithValue(r.Context(), contextKeyPrincipal, principal)
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		principal, err := s.Resolver.Resolve(r.Context(), token)
		if err != nil {
			switch {
			case errors.Is(err, auth.ErrSessionExpired):
				// Delegated credential revocation, expiry, and member removal all map to session_expired, but carry a reason
				// so the CLI can tell "log in again" from "recreate the credential" without revealing whether the token exists.
				var expired auth.ExpiredError
				if errors.As(err, &expired) && expired.Reason != "" {
					s.fail(w, r, codeSessionExpired, map[string]any{
						"credential_kind": "automation", "reason": expired.Reason,
					})
					return
				}
				s.fail(w, r, codeSessionExpired, nil)
			case errors.Is(err, auth.ErrUnauthenticated):
				s.fail(w, r, codeUnauthorized, nil)
			default:
				s.fail(w, r, codeInternal, nil)
			}
			return
		}
		if info := requestInfoFrom(r.Context()); info != nil {
			info.CredentialID = principal.CredentialID()
			if principal.Credential != nil {
				info.CredentialKind = principal.Credential.Kind
			}
		}
		ctx := context.WithValue(r.Context(), contextKeyPrincipal, principal)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// requireWorkspace verifies the principal's membership in the target workspace.
// Non-members get workspace_scope_mismatch without revealing whether the workspace exists (WS-02, SEC-01).
func (s *Server) requireWorkspace(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		workspaceID := chi.URLParam(r, "workspace_id")
		principal, ok := principalFrom(r.Context())
		if !ok {
			s.fail(w, r, codeUnauthorized, nil)
			return
		}
		membership, ok := principal.MembershipIn(workspaceID)
		if !ok {
			s.fail(w, r, codeWorkspaceScope, nil)
			return
		}
		ctx := context.WithValue(r.Context(), contextKeyMembership, membership)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// statusRecorder records the response status code for the access log.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(data []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	written, err := r.ResponseWriter.Write(data)
	r.bytes += written
	return written, err
}

// Unwrap exposes the underlying ResponseWriter to http.ResponseController and streaming capability probes.
// http.Flusher is deliberately not implemented: otherwise the middleware would make non-streaming transports look streamable;
// streaming handlers must check the underlying capability, see supportsStreaming.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Hijack delegates to the wrapped writer so WebSocket upgrades can take over the connection
// through the access-log middleware. A writer without hijacking returns an explicit error.
func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("response writer does not support hijacking")
	}
	connection, buffered, err := hijacker.Hijack()
	if err == nil {
		// A successful hijack is a protocol switch; record it for the access log.
		r.status = http.StatusSwitchingProtocols
	}
	return connection, buffered, err
}

// logRequests emits a structured access log: method, route pattern, status, duration, and trace identifiers.
// Request bodies, tokens, and sensitive query parameters are never logged.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			return
		}
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		// credential_id identifies the credential row only, never plaintext; it is omitted when empty for interactive sessions.
		attributes := []any{
			"method", r.Method,
			"route", chi.RouteContext(r.Context()).RoutePattern(),
			"status", status,
			"bytes", recorder.bytes,
			"duration_ms", time.Since(start).Milliseconds(),
			"request_id", requestID(r.Context()),
			"trace_id", traceID(r.Context()),
		}
		if info := requestInfoFrom(r.Context()); info != nil {
			if info.CredentialID != "" {
				attributes = append(attributes, "credential_id", info.CredentialID, "credential_kind", info.CredentialKind)
			}
		}
		s.Logger.Info("http_request", attributes...)
	})
}

// responseCommitted reports whether headers or body bytes have already been sent to the underlying
// ResponseWriter. Uncommitted gzipWriter buffers are reset so recoverPanic can write a clean 500.
func responseCommitted(w http.ResponseWriter) bool {
	if gw, ok := w.(*gzipWriter); ok {
		if !gw.decided {
			gw.reset()
			return false
		}
		return true
	}
	if sr, ok := w.(*statusRecorder); ok {
		return sr.status != 0
	}
	return false
}

// recoverPanic turns a panic into internal_error so the connection is not dropped abruptly.
func (s *Server) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				if recovered == http.ErrAbortHandler {
					panic(recovered)
				}
				if s.Logger != nil {
					s.Logger.Error("panic",
						"panic", recovered,
						"stack", string(debug.Stack()),
						"method", r.Method,
						"path", r.URL.Path,
						"request_id", requestID(r.Context()),
						"trace_id", traceID(r.Context()),
					)
				}
				if responseCommitted(w) {
					panic(http.ErrAbortHandler)
				}
				s.fail(w, r, codeInternal, nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// securityHeaders attaches baseline HTTP hardening headers on every response.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}
