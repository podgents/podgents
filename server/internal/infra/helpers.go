package infra

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Failure locates a failed external action with stage, stable error code, and readable message.
type Failure struct {
	Stage    string    `json:"stage,omitempty"`
	Code     string    `json:"code"`
	Message  string    `json:"message,omitempty"`
	Category string    `json:"category,omitempty"`
	At       time.Time `json:"at"`
}

func (s *Service) failure(stage, code, message, category string) *Failure {
	return &Failure{Stage: stage, Code: code, Message: message, Category: category, At: s.now()}
}

func errInvalid(field string, reason string) error {
	details := map[string]any{"field": field}
	if reason != "" {
		details["reason"] = reason
	}
	return v1.NewAPIError(v1.ErrInvalidArgument, details)
}

func errNotFound() error { return v1.NewAPIError(v1.ErrNotFound, nil) }

func errConflict(reason string, extra map[string]any) error {
	details := map[string]any{"reason": reason}
	for key, value := range extra {
		details[key] = value
	}
	return v1.NewAPIError(v1.ErrConflict, details)
}

func errUnavailable(reason string) error {
	details := map[string]any{}
	if reason != "" {
		details["reason"] = reason
	}
	return v1.NewAPIError(v1.ErrUnavailable, details)
}

func errSecretUnavailable() error {
	return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
}

// mapTxError preserves API errors from transaction callbacks and converts raw DB errors to unavailable.
func mapTxError(err error) error {
	if err == nil {
		return nil
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return err
	}
	var apiErrPtr *v1.APIError
	if errors.As(err, &apiErrPtr) {
		return err
	}
	return errUnavailable("")
}

func indexOf(values []string, target string) int {
	for index, value := range values {
		if value == target {
			return index
		}
	}
	return len(values)
}

func itoa(value int) string { return strconv.Itoa(value) }

func connectivityCategory(result probeResult) string {
	if result.Failure != nil {
		return result.Failure.Category
	}
	return result.Connectivity.Category
}

func connectivityPayload(connectivity Connectivity) map[string]any {
	payload := map[string]any{"state": connectivity.State}
	if connectivity.Category != "" {
		payload["category"] = connectivity.Category
	}
	if connectivity.Detail != "" {
		payload["detail"] = connectivity.Detail
	}
	if connectivity.HTTPStatus != 0 {
		payload["http_status"] = connectivity.HTTPStatus
	}
	if connectivity.CheckedAt != nil {
		payload["checked_at"] = connectivity.CheckedAt.Format(time.RFC3339Nano)
	}
	return payload
}

func failurePayloadOf(failure *Failure) []byte {
	if failure == nil {
		return nil
	}
	return marshaled(failure)
}

// isBlockedProbeIP rejects loopback, private, link-local, CGNAT, multicast, and unspecified addresses to prevent SSRF.
func isBlockedProbeIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
		if ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127 {
			return true
		}
	}
	return ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified()
}

// newSafeProbeHTTPClient builds an HTTP client that blocks connections and redirects to private/loopback/link-local IPs.
func newSafeProbeHTTPClient(timeout time.Duration, resolver HostResolver) *http.Client {
	dialer := &net.Dialer{Timeout: timeout}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if ip := net.ParseIP(host); ip != nil {
				if isBlockedProbeIP(ip) {
					return nil, errors.New("probe target address is blocked (private or loopback)")
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
			addrs, err := resolver.LookupHost(ctx, host)
			if err != nil || len(addrs) == 0 {
				if err != nil {
					return nil, err
				}
				return nil, errors.New("probe target host did not resolve")
			}
			var safeIPs []string
			for _, addr := range addrs {
				parsed := net.ParseIP(addr)
				if isBlockedProbeIP(parsed) {
					return nil, errors.New("probe target resolved to blocked private or loopback address")
				}
				safeIPs = append(safeIPs, parsed.String())
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(safeIPs[0], port))
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			host := req.URL.Hostname()
			if ip := net.ParseIP(host); ip != nil && isBlockedProbeIP(ip) {
				return errors.New("redirect to private or loopback address blocked")
			}
			return nil
		},
	}
}

func isUUID(value string) bool { _, err := uuid.Parse(value); return err == nil }

func marshaled(value any) []byte {
	return sqlkit.MarshalJSONOr(value, []byte("{}"))
}

func unmarshalMap(payload []byte) map[string]any {
	out := sqlkit.UnmarshalJSONOr(payload, map[string]any{})
	if out == nil {
		return map[string]any{}
	}
	return out
}

// unmarshalAny decodes a jsonb value from the database; returns nil on empty or corrupt input.
func unmarshalAny(payload []byte) any {
	return sqlkit.UnmarshalJSONOr[any](payload, nil)
}

// setClusterState validates the state-machine transition and writes the cluster state.
func setClusterState(ctx context.Context, db querier, workspaceID, clusterID string, to v1.ClusterState, at time.Time) error {
	current, err := sqlkit.QueryScalar[string](ctx, db, `
		SELECT state FROM clusters WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		workspaceID, clusterID)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return errNotFound()
		}
		return errUnavailable("")
	}
	if !v1.CanTransitionCluster(v1.ClusterState(current), to) {
		return errConflict("invalid_state_transition", map[string]any{"from": current, "to": string(to)})
	}
	if _, err := db.Exec(ctx, `
		UPDATE clusters SET state = $3, updated_at = $4, version = version + 1
		WHERE workspace_id = $1 AND id = $2`, workspaceID, clusterID, string(to), at); err != nil {
		return errUnavailable("")
	}
	return nil
}

// setNodeState validates the state-machine transition and writes the node state.
func setNodeState(ctx context.Context, db querier, workspaceID, nodeID string, to v1.NodeState, at time.Time) error {
	current, err := sqlkit.QueryScalar[string](ctx, db, `
		SELECT state FROM cluster_nodes WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		workspaceID, nodeID)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return errNotFound()
		}
		return errUnavailable("")
	}
	if !v1.CanTransitionNode(v1.NodeState(current), to) {
		return errConflict("invalid_state_transition", map[string]any{"from": current, "to": string(to)})
	}
	if _, err := db.Exec(ctx, `
		UPDATE cluster_nodes SET state = $3, updated_at = $4, version = version + 1
		WHERE workspace_id = $1 AND id = $2`, workspaceID, nodeID, string(to), at); err != nil {
		return errUnavailable("")
	}
	return nil
}

var slugPattern = regexp.MustCompile(`[^a-z0-9-]+`)

// namespaceFor generates a stable, valid namespace from the environment name and ID.
func namespaceFor(environmentID, name string) string {
	slug := slugPattern.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
	slug = strings.Trim(slug, "-")
	if slug == "" {
		slug = "env"
	}
	if len(slug) > 40 {
		slug = strings.Trim(slug[:40], "-")
	}
	suffix := strings.ReplaceAll(environmentID, "-", "")
	if len(suffix) > 8 {
		suffix = suffix[:8]
	}
	return fmt.Sprintf("podgents-%s-%s", slug, suffix)
}

// storeSecretTx encrypts a write-only value into secrets and returns its secret ID.
func (s *Service) storeSecretTx(ctx context.Context, tx pgx.Tx, workspaceID, purpose, hint, value string) (string, error) {
	if s.vault == nil {
		return "", errSecretUnavailable()
	}
	sealed, err := s.vault.Seal([]byte(value))
	if err != nil {
		return "", errUnavailable("secret_encrypt_failed")
	}
	if len(hint) > 120 {
		hint = hint[:120]
	}
	secretID, err := sqlkit.QueryScalar[string](ctx, tx, `
		INSERT INTO secrets (workspace_id, purpose, key_hint, ciphertext, key_version)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		workspaceID, purpose, hint, sealed, s.vault.Version())
	if err != nil {
		return "", errUnavailable("")
	}
	return secretID, nil
}

// openSecret decrypts secret plaintext for internal server use only.
func (s *Service) openSecret(ctx context.Context, workspaceID, secretID string) (string, error) {
	if s.vault == nil {
		return "", errSecretUnavailable()
	}
	if secretID == "" {
		return "", errConflict("secret_not_configured", nil)
	}
	ciphertext, err := sqlkit.QueryScalar[[]byte](ctx, s.pool, `
		SELECT ciphertext FROM secrets
		WHERE workspace_id = $1 AND id = $2 AND cleared_at IS NULL`,
		workspaceID, secretID)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return "", errConflict("secret_unavailable", nil)
		}
		return "", errUnavailable("")
	}
	plaintext, err := s.vault.Open(ciphertext)
	if err != nil {
		return "", errConflict("secret_unreadable", nil)
	}
	return string(plaintext), nil
}
