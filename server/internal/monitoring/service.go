package monitoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/vault"
)

// Settings stores workspace-level retention policy and default collection interval.
type Settings struct {
	RetentionDays          int        `json:"retention_days"`
	DefaultIntervalSeconds int        `json:"default_interval_seconds"`
	UpdatedAt              *time.Time `json:"updated_at,omitempty"`
}

// Config represents a persisted Categraf collection configuration rule.
// Secret fields and credential-bearing TOML lines are masked in API responses.
type Config struct {
	ID              string            `json:"id"`
	WorkspaceID     string            `json:"workspace_id"`
	Name            string            `json:"name"`
	ScopeKind       string            `json:"scope_kind"` // workspace, machine, cluster, app
	ScopeID         string            `json:"scope_id,omitempty"`
	Plugin          string            `json:"plugin"`
	Mode            string            `json:"mode"` // form, raw
	Enabled         bool              `json:"enabled"`
	IntervalSeconds int               `json:"interval_seconds"`
	Labels          map[string]string `json:"labels"`
	FormValues      map[string]any    `json:"form_values"`
	RawTOML         string            `json:"raw_toml"`
	HasSecrets      bool              `json:"has_secrets"`
	Revision        int64             `json:"revision"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

// ConfigInput carries fields for creating or updating a collection configuration.
type ConfigInput struct {
	Name            string            `json:"name"`
	ScopeKind       string            `json:"scope_kind"`
	ScopeID         string            `json:"scope_id,omitempty"`
	Plugin          string            `json:"plugin"`
	Mode            string            `json:"mode"`
	Enabled         *bool             `json:"enabled,omitempty"`
	IntervalSeconds int               `json:"interval_seconds"`
	Labels          map[string]string `json:"labels,omitempty"`
	FormValues      map[string]any    `json:"form_values,omitempty"`
	RawTOML         string            `json:"raw_toml,omitempty"`
}

// RequestMeta carries request correlation identifiers for audit logging.
type RequestMeta struct {
	RequestID string
	TraceID   string
}

type sealedConfigPayload struct {
	FormValues map[string]any `json:"form_values"`
	RawTOML    string         `json:"raw_toml"`
}

// Service manages monitoring settings, collection configs, metrics queries, and daemon dispatch compilation.
type Service struct {
	pool   *pgxpool.Pool
	store  *PGStore
	vault  *vault.Vault
	logger *slog.Logger
	now    func() time.Time
}

// New constructs a monitoring Service. A non-nil vault is required to store configs containing secrets.
func New(pool *pgxpool.Pool, store *PGStore, secretVault *vault.Vault, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	if store == nil && pool != nil {
		store = NewPGStore(pool, logger)
	}
	return &Service{
		pool:   pool,
		store:  store,
		vault:  secretVault,
		logger: logger,
		now:    func() time.Time { return time.Now().UTC() },
	}
}

// Store returns the underlying PostgreSQL time-series store.
func (s *Service) Store() *PGStore {
	return s.store
}

// GetSettings returns workspace monitoring settings, filling built-in defaults when no row exists.
func (s *Service) GetSettings(ctx context.Context, workspaceID string) (Settings, error) {
	out := Settings{
		RetentionDays:          DefaultRetentionDays,
		DefaultIntervalSeconds: 15,
	}
	var updated time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT retention_days, default_interval_seconds, updated_at
		FROM monitoring_settings
		WHERE workspace_id = $1`, workspaceID).Scan(
		&out.RetentionDays, &out.DefaultIntervalSeconds, &updated)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	utc := updated.UTC()
	out.UpdatedAt = &utc
	return out, nil
}

// UpdateSettings saves workspace retention and default interval settings.
func (s *Service) UpdateSettings(ctx context.Context, workspaceID, actorKind, actorID string, in Settings, meta RequestMeta) (Settings, error) {
	if in.RetentionDays < MinRetentionDays || in.RetentionDays > MaxRetentionDays {
		return Settings{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "retention_days"})
	}
	if in.DefaultIntervalSeconds < 5 || in.DefaultIntervalSeconds > 3600 {
		return Settings{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "default_interval_seconds"})
	}
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Settings{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `
		INSERT INTO monitoring_settings (workspace_id, retention_days, default_interval_seconds, updated_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (workspace_id) DO UPDATE SET
			retention_days = EXCLUDED.retention_days,
			default_interval_seconds = EXCLUDED.default_interval_seconds,
			updated_at = EXCLUDED.updated_at`,
		workspaceID, in.RetentionDays, in.DefaultIntervalSeconds, now)
	if err != nil {
		return Settings{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "monitoring.settings.update", TargetKind: "workspace", TargetID: workspaceID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	}); err != nil {
		return Settings{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Settings{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	in.UpdatedAt = &now
	return in, nil
}

// ListConfigs returns monitoring collection configs with secret values masked.
func (s *Service) ListConfigs(ctx context.Context, workspaceID, scopeKind, scopeID, plugin string) ([]Config, error) {
	args := []any{workspaceID}
	conds := []string{"workspace_id = $1"}
	if scopeKind = strings.TrimSpace(scopeKind); scopeKind != "" {
		args = append(args, scopeKind)
		conds = append(conds, fmt.Sprintf("scope_kind = $%d", len(args)))
	}
	if scopeID = strings.TrimSpace(scopeID); scopeID != "" {
		if _, err := uuid.Parse(scopeID); err != nil {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
		}
		args = append(args, scopeID)
		conds = append(conds, fmt.Sprintf("scope_id = $%d", len(args)))
	}
	if plugin = strings.TrimSpace(plugin); plugin != "" {
		args = append(args, plugin)
		conds = append(conds, fmt.Sprintf("plugin = $%d", len(args)))
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id::text, workspace_id::text, name, scope_kind, coalesce(scope_id::text, ''),
		       plugin, mode, enabled, interval_seconds, labels, form_values, raw_toml, has_secrets, revision,
		       created_at, updated_at
		FROM monitoring_configs
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY updated_at DESC, created_at DESC`, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	out := make([]Config, 0)
	for rows.Next() {
		item, err := scanConfig(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// GetConfig returns a single monitoring config with secret values masked.
func (s *Service) GetConfig(ctx context.Context, workspaceID, configID string) (Config, error) {
	if _, err := uuid.Parse(configID); err != nil {
		return Config{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config_id"})
	}
	row := s.pool.QueryRow(ctx, `
		SELECT id::text, workspace_id::text, name, scope_kind, coalesce(scope_id::text, ''),
		       plugin, mode, enabled, interval_seconds, labels, form_values, raw_toml, has_secrets, revision,
		       created_at, updated_at
		FROM monitoring_configs
		WHERE workspace_id = $1 AND id = $2`, workspaceID, configID)
	item, err := scanConfig(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Config{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Config{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return item, nil
}

// CreateConfig validates, encrypts sensitive credentials at rest, and persists a new collection config.
func (s *Service) CreateConfig(ctx context.Context, workspaceID, actorKind, actorID string, in ConfigInput, meta RequestMeta) (Config, error) {
	name, scopeKind, scopeIDPtr, mode, enabled, interval, labels, formValues, effectiveTOML, err := s.normalizeConfigInput(in)
	if err != nil {
		return Config{}, err
	}
	hasSecrets := configHasSecrets(in.Plugin, mode, formValues, effectiveTOML)
	ciphertext, maskedForm, redactedTOML, err := s.sealForStorage(in.Plugin, formValues, effectiveTOML, hasSecrets)
	if err != nil {
		return Config{}, err
	}
	labelsJSON, _ := json.Marshal(labels)
	formJSON, _ := json.Marshal(maskedForm)
	var actorUUID any
	if _, parseErr := uuid.Parse(actorID); parseErr == nil {
		actorUUID = actorID
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Config{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	row := tx.QueryRow(ctx, `
		INSERT INTO monitoring_configs
			(workspace_id, name, scope_kind, scope_id, plugin, mode, enabled, interval_seconds,
			 labels, form_values, raw_toml, secret_ciphertext, has_secrets, revision, created_by, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, 1, $14, $14)
		RETURNING id::text, workspace_id::text, name, scope_kind, coalesce(scope_id::text, ''),
		          plugin, mode, enabled, interval_seconds, labels, form_values, raw_toml, has_secrets, revision,
		          created_at, updated_at`,
		workspaceID, name, scopeKind, scopeIDPtr, in.Plugin, mode, enabled, interval,
		labelsJSON, formJSON, redactedTOML, ciphertext, hasSecrets, actorUUID)
	created, err := scanConfig(row)
	if err != nil {
		return Config{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "monitoring.config.create", TargetKind: "monitoring_config", TargetID: created.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"name": created.Name, "plugin": created.Plugin, "scope_kind": created.ScopeKind, "mode": created.Mode, "has_secrets": hasSecrets},
	}); err != nil {
		return Config{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Config{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return created, nil
}

// UpdateConfig validates and updates an existing collection config, preserving encrypted secrets when masked placeholders are submitted.
func (s *Service) UpdateConfig(ctx context.Context, workspaceID, configID, actorKind, actorID string, in ConfigInput, meta RequestMeta) (Config, error) {
	if _, err := uuid.Parse(configID); err != nil {
		return Config{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config_id"})
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Config{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var existingCiphertext []byte
	var existingPlugin string
	var existingHasSecrets bool
	err = tx.QueryRow(ctx, `
		SELECT plugin, secret_ciphertext, has_secrets
		FROM monitoring_configs
		WHERE workspace_id = $1 AND id = $2
		FOR UPDATE`, workspaceID, configID).Scan(&existingPlugin, &existingCiphertext, &existingHasSecrets)
	if errors.Is(err, pgx.ErrNoRows) {
		return Config{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Config{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	// Restore preserved secrets when editing metadata or non-secret lines without re-entering credentials.
	if existingHasSecrets && len(existingCiphertext) > 0 && s.vault != nil && existingPlugin == in.Plugin {
		if existing, openErr := s.openSealedPayload(existingCiphertext); openErr == nil {
			var mergeErr error
			in, mergeErr = mergePreservedSecrets(in, existing)
			if mergeErr != nil {
				return Config{}, mergeErr
			}
		}
	}

	name, scopeKind, scopeIDPtr, mode, enabled, interval, labels, formValues, effectiveTOML, err := s.normalizeConfigInput(in)
	if err != nil {
		return Config{}, err
	}
	hasSecrets := configHasSecrets(in.Plugin, mode, formValues, effectiveTOML)
	ciphertext, maskedForm, redactedTOML, err := s.sealForStorage(in.Plugin, formValues, effectiveTOML, hasSecrets)
	if err != nil {
		return Config{}, err
	}
	labelsJSON, _ := json.Marshal(labels)
	formJSON, _ := json.Marshal(maskedForm)
	var actorUUID any
	if _, parseErr := uuid.Parse(actorID); parseErr == nil {
		actorUUID = actorID
	}

	row := tx.QueryRow(ctx, `
		UPDATE monitoring_configs
		SET name = $3, scope_kind = $4, scope_id = $5, plugin = $6, mode = $7,
		    enabled = $8, interval_seconds = $9, labels = $10, form_values = $11,
		    raw_toml = $12, secret_ciphertext = $13, has_secrets = $14,
		    revision = revision + 1, updated_by = $15, updated_at = now()
		WHERE workspace_id = $1 AND id = $2
		RETURNING id::text, workspace_id::text, name, scope_kind, coalesce(scope_id::text, ''),
		          plugin, mode, enabled, interval_seconds, labels, form_values, raw_toml, has_secrets, revision,
		          created_at, updated_at`,
		workspaceID, configID, name, scopeKind, scopeIDPtr, in.Plugin, mode,
		enabled, interval, labelsJSON, formJSON, redactedTOML, ciphertext, hasSecrets, actorUUID)
	updated, err := scanConfig(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Config{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Config{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "monitoring.config.update", TargetKind: "monitoring_config", TargetID: updated.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"name": updated.Name, "plugin": updated.Plugin, "enabled": updated.Enabled, "revision": updated.Revision, "has_secrets": hasSecrets},
	}); err != nil {
		return Config{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Config{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return updated, nil
}

// DeleteConfig removes a monitoring collection config.
func (s *Service) DeleteConfig(ctx context.Context, workspaceID, configID, actorKind, actorID string, meta RequestMeta) error {
	if _, err := uuid.Parse(configID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config_id"})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `DELETE FROM monitoring_configs WHERE workspace_id = $1 AND id = $2`, workspaceID, configID)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "monitoring.config.delete", TargetKind: "monitoring_config", TargetID: configID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	}); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// EffectiveMachineCollector compiles the active Categraf configuration for a machine heartbeat.
// Host plugins run on all targeted machines; remote probe/scrape plugins for workspace, app, or
// cluster scopes are deterministically assigned to a single online executor to prevent duplicate sampling.
func (s *Service) EffectiveMachineCollector(ctx context.Context, workspaceID, machineID string, base *v1.CollectorConfig) (*v1.CollectorConfig, error) {
	settings, err := s.GetSettings(ctx, workspaceID)
	if err != nil {
		return base, nil
	}

	eff := v1.CollectorConfig{
		CollectorSettings: v1.CollectorSettings{
			Enabled:         true,
			Engine:          "categraf",
			IntervalSeconds: settings.DefaultIntervalSeconds,
		},
		Revision: 1,
	}
	defaultMetrics := true
	eff.DefaultMetrics = &defaultMetrics

	if base != nil {
		eff.Enabled = base.Enabled
		eff.Engine = "categraf"
		if base.IntervalSeconds >= 5 && base.IntervalSeconds <= 3600 {
			eff.IntervalSeconds = base.IntervalSeconds
		}
		if base.DefaultMetrics != nil {
			v := *base.DefaultMetrics
			eff.DefaultMetrics = &v
		}
		if base.Revision > 0 {
			eff.Revision = base.Revision
		}
	}

	onlineMachines, machineClusters, clusterHasRegisteredNodes, clusterOnlineMachines := s.loadDispatchTopology(ctx, workspaceID, machineID)

	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, scope_kind, coalesce(scope_id::text, ''), plugin, interval_seconds,
		       labels, raw_toml, secret_ciphertext, has_secrets, revision
		FROM monitoring_configs
		WHERE workspace_id = $1 AND enabled = true
		ORDER BY id ASC`, workspaceID)
	if err != nil {
		return &eff, nil
	}
	defer rows.Close()

	plugins := make([]v1.CollectorPluginConfig, 0)
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "base:%t:%d:%t:%d", eff.Enabled, eff.IntervalSeconds, eff.DefaultsEnabled(), eff.Revision)

	for rows.Next() {
		var item v1.CollectorPluginConfig
		var rawLabels, ciphertext []byte
		var hasSecrets bool
		var rev int64
		if err := rows.Scan(&item.ID, &item.Name, &item.ScopeKind, &item.ScopeID, &item.Plugin,
			&item.IntervalSeconds, &rawLabels, &item.TOML, &ciphertext, &hasSecrets, &rev); err != nil {
			continue
		}
		if !shouldDispatchToMachine(item, machineID, onlineMachines, machineClusters, clusterHasRegisteredNodes, clusterOnlineMachines) {
			continue
		}
		if hasSecrets || len(ciphertext) > 0 {
			if s.vault == nil || len(ciphertext) == 0 {
				s.logger.Warn("monitoring_secret_unavailable_skip", "config_id", item.ID)
				continue
			}
			decrypted, openErr := s.openSealedPayload(ciphertext)
			if openErr != nil || decrypted.RawTOML == "" {
				s.logger.Warn("monitoring_decrypt_config_failed", "config_id", item.ID, "error", openErr)
				continue
			}
			item.TOML = decrypted.RawTOML
		}
		item.Labels = map[string]string{}
		_ = json.Unmarshal(rawLabels, &item.Labels)
		plugins = append(plugins, item)
		_, _ = fmt.Fprintf(h, "|%s:%d:%s", item.ID, rev, item.TOML)
	}
	eff.Plugins = plugins
	if len(plugins) > 0 {
		eff.Revision = int64(h.Sum64() & 0x7fffffffffffffff)
		if eff.Revision == 0 {
			eff.Revision = 1
		}
		if !eff.Enabled && base == nil {
			eff.Enabled = true
		}
	}
	return &eff, nil
}

func shouldDispatchToMachine(
	item v1.CollectorPluginConfig,
	machineID string,
	onlineMachines []string,
	machineClusters map[string]bool,
	clusterHasRegisteredNodes map[string]bool,
	clusterOnlineMachines map[string]map[string]bool,
) bool {
	hostPlugin := IsHostPlugin(item.Plugin)
	switch item.ScopeKind {
	case "machine":
		return item.ScopeID == machineID
	case "cluster":
		if hostPlugin {
			return machineClusters[item.ScopeID]
		}
		if clusterHasRegisteredNodes[item.ScopeID] {
			candidates := sortedKeys(clusterOnlineMachines[item.ScopeID])
			return pickExecutor(item.ID, candidates) == machineID
		}
		// Adopted clusters with no registered daemon nodes run remote probes on one workspace daemon.
		return pickExecutor(item.ID, onlineMachines) == machineID
	case "workspace":
		if hostPlugin {
			return true
		}
		return pickExecutor(item.ID, onlineMachines) == machineID
	case "app":
		return pickExecutor(item.ID, onlineMachines) == machineID
	default:
		return false
	}
}

// loadDispatchTopology loads online machines and active cluster node memberships for executor assignment.
func (s *Service) loadDispatchTopology(ctx context.Context, workspaceID, machineID string) (
	onlineMachines []string,
	machineClusters map[string]bool,
	clusterHasRegisteredNodes map[string]bool,
	clusterOnlineMachines map[string]map[string]bool,
) {
	onlineSet := map[string]bool{machineID: true}
	if mRows, mErr := s.pool.Query(ctx, `
		SELECT id::text
		FROM machines
		WHERE workspace_id = $1 AND kind IN ('user', 'desktop') AND daemon_state = 'online' AND revoked_at IS NULL`, workspaceID); mErr == nil {
		defer mRows.Close()
		for mRows.Next() {
			var mid string
			if mRows.Scan(&mid) == nil && mid != "" {
				onlineSet[mid] = true
			}
		}
	}
	onlineMachines = sortedKeys(onlineSet)

	machineClusters = map[string]bool{}
	clusterHasRegisteredNodes = map[string]bool{}
	clusterOnlineMachines = map[string]map[string]bool{}
	if cRows, cErr := s.pool.Query(ctx, `
		SELECT cluster_id::text, machine_id::text
		FROM cluster_nodes
		WHERE workspace_id = $1 AND machine_id IS NOT NULL AND state <> 'removed'`, workspaceID); cErr == nil {
		defer cRows.Close()
		for cRows.Next() {
			var cid, mid string
			if cRows.Scan(&cid, &mid) != nil || cid == "" || mid == "" {
				continue
			}
			clusterHasRegisteredNodes[cid] = true
			if mid == machineID {
				machineClusters[cid] = true
			}
			if onlineSet[mid] {
				if clusterOnlineMachines[cid] == nil {
					clusterOnlineMachines[cid] = map[string]bool{}
				}
				clusterOnlineMachines[cid][mid] = true
			}
		}
	}
	return onlineMachines, machineClusters, clusterHasRegisteredNodes, clusterOnlineMachines
}

// AuthorizeMachineSamples verifies every pushed metric sample belongs to the authenticated machine
// or an enabled monitoring config dispatched to it, and rewrites target/executor labels authoritatively.
func (s *Service) AuthorizeMachineSamples(ctx context.Context, workspaceID, machineID string, samples []IngestSample) ([]IngestSample, error) {
	if len(samples) == 0 {
		return nil, nil
	}
	var machineHostID string
	_ = s.pool.QueryRow(ctx, `SELECT coalesce(host_id, '') FROM machines WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID).Scan(&machineHostID)

	var (
		configsLoaded             bool
		configsByID               map[string]v1.CollectorPluginConfig
		onlineMachines            []string
		machineClusters           map[string]bool
		clusterHasRegisteredNodes map[string]bool
		clusterOnlineMachines     map[string]map[string]bool
	)
	loadConfigs := func() error {
		if configsLoaded {
			return nil
		}
		onlineMachines, machineClusters, clusterHasRegisteredNodes, clusterOnlineMachines = s.loadDispatchTopology(ctx, workspaceID, machineID)
		configsByID = make(map[string]v1.CollectorPluginConfig)
		rows, err := s.pool.Query(ctx, `
			SELECT id::text, scope_kind, coalesce(scope_id::text, ''), plugin
			FROM monitoring_configs
			WHERE workspace_id = $1 AND enabled = true`, workspaceID)
		if err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		defer rows.Close()
		for rows.Next() {
			var cfg v1.CollectorPluginConfig
			if err := rows.Scan(&cfg.ID, &cfg.ScopeKind, &cfg.ScopeID, &cfg.Plugin); err != nil {
				return v1.NewAPIError(v1.ErrInternal, nil)
			}
			configsByID[cfg.ID] = cfg
		}
		if err := rows.Err(); err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		configsLoaded = true
		return nil
	}

	isOwnMachineID := func(id string) bool {
		if id == "" || id == machineID {
			return true
		}
		return machineHostID != "" && id == machineHostID
	}

	out := make([]IngestSample, len(samples))
	for i, sample := range samples {
		labels := make(map[string]string, len(sample.Labels)+1)
		for k, v := range sample.Labels {
			labels[k] = v
		}
		sample.Labels = labels

		configID := strings.TrimSpace(labels["podgents_config_id"])
		claimedKind := strings.ToLower(strings.TrimSpace(sample.TargetKind))
		labelTargetKind := strings.ToLower(strings.TrimSpace(labels["podgents_target_kind"]))
		labelScopeKind := strings.ToLower(strings.TrimSpace(labels["podgents_scope_kind"]))
		claimedID := strings.TrimSpace(sample.TargetID)
		labelTargetID := strings.TrimSpace(labels["podgents_target_id"])
		labelScopeID := strings.TrimSpace(labels["podgents_scope_id"])

		// Control-plane-only target kinds can never be pushed by machine daemons.
		for _, k := range []string{claimedKind, labelTargetKind, labelScopeKind} {
			if k == "environment" || k == "system" {
				return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
			}
		}

		if configID == "" {
			for _, k := range []string{claimedKind, labelTargetKind, labelScopeKind} {
				if k != "" && k != "machine" {
					return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
				}
			}
			for _, id := range []string{claimedID, labelTargetID, labelScopeID} {
				if !isOwnMachineID(id) {
					return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
				}
			}
			if mid := strings.TrimSpace(labels["machine_id"]); mid != "" && mid != machineID {
				return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
			}
			sample.TargetKind = "machine"
			sample.TargetID = machineID
			labels["machine_id"] = machineID
			delete(labels, "podgents_target_kind")
			delete(labels, "podgents_target_id")
			delete(labels, "podgents_scope_kind")
			delete(labels, "podgents_scope_id")
			out[i] = sample
			continue
		}

		if err := loadConfigs(); err != nil {
			return nil, err
		}
		cfg, exists := configsByID[configID]
		if !exists || !shouldDispatchToMachine(cfg, machineID, onlineMachines, machineClusters, clusterHasRegisteredNodes, clusterOnlineMachines) {
			return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "monitoring_config_not_assigned"})
		}

		sample.Plugin = cfg.Plugin
		delete(labels, "podgents_target_kind")
		delete(labels, "podgents_target_id")
		delete(labels, "podgents_scope_kind")
		delete(labels, "podgents_scope_id")
		labels["podgents_config_id"] = cfg.ID

		if IsHostPlugin(cfg.Plugin) {
			switch cfg.ScopeKind {
			case "machine", "workspace":
				if claimedKind != "" && claimedKind != "machine" {
					return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
				}
				if !isOwnMachineID(claimedID) {
					return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
				}
				sample.TargetKind = "machine"
				sample.TargetID = machineID
				labels["machine_id"] = machineID
			case "cluster":
				if claimedKind != "" && claimedKind != "cluster" && claimedKind != "machine" {
					return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
				}
				if claimedID != "" && claimedID != cfg.ScopeID && !isOwnMachineID(claimedID) {
					return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
				}
				sample.TargetKind = "machine"
				sample.TargetID = machineID
				labels["machine_id"] = machineID
				labels["cluster_id"] = cfg.ScopeID
			default:
				return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
			}
		} else {
			// Strip executor-specific labels on remote probes so executor failovers keep series continuous.
			delete(labels, "machine_id")
			delete(labels, "podgents_host_id")
			delete(labels, "agent_hostname")
			switch cfg.ScopeKind {
			case "workspace":
				if claimedKind != "" && claimedKind != "custom" && claimedKind != "machine" {
					return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
				}
				if claimedID != "" && claimedID != cfg.ID && claimedID != workspaceID && !isOwnMachineID(claimedID) {
					return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
				}
				sample.TargetKind = "custom"
				sample.TargetID = cfg.ID
			case "machine":
				if claimedKind != "" && claimedKind != "machine" {
					return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
				}
				if !isOwnMachineID(claimedID) {
					return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
				}
				sample.TargetKind = "machine"
				sample.TargetID = machineID
				labels["machine_id"] = machineID
			case "cluster", "app":
				if claimedKind != "" && claimedKind != cfg.ScopeKind {
					return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
				}
				if claimedID != "" && claimedID != cfg.ScopeID {
					return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
				}
				sample.TargetKind = cfg.ScopeKind
				sample.TargetID = cfg.ScopeID
			default:
				return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "metrics_target_spoofing"})
			}
		}
		out[i] = sample
	}
	return out, nil
}

// pickExecutor uses highest random weight (rendezvous) hashing so adding or removing
// unrelated online machines minimizes executor churn across remote probe configs.
func pickExecutor(configID string, sortedCandidates []string) string {
	if len(sortedCandidates) == 0 {
		return ""
	}
	best := sortedCandidates[0]
	var bestScore uint64
	for i, candidate := range sortedCandidates {
		h := fnv.New64a()
		_, _ = h.Write([]byte(configID))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(candidate))
		score := h.Sum64()
		if i == 0 || score > bestScore {
			bestScore = score
			best = candidate
		}
	}
	return best
}

func sortedKeys(set map[string]bool) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Overview computes the workspace monitoring overview including default coverage and live target snapshots.
func (s *Service) Overview(ctx context.Context, workspaceID string) (OverviewResult, error) {
	settings, err := s.GetSettings(ctx, workspaceID)
	if err != nil {
		return OverviewResult{}, err
	}
	out := OverviewResult{
		Defaults: settings,
		Targets:  make([]TargetSnapshot, 0),
	}

	_ = s.pool.QueryRow(ctx, `
		SELECT count(*)::int, count(*) FILTER (WHERE enabled)::int
		FROM monitoring_configs WHERE workspace_id = $1`, workspaceID).Scan(&out.TotalConfigs, &out.EnabledConfigs)

	retentionCutoff := s.now().Add(-time.Duration(settings.RetentionDays) * 24 * time.Hour)
	activeCutoff := s.now().Add(-10 * time.Minute)
	_ = s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE last_seen_at >= $2)::int, count(*) FILTER (WHERE last_seen_at >= $3)::int
		FROM metric_series WHERE workspace_id = $1`, workspaceID, retentionCutoff, activeCutoff).Scan(&out.TotalSeries, &out.ActiveSeries)

	cfgCounts := map[string]int{}
	if rows, err := s.pool.Query(ctx, `
		SELECT scope_kind, coalesce(scope_id::text, ''), count(*)::int
		FROM monitoring_configs
		WHERE workspace_id = $1 AND enabled = true AND scope_id IS NOT NULL
		GROUP BY scope_kind, scope_id`, workspaceID); err == nil {
		defer rows.Close()
		for rows.Next() {
			var kind, id string
			var cnt int
			if rows.Scan(&kind, &id, &cnt) == nil {
				cfgCounts[kind+":"+id] = cnt
			}
		}
	}

	type aggStats struct {
		seriesCount   int
		lastSeen      *time.Time
		cpuPct        *float64
		memPct        *float64
		cpuMillicores *float64
		memBytes      *float64
	}
	statsByTarget := map[string]*aggStats{}
	ensureStats := func(key string) *aggStats {
		st := statsByTarget[key]
		if st == nil {
			st = &aggStats{}
			statsByTarget[key] = st
		}
		return st
	}
	// Coverage count and last seen timestamp span the workspace retention window.
	if rows, err := s.pool.Query(ctx, `
		SELECT target_kind, target_id, count(*)::int, max(last_seen_at)
		FROM metric_series
		WHERE workspace_id = $1 AND target_id <> '' AND last_seen_at >= $2
		GROUP BY target_kind, target_id`, workspaceID, retentionCutoff); err == nil {
		defer rows.Close()
		for rows.Next() {
			var kind, id string
			var cnt int
			var seen time.Time
			if rows.Scan(&kind, &id, &cnt, &seen) != nil {
				continue
			}
			st := ensureStats(kind + ":" + id)
			st.seriesCount = cnt
			utc := seen.UTC()
			st.lastSeen = &utc
		}
	}

	// Live machine CPU/memory snapshots only use active series within activeCutoff.
	if rows, err := s.pool.Query(ctx, `
		SELECT target_id,
		       coalesce(
		           avg(last_value) FILTER (WHERE metric_name = 'cpu_usage_active' AND labels->>'cpu' = 'cpu-total'),
		           avg(last_value) FILTER (WHERE metric_name = 'cpu_usage_active')
		       ),
		       avg(last_value) FILTER (WHERE metric_name = 'mem_used_percent')
		FROM metric_series
		WHERE workspace_id = $1
		  AND target_kind = 'machine'
		  AND target_id <> ''
		  AND last_seen_at >= $2
		  AND metric_name IN ('cpu_usage_active', 'mem_used_percent')
		GROUP BY target_id`, workspaceID, activeCutoff); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id string
			var cpuPct, memPct *float64
			if rows.Scan(&id, &cpuPct, &memPct) != nil {
				continue
			}
			st := ensureStats("machine:" + id)
			st.cpuPct = cpuPct
			st.memPct = memPct
		}
	}

	// Live cluster CPU/memory snapshots use only the latest active cluster totals.
	if rows, err := s.pool.Query(ctx, `
		SELECT target_id, metric_name, last_value
		FROM (
			SELECT DISTINCT ON (target_id, metric_name) target_id, metric_name, last_value
			FROM metric_series
			WHERE workspace_id = $1
			  AND target_kind = 'cluster'
			  AND target_id <> ''
			  AND last_seen_at >= $2
			  AND metric_name IN ('cluster_cpu_millicores', 'cluster_memory_bytes')
			ORDER BY target_id, metric_name, last_seen_at DESC
		) latest`, workspaceID, activeCutoff); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, mname string
			var val float64
			if rows.Scan(&id, &mname, &val) != nil {
				continue
			}
			st := ensureStats("cluster:" + id)
			v := val
			switch mname {
			case "cluster_cpu_millicores":
				st.cpuMillicores = &v
			case "cluster_memory_bytes":
				st.memBytes = &v
			}
		}
	}

	// Live app CPU/memory snapshots sum active app-level totals across deployment targets,
	// excluding per-container series and stale pods outside activeCutoff.
	if rows, err := s.pool.Query(ctx, `
		SELECT target_id, metric_name, sum(last_value)
		FROM (
			SELECT DISTINCT ON (
				target_id,
				metric_name,
				coalesce(labels->>'environment_id', ''),
				coalesce(labels->>'cluster_id', ''),
				coalesce(labels->>'namespace', '')
			) target_id, metric_name, last_value
			FROM metric_series
			WHERE workspace_id = $1
			  AND target_kind = 'app'
			  AND target_id <> ''
			  AND last_seen_at >= $2
			  AND metric_name IN ('app_cpu_millicores', 'app_memory_bytes')
			ORDER BY
				target_id,
				metric_name,
				coalesce(labels->>'environment_id', ''),
				coalesce(labels->>'cluster_id', ''),
				coalesce(labels->>'namespace', ''),
				last_seen_at DESC
		) latest
		GROUP BY target_id, metric_name`, workspaceID, activeCutoff); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, mname string
			var val float64
			if rows.Scan(&id, &mname, &val) != nil {
				continue
			}
			st := ensureStats("app:" + id)
			v := val
			switch mname {
			case "app_cpu_millicores":
				st.cpuMillicores = &v
			case "app_memory_bytes":
				st.memBytes = &v
			}
		}
	}

	if rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, daemon_state, coalesce(host_id, '')
		FROM machines
		WHERE workspace_id = $1 AND revoked_at IS NULL
		ORDER BY name ASC`, workspaceID); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, name, state, hostID string
			if rows.Scan(&id, &name, &state, &hostID) != nil {
				continue
			}
			if state == "online" {
				out.ActiveMachines++
			}
			st := statsByTarget["machine:"+id]
			if st == nil && hostID != "" {
				st = statsByTarget["machine:"+hostID]
			}
			snap := TargetSnapshot{
				TargetKind:  "machine",
				TargetID:    id,
				Name:        name,
				Status:      state,
				ConfigCount: cfgCounts["machine:"+id],
			}
			if st != nil {
				snap.SeriesCount = st.seriesCount
				snap.LastSeenAt = st.lastSeen
				snap.CPUPercent = st.cpuPct
				snap.MemPercent = st.memPct
			}
			out.Targets = append(out.Targets, snap)
		}
	}

	if rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, state
		FROM clusters
		WHERE workspace_id = $1 AND detached_at IS NULL AND destroyed_at IS NULL
		ORDER BY name ASC`, workspaceID); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, name, state string
			if rows.Scan(&id, &name, &state) != nil {
				continue
			}
			if state == "ready" {
				out.ActiveClusters++
			}
			st := statsByTarget["cluster:"+id]
			snap := TargetSnapshot{
				TargetKind:  "cluster",
				TargetID:    id,
				Name:        name,
				Status:      state,
				ConfigCount: cfgCounts["cluster:"+id],
			}
			if st != nil {
				snap.SeriesCount = st.seriesCount
				snap.LastSeenAt = st.lastSeen
				snap.CPUMillicores = st.cpuMillicores
				snap.MemoryBytes = st.memBytes
			}
			out.Targets = append(out.Targets, snap)
		}
	}

	if rows, err := s.pool.Query(ctx, `
		SELECT id::text, name
		FROM apps
		WHERE workspace_id = $1 AND deleted_at IS NULL
		ORDER BY name ASC`, workspaceID); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, name string
			if rows.Scan(&id, &name) != nil {
				continue
			}
			out.ActiveApps++
			st := statsByTarget["app:"+id]
			snap := TargetSnapshot{
				TargetKind:  "app",
				TargetID:    id,
				Name:        name,
				Status:      "active",
				ConfigCount: cfgCounts["app:"+id],
			}
			if st != nil {
				snap.SeriesCount = st.seriesCount
				snap.LastSeenAt = st.lastSeen
				snap.CPUMillicores = st.cpuMillicores
				snap.MemoryBytes = st.memBytes
			}
			out.Targets = append(out.Targets, snap)
		}
	}

	return out, nil
}

func configHasSecrets(plugin, mode string, formValues map[string]any, effectiveTOML string) bool {
	if mode == "form" && FormContainsSecrets(plugin, formValues) {
		return true
	}
	return TOMLContainsSecrets(plugin, effectiveTOML)
}

func (s *Service) sealForStorage(plugin string, formValues map[string]any, effectiveTOML string, hasSecrets bool) ([]byte, map[string]any, string, error) {
	if !hasSecrets {
		return nil, formValues, effectiveTOML, nil
	}
	if s.vault == nil {
		return nil, nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}
	raw, err := json.Marshal(sealedConfigPayload{FormValues: formValues, RawTOML: effectiveTOML})
	if err != nil {
		return nil, nil, "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	sealed, err := s.vault.Seal(raw)
	if err != nil {
		return nil, nil, "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	return sealed, MaskFormValues(plugin, formValues), RedactTOML(plugin, effectiveTOML), nil
}

func (s *Service) openSealedPayload(ciphertext []byte) (sealedConfigPayload, error) {
	plain, err := s.vault.Open(ciphertext)
	if err != nil {
		return sealedConfigPayload{}, err
	}
	var payload sealedConfigPayload
	if err := json.Unmarshal(plain, &payload); err != nil {
		return sealedConfigPayload{}, err
	}
	return payload, nil
}

func mergePreservedSecrets(in ConfigInput, existing sealedConfigPayload) (ConfigInput, error) {
	mode := strings.TrimSpace(in.Mode)
	if mode == "" {
		mode = "form"
	}
	if mode == "form" && existing.FormValues != nil {
		if in.FormValues == nil {
			in.FormValues = map[string]any{}
		}
		secretKeys := SecretFieldKeys(in.Plugin)
		for k := range secretKeys {
			cur, present := in.FormValues[k]
			curStr := strings.TrimSpace(fmt.Sprint(cur))
			if !present || cur == nil || curStr == "" || curStr == SecretMask {
				if prev, ok := existing.FormValues[k]; ok {
					in.FormValues[k] = prev
				}
			}
		}
	}
	if mode == "raw" {
		restored, err := RestoreMaskedTOMLSecrets(in.Plugin, in.RawTOML, existing.RawTOML)
		if err != nil {
			return in, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "raw_toml", "reason": "masked_secret_placeholder"})
		}
		in.RawTOML = restored
	}
	return in, nil
}

func (s *Service) normalizeConfigInput(in ConfigInput) (
	name, scopeKind string, scopeIDPtr *string, mode string, enabled bool,
	interval int, labels map[string]string, formValues map[string]any, effectiveTOML string, err error,
) {
	name = strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		err = v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
		return
	}
	scopeKind = strings.TrimSpace(in.ScopeKind)
	if scopeKind == "" {
		scopeKind = "workspace"
	}
	switch scopeKind {
	case "workspace":
		scopeIDPtr = nil
	case "machine", "cluster", "app":
		sid := strings.TrimSpace(in.ScopeID)
		if _, parseErr := uuid.Parse(sid); parseErr != nil {
			err = v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
			return
		}
		scopeIDPtr = &sid
	default:
		err = v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_kind"})
		return
	}

	mode = strings.TrimSpace(in.Mode)
	if mode == "" {
		mode = "form"
	}
	enabled = true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	interval = in.IntervalSeconds
	if interval == 0 {
		interval = 15
	}
	labels = sanitizeLabels(in.Labels)
	formValues = in.FormValues
	if formValues == nil {
		formValues = map[string]any{}
	}
	effectiveTOML, valErr := ValidateConfig(in.Plugin, mode, interval, labels, formValues, in.RawTOML)
	if valErr != nil {
		err = v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config", "reason": valErr.Error()})
		return
	}
	if ContainsUnresolvedSecretMask(in.Plugin, mode, formValues, effectiveTOML) {
		err = v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config", "reason": "masked_secret_placeholder"})
		return
	}
	return
}

type configScanner interface {
	Scan(dest ...any) error
}

func scanConfig(row configScanner) (Config, error) {
	var item Config
	var rawLabels, rawForm []byte
	if err := row.Scan(
		&item.ID, &item.WorkspaceID, &item.Name, &item.ScopeKind, &item.ScopeID,
		&item.Plugin, &item.Mode, &item.Enabled, &item.IntervalSeconds,
		&rawLabels, &rawForm, &item.RawTOML, &item.HasSecrets, &item.Revision,
		&item.CreatedAt, &item.UpdatedAt,
	); err != nil {
		return Config{}, err
	}
	item.Labels = map[string]string{}
	_ = json.Unmarshal(rawLabels, &item.Labels)
	item.FormValues = map[string]any{}
	_ = json.Unmarshal(rawForm, &item.FormValues)
	// Always apply defensive redaction on read so legacy rows never expose plaintext credentials.
	if !item.HasSecrets && (FormContainsSecrets(item.Plugin, item.FormValues) || TOMLContainsSecrets(item.Plugin, item.RawTOML)) {
		item.HasSecrets = true
	}
	item.FormValues = MaskFormValues(item.Plugin, item.FormValues)
	item.RawTOML = RedactTOML(item.Plugin, item.RawTOML)
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}
