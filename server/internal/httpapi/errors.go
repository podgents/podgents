package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Contract error code aliases, centralized to avoid string literals in handlers.
const (
	codeUnauthorized    = v1.ErrUnauthorized
	codeWorkspaceScope  = v1.ErrWorkspaceScope
	codeNotFound        = v1.ErrNotFound
	codeInvalidArgument = v1.ErrInvalidArgument
	codeUnsupported     = v1.ErrUnsupported
	codeInternal        = v1.ErrInternal
)

// errorEnvelope is the contract's ErrorResponse: {"error": {...}}.
type errorEnvelope struct {
	Error v1.APIError `json:"error"`
}

// fail writes a unified error response and fills in request_id / trace_id.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, code v1.ErrorCode, details map[string]any) {
	apiErr := v1.NewAPIError(code, details)
	apiErr.RequestID = requestID(r.Context())
	apiErr.TraceID = traceID(r.Context())

	spec, ok := v1.Spec(code)
	if !ok {
		spec, _ = v1.Spec(codeInternal)
	}
	setCorrelationHeaders(w, r)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(spec.HTTPStatus)
	_ = json.NewEncoder(w).Encode(errorEnvelope{Error: apiErr})
}

// writeJSON writes a success response with tracing headers.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func setCorrelationHeaders(w http.ResponseWriter, r *http.Request) {
	if id := requestID(r.Context()); id != "" {
		w.Header().Set("X-Request-Id", id)
	}
	if id := traceID(r.Context()); id != "" {
		w.Header().Set("X-Trace-Id", id)
	}
}

// codeSessionExpired is for revoked or expired sessions, distinct from unauthorized (unknown credentials).
const codeSessionExpired = v1.ErrSessionExpired

const (
	codeInvalidCredentials = v1.ErrInvalidCredentials
	codeInvitationInvalid  = v1.ErrInvitationInvalid
	codeDeleteBlocked      = v1.ErrDeleteBlocked
	codeIdempotencyReuse   = v1.ErrIdempotencyReuse
	codeForbidden          = v1.ErrForbidden
	codeConflict           = v1.ErrConflict
	codePrecondition       = v1.ErrPrecondition
	codeUnavailable        = v1.ErrUnavailable
	codeRoleRequired       = v1.ErrRoleRequired
	codeAppNotAuthorized   = v1.ErrAppNotAuthorized
)

// failAPIError writes a structured business error with its code and details already set.
func (s *Server) failAPIError(w http.ResponseWriter, r *http.Request, apiErr v1.APIError) {
	apiErr.RequestID = requestID(r.Context())
	apiErr.TraceID = traceID(r.Context())
	if apiErr.SchemaVersion == "" {
		apiErr.SchemaVersion = v1.SchemaVersion
	}
	// Fill in contract-required details keys at the exit point so handlers cannot omit them.
	if apiErr.Code == codeUnsupported {
		if apiErr.Details == nil {
			apiErr.Details = map[string]any{}
		}
		if _, ok := apiErr.Details["operation_id"]; !ok {
			apiErr.Details["operation_id"] = operationID(r)
		}
		if reason, _ := apiErr.Details["reason"].(string); reason == v1.DetailsReasonNotImplemented {
			if _, ok := apiErr.Details["phase"]; !ok {
				apiErr.Details["phase"] = "T02"
			}
		}
	}
	spec, ok := v1.Spec(apiErr.Code)
	if !ok {
		spec, _ = v1.Spec(codeInternal)
	}
	setCorrelationHeaders(w, r)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(spec.HTTPStatus)
	_ = json.NewEncoder(w).Encode(errorEnvelope{Error: apiErr})
}

// failErr converts domain service errors into unified responses; unregistered errors fall back to internal_error.
func (s *Server) failErr(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		s.failAPIError(w, r, apiErr)
		return
	}
	s.Logger.Error("unhandled_error", "error", err,
		"request_id", requestID(r.Context()), "trace_id", traceID(r.Context()))
	s.fail(w, r, codeInternal, nil)
}
