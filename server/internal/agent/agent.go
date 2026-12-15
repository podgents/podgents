// Package agent implements agent configuration, extensions (skills/MCP/runtime variables), and
// usage eligibility (AG-01..AG-09).
//
// Two decision chains must not be mixed:
//   - Usage eligibility (CanUseAgent): a public agent is usable by any member of the workspace;
//     a private agent only by its creator and work the creator has arranged. Being able to manage
//     a private config as an admin does not mean being able to use it.
//   - Execution capability (authz.Decide, ActorKind=agent): takes the run initiator's personal
//     grant for this agent (agent_permission_grants), then checks the initiator's own role and app
//     grants; if neither suffices, one-time elevation may be used. Grants follow the user, not the
//     creator/configurer; workspace isolation still applies.
//
// Config versions:
//   - Each save adds a row to agent_config_versions; in-flight runs use the version captured at
//     start, later runs read the latest version.
//   - Personal grants are not versioned and are evaluated live against the latest row (AG-09):
//     revocation takes effect immediately for subsequent tool requests.
//
// Secrets:
//   - Sensitive runtime variable values and MCP connection secrets are stored only as ciphertext
//     references in secrets; responses and config snapshots keep only the reference and a
//     "configured" marker. Plaintext is decrypted only inside PrepareExecution (execution
//     injection) and is never written to logs or events.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/avatar"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/naming"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/vault"
)

// RequestMeta carries request identifiers for auditing (shared with the identity module).
type RequestMeta = identity.RequestMeta

// Agent is the externally visible agent configuration. Sensitive variables expose only
// "configured" and version, never plaintext.
type Agent struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Description is a one-line responsibility, used in agent lists and the member roster in topic prompts.
	Description   string      `json:"description"`
	Visibility    string      `json:"visibility"`
	Public        bool        `json:"public"`
	Enabled       bool        `json:"enabled"`
	ConfigVersion int         `json:"config_version"`
	RuntimeKind   string      `json:"runtime_kind"`
	MachineID     string      `json:"machine_id"`
	Tool          string      `json:"tool"`
	Model         string      `json:"model"`
	ThinkingLevel string      `json:"thinking_level"`
	FastMode      bool        `json:"fast_mode"`
	LaunchArgs    []string    `json:"launch_args"`
	RuntimePool   RuntimePool `json:"runtime_pool"`
	RolePrompt    string      `json:"role_prompt"`
	WorkDir       string      `json:"work_dir"`
	// MyPermissionPoints is the current requester's own grant for this agent; other users' grants are not returned.
	MyPermissionPoints []string `json:"my_permission_points"`
	// GrantablePermissionPoints are the permission points the requester's role may select.
	GrantablePermissionPoints []string `json:"grantable_permission_points"`
	// CanUse reports whether the requester may trigger this agent (usage eligibility, distinct from grants).
	CanUse        bool                 `json:"can_use"`
	Skills        []SkillRef           `json:"skills"`
	RuntimeSkills []RuntimeSkillToggle `json:"runtime_skills"`
	McpServers    []McpRef             `json:"mcp_servers"`
	Variables     []VariableRef        `json:"variables"`
	// ModelService is present only for the official runtime: the workspace endpoint its models
	// and credential come from.
	ModelService *ModelServiceSummary `json:"model_service,omitempty"`
	Avatar       string               `json:"avatar"`
	CreatedBy    string               `json:"created_by"`
	CreatedAt    time.Time            `json:"created_at"`
	UpdatedAt    time.Time            `json:"updated_at"`
	// ArchivedAt is set when the agent is set aside; archived agents stay readable and restorable.
	ArchivedAt *time.Time      `json:"archived_at,omitempty"`
	Runtime    *RuntimeSummary `json:"runtime,omitempty"`
	// Bot carries the lightweight Bot summary when Bot mode has been configured for this agent.
	Bot *BotSummary `json:"bot,omitempty"`
	// Integrations carries lightweight summaries of external channel integrations attached to this agent.
	Integrations []IntegrationSummary `json:"integrations,omitempty"`
}

// IntegrationSummary is a lightweight projection of one agent integration embedded in agent list/detail responses.
type IntegrationSummary struct {
	ID           string `json:"id"`
	Provider     string `json:"provider"`
	Name         string `json:"name"`
	Enabled      bool   `json:"enabled"`
	Status       string `json:"status"`
	ExternalName string `json:"external_name,omitempty"`
}

// IntegrationSummaryLoader batch-loads lightweight integration summaries for rendered agents.
type IntegrationSummaryLoader interface {
	LoadAgentIntegrationSummaries(ctx context.Context, workspaceID string, agents []Agent) (map[string][]IntegrationSummary, error)
}

// BotSummary is the lightweight Bot mode projection embedded in agent list and detail responses
// so clients render Bot filters, status indicators, and next wake times without N+1 calls.
type BotSummary struct {
	Enabled        bool       `json:"enabled"`
	AutonomyPaused bool       `json:"autonomy_paused"`
	State          string     `json:"state"`
	HomeTopicID    string     `json:"home_topic_id,omitempty"`
	NextWakeAt     *time.Time `json:"next_wake_at,omitempty"`
}

// BotSummaryLoader batch-loads lightweight Bot summaries for rendered agents.
type BotSummaryLoader interface {
	LoadAgentSummaries(ctx context.Context, workspaceID string, agents []Agent) (map[string]BotSummary, error)
}

// RuntimeSummary aggregates the tool state needed for execution so the UI can explain why some
// configurations cannot be saved. It contains only facts reported by the machine, no credentials.
type RuntimeSummary struct {
	MachineState string               `json:"machine_state"`
	Tool         *machine.Tool        `json:"tool,omitempty"`
	Capabilities []machine.Capability `json:"capabilities"`
	Blockers     []RuntimeBlocker     `json:"blockers"`
}

// ModelServiceSummary reports whether the workspace model endpoint the official runtime needs is
// configured. It never carries the key.
type ModelServiceSummary struct {
	Configured   bool   `json:"configured"`
	API          string `json:"api,omitempty"`
	Models       int    `json:"models"`
	DefaultModel string `json:"default_model,omitempty"`
}

// RuntimeBlocker explains why the current configuration cannot execute safely (e.g. machine unbound, tool not installed).
type RuntimeBlocker struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

// SkillRef is a skill bound to an agent with its pinned version and optional follow-latest flag.
type SkillRef struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Version       int    `json:"version"`
	LatestVersion int    `json:"latest_version,omitempty"`
	FollowLatest  bool   `json:"follow_latest,omitempty"`
	Available     bool   `json:"available"`
}

// RuntimeSkillToggle is an agent's switch for a tool's built-in skills (runtime skills).
//
// Runtime skills are not in the workspace skill catalog and are not copied when the agent is
// saved: this only records whether to hand them to the tool for this execution. A toggle belongs
// to the current agent only; it does not modify the tool's local config or affect other agents.
type RuntimeSkillToggle struct {
	Tool    string `json:"tool"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Enabled bool   `json:"enabled"`
}

// McpRef is an MCP connection bound to an agent.
type McpRef struct {
	ConnectionID string `json:"connection_id"`
	Name         string `json:"name"`
	Endpoint     string `json:"endpoint,omitempty"`
	Available    bool   `json:"available"`
}

// VariableRef is runtime variable metadata; sensitive values are never echoed back.
type VariableRef struct {
	Key        string `json:"key"`
	Secret     bool   `json:"secret"`
	Configured bool   `json:"configured"`
	Version    int    `json:"version,omitempty"`
}

// VariableWrite is the write form for a runtime variable: keep retains, set writes, clear empties.
// A sensitive variable's value is write-only; masked values are never treated as a new value to overwrite.
type VariableWrite struct {
	Key       string `json:"key"`
	Secret    bool   `json:"secret"`
	Operation string `json:"operation"`
	Value     string `json:"value"`
	// secretRef / refVersion are filled server-side only by "restore historical config"; HTTP does
	// not accept ciphertext references: a client cannot pick arbitrary historical ciphertext, only
	// references from this agent's own snapshot.
	secretRef  string
	refVersion int
}

// Write is the input for creating or fully replacing an agent configuration.
type Write struct {
	Name string `json:"name"`
	// RuntimeKind selects where the Agent executes: "machine" (a user-connected machine and its
	// installed tool) or "official" (the platform-provided Pi host with the workspace model
	// service). Empty means "machine".
	RuntimeKind        string               `json:"runtime_kind"`
	Visibility         string               `json:"visibility"`
	MachineID          string               `json:"machine_id"`
	Tool               string               `json:"tool"`
	Model              string               `json:"model"`
	ThinkingLevel      string               `json:"thinking_level"`
	FastMode           bool                 `json:"fast_mode"`
	LaunchArgs         []string             `json:"launch_args"`
	RuntimePool        *RuntimePool         `json:"runtime_pool,omitempty"`
	RolePrompt         string               `json:"role_prompt"`
	WorkDir            string               `json:"work_dir"`
	Skills             []string             `json:"skills"`
	FollowLatestSkills []string             `json:"follow_latest_skills,omitempty"`
	RuntimeSkills      []RuntimeSkillToggle `json:"runtime_skills"`
	McpServers         []string             `json:"mcp_servers"`
	Variables          []VariableWrite      `json:"variables"`
	Enabled            *bool                `json:"enabled"`
	// Avatar is the avatar value (see internal/avatar); empty means unset, and changing it does not bump the config version.
	Avatar string `json:"avatar"`
	// Description is a human-readable responsibility blurb (e.g. "owns the web client"); also not versioned.
	Description string `json:"description"`
}

// Options are the service instance parameters.
type Options struct {
	// ElevationTTL is the lifetime of a one-time elevation request; once expired, a late approval does not revive it.
	ElevationTTL time.Duration
	// RunVisibility is injected by the run module to decide whether a user may view a run and its
	// elevation requests. When not injected, a conservative default applies: only the run's
	// initiator can see it (private topic content does not leak to unrelated members).
	RunVisibility RunVisibility
	// Logger records non-fatal errors such as event/audit write failures; defaults to slog.Default when nil.
	Logger *slog.Logger
	// OfflineAfter defines when a machine that stopped reporting is shown offline; zero uses 90 seconds.
	OfflineAfter time.Duration
}

// Service is the single entry point for agent configuration and one-time elevation.
type Service struct {
	pool   *pgxpool.Pool
	vault  *vault.Vault
	skills *skill.Service
	pub    *events.Publisher
	opts   Options
	now    func() time.Time
	// official provisions the official runtime machine; nil means the platform does not offer it.
	official OfficialRuntime
	// models reads the workspace model service used by the official runtime; nil means unconfigured.
	models ModelService
	// bots hydrates lightweight Bot summaries onto list and detail responses without N+1 queries.
	bots         BotSummaryLoader
	integrations IntegrationSummaryLoader
}

// OfficialRuntime provisions the platform-provided execution host for a workspace.
type OfficialRuntime interface {
	Enabled() bool
	Ensure(ctx context.Context, workspaceID string) (string, error)
}

// ModelService reads the workspace model endpoint; the agent module only needs the visible part.
type ModelService interface {
	Get(ctx context.Context, workspaceID string) (modelcfg.View, error)
	Resolve(ctx context.Context, workspaceID string) (modelcfg.Resolved, error)
}

// New constructs the agent service. skills is the skill catalog; publisher may be nil (no events, for tests).
func New(pool *pgxpool.Pool, secretVault *vault.Vault, skills *skill.Service, publisher *events.Publisher, opts Options) *Service {
	if opts.ElevationTTL <= 0 {
		opts.ElevationTTL = 15 * time.Minute
	}
	if opts.OfflineAfter <= 0 {
		opts.OfflineAfter = 90 * time.Second
	}
	return &Service{
		pool:   pool,
		vault:  secretVault,
		skills: skills,
		pub:    publisher,
		opts:   opts,
		now:    func() time.Time { return time.Now().UTC() },
	}
}

// SetClock fixes time for tests.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// SetRunVisibility is called by the run module to inject the run visibility check.
func (s *Service) SetRunVisibility(visibility RunVisibility) { s.opts.RunVisibility = visibility }

// SetOfficialRuntime injects the platform-provided execution host.
func (s *Service) SetOfficialRuntime(runtime OfficialRuntime) { s.official = runtime }

// SetModelService injects the workspace model endpoint source.
func (s *Service) SetModelService(models ModelService) { s.models = models }

// SetBotSummaryLoader injects batch Bot summary hydration for agent list and detail responses.
func (s *Service) SetBotSummaryLoader(loader BotSummaryLoader) { s.bots = loader }

// SetIntegrationSummaryLoader injects batch integration summary hydration for agent list and detail responses.
func (s *Service) SetIntegrationSummaryLoader(loader IntegrationSummaryLoader) {
	s.integrations = loader
}

var (
	variableKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	modelPattern       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,79}$`)
)

const (
	maxRolePromptRunes = 20000
	// maxDescriptionRunes caps the responsibility blurb: it appears in the topic prompt roster and must be one line.
	maxDescriptionRunes = 200
	maxVariables        = 64
	maxVariableValue    = 4096
	// maxLaunchArgs caps custom launch args: enough for common flags without bloating the config.
	maxLaunchArgs      = 32
	maxLaunchArgRunes  = 200
	maxLaunchArgsRunes = 2000
)

// storedConfig is one row of agent_config_versions.
type storedConfig struct {
	Version       int
	Name          string
	RuntimeKind   string
	Visibility    string
	MachineID     *string
	Tool          string
	Model         string
	ThinkingLevel string
	FastMode      bool
	LaunchArgs    []string
	RuntimePool   RuntimePool
	RolePrompt    string
	WorkDir       string
	Enabled       bool
	Skills        []skillBinding
	RuntimeSkills []RuntimeSkillToggle
	McpServers    []mcpBinding
	Variables     []variableEntry
	CreatedBy     string
	CreatedAt     time.Time
}

type skillBinding struct {
	ID           string `json:"id"`
	Version      int    `json:"version"`
	FollowLatest bool   `json:"follow_latest,omitempty"`
}

type mcpBinding struct {
	ConnectionID string `json:"connection_id"`
}

type variableEntry struct {
	Key      string `json:"key"`
	Secret   bool   `json:"secret"`
	Value    string `json:"value,omitempty"`
	SecretID string `json:"secret_id,omitempty"`
	Version  int    `json:"version,omitempty"`
	HasValue bool   `json:"has_value"`
}

// agentRow is one row of the agents table.
type agentRow struct {
	ID            string
	WorkspaceID   string
	Name          string
	Description   string
	RuntimeKind   string
	Visibility    string
	MachineID     *string
	Tool          string
	Enabled       bool
	Avatar        string
	ConfigVersion int
	CreatedBy     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	ArchivedAt    *time.Time
}

func (s *Service) loadAgent(ctx context.Context, workspaceID, agentID string) (agentRow, error) {
	if _, err := uuid.Parse(agentID); err != nil {
		// An invalid ID cannot be an agent in this workspace; treat it as not found.
		return agentRow{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	var row agentRow
	err := s.pool.QueryRow(ctx, `
		SELECT id, workspace_id, name, description, runtime_kind, visibility, machine_id::text, tool, enabled, avatar,
		       config_version, created_by, created_at, updated_at, archived_at
		FROM agents
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, agentID,
	).Scan(&row.ID, &row.WorkspaceID, &row.Name, &row.Description, &row.RuntimeKind, &row.Visibility, &row.MachineID, &row.Tool,
		&row.Enabled, &row.Avatar, &row.ConfigVersion, &row.CreatedBy, &row.CreatedAt, &row.UpdatedAt, &row.ArchivedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return agentRow{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return agentRow{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	row.CreatedAt = row.CreatedAt.UTC()
	row.UpdatedAt = row.UpdatedAt.UTC()
	return row, nil
}

// configColumns are the columns needed to read a config snapshot; order must match scanConfig's arguments.
const configColumns = `version, name, runtime_kind, visibility, machine_id::text, tool, model, thinking_level,
	fast_mode, launch_args, runtime_pool, role_prompt, work_dir, enabled, skills, runtime_skills,
	mcp_servers, variables, created_by, created_at`

// rowScanner is satisfied by both pgx.Row and pgx.Rows, letting one scan path serve single- and multi-row reads.
type rowScanner interface {
	Scan(dest ...any) error
}

func (s *Service) loadConfig(ctx context.Context, agentID string, version int) (storedConfig, error) {
	cfg, found, err := s.loadConfigVersion(ctx, agentID, version)
	if err != nil {
		return storedConfig{}, err
	}
	if !found {
		return storedConfig{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "config_version_missing"})
	}
	return cfg, nil
}

// loadConfigVersion reads a full snapshot row; found=false means the version does not exist (semantics decided by the caller).
func (s *Service) loadConfigVersion(ctx context.Context, agentID string, version int) (storedConfig, bool, error) {
	cfg, err := scanConfig(s.pool.QueryRow(ctx, `
		SELECT `+configColumns+`
		FROM agent_config_versions WHERE agent_id = $1 AND version = $2`, agentID, version))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return storedConfig{}, false, nil
		}
		return storedConfig{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return cfg, true, nil
}

// scanConfig decodes a config snapshot row into a struct and fills nil array fields with empty slices.
// extra holds targets for additional query columns, appended after the snapshot columns.
func scanConfig(row rowScanner, extra ...any) (storedConfig, error) {
	var cfg storedConfig
	var skillsJSON, runtimeSkillsJSON, mcpJSON, variablesJSON, launchArgsJSON, runtimePoolJSON []byte
	dest := []any{&cfg.Version, &cfg.Name, &cfg.RuntimeKind, &cfg.Visibility, &cfg.MachineID, &cfg.Tool, &cfg.Model,
		&cfg.ThinkingLevel, &cfg.FastMode, &launchArgsJSON, &runtimePoolJSON, &cfg.RolePrompt, &cfg.WorkDir, &cfg.Enabled,
		&skillsJSON, &runtimeSkillsJSON, &mcpJSON, &variablesJSON,
		&cfg.CreatedBy, &cfg.CreatedAt}
	dest = append(dest, extra...)
	if err := row.Scan(dest...); err != nil {
		return storedConfig{}, err
	}
	if err := json.Unmarshal(skillsJSON, &cfg.Skills); err != nil {
		return storedConfig{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_skills"})
	}
	if err := json.Unmarshal(runtimeSkillsJSON, &cfg.RuntimeSkills); err != nil {
		return storedConfig{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_runtime_skills"})
	}
	if err := json.Unmarshal(mcpJSON, &cfg.McpServers); err != nil {
		return storedConfig{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_mcp"})
	}
	if err := json.Unmarshal(variablesJSON, &cfg.Variables); err != nil {
		return storedConfig{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_variables"})
	}
	if err := json.Unmarshal(launchArgsJSON, &cfg.LaunchArgs); err != nil {
		return storedConfig{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_launch_args"})
	}
	if len(runtimePoolJSON) > 0 {
		if err := json.Unmarshal(runtimePoolJSON, &cfg.RuntimePool); err != nil {
			return storedConfig{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_runtime_pool"})
		}
	}
	cfg.CreatedAt = cfg.CreatedAt.UTC()
	if cfg.Skills == nil {
		cfg.Skills = []skillBinding{}
	}
	if cfg.RuntimeSkills == nil {
		cfg.RuntimeSkills = []RuntimeSkillToggle{}
	}
	if cfg.McpServers == nil {
		cfg.McpServers = []mcpBinding{}
	}
	if cfg.Variables == nil {
		cfg.Variables = []variableEntry{}
	}
	if cfg.LaunchArgs == nil {
		cfg.LaunchArgs = []string{}
	}
	return cfg, nil
}

// List returns agents visible to the caller: public ones, ones they created, or all if they can
// manage every agent. Private agents are hidden from other regular members to avoid leaking existence.
// Archived agents are one list of their own: `archived` selects them, the default list leaves them out.
func (s *Service) List(ctx context.Context, workspaceID, viewerID string, managesAny, archived bool) ([]Agent, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.workspace_id, a.name, a.description, a.visibility, a.machine_id::text, a.tool,
		       a.enabled, a.avatar, a.config_version, a.created_by, a.created_at, a.updated_at, a.archived_at,
		       c.runtime_kind, c.model, c.thinking_level, c.fast_mode, c.launch_args, c.runtime_pool, c.role_prompt, c.work_dir,
		       c.skills, c.runtime_skills, c.mcp_servers, c.variables
		FROM agents a
		JOIN agent_config_versions c ON c.agent_id = a.id AND c.version = a.config_version
		WHERE a.workspace_id = $1 AND a.deleted_at IS NULL
		  AND (a.visibility = 'public' OR a.created_by = $2 OR $3)
		  AND (a.archived_at IS NOT NULL) = $4
		ORDER BY a.updated_at DESC, a.id`, workspaceID, viewerID, managesAny, archived)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	type pending struct {
		row agentRow
		cfg storedConfig
	}
	items := make([]pending, 0)
	skillIDs := make([]string, 0)
	connectionIDs := make([]string, 0)
	for rows.Next() {
		var p pending
		var skillsJSON, runtimeSkillsJSON, mcpJSON, variablesJSON, launchArgsJSON, runtimePoolJSON []byte
		if err := rows.Scan(&p.row.ID, &p.row.WorkspaceID, &p.row.Name, &p.row.Description, &p.row.Visibility,
			&p.row.MachineID, &p.row.Tool, &p.row.Enabled, &p.row.Avatar, &p.row.ConfigVersion, &p.row.CreatedBy,
			&p.row.CreatedAt, &p.row.UpdatedAt, &p.row.ArchivedAt, &p.cfg.RuntimeKind, &p.cfg.Model, &p.cfg.ThinkingLevel, &p.cfg.FastMode,
			&launchArgsJSON, &runtimePoolJSON, &p.cfg.RolePrompt, &p.cfg.WorkDir, &skillsJSON,
			&runtimeSkillsJSON, &mcpJSON, &variablesJSON); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		p.cfg.Tool = p.row.Tool
		p.cfg.Name = p.row.Name
		p.cfg.Visibility = p.row.Visibility
		p.cfg.Enabled = p.row.Enabled
		p.cfg.MachineID = p.row.MachineID
		if err := json.Unmarshal(skillsJSON, &p.cfg.Skills); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := json.Unmarshal(runtimeSkillsJSON, &p.cfg.RuntimeSkills); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := json.Unmarshal(mcpJSON, &p.cfg.McpServers); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := json.Unmarshal(variablesJSON, &p.cfg.Variables); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := json.Unmarshal(launchArgsJSON, &p.cfg.LaunchArgs); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if len(runtimePoolJSON) > 0 {
			if err := json.Unmarshal(runtimePoolJSON, &p.cfg.RuntimePool); err != nil {
				return nil, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		for _, binding := range p.cfg.Skills {
			skillIDs = append(skillIDs, binding.ID)
		}
		for _, binding := range p.cfg.McpServers {
			connectionIDs = append(connectionIDs, binding.ConnectionID)
		}
		p.row.CreatedAt = p.row.CreatedAt.UTC()
		p.row.UpdatedAt = p.row.UpdatedAt.UTC()
		items = append(items, p)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	skillRefs, err := s.skills.Refs(ctx, workspaceID, uniqueStrings(skillIDs))
	if err != nil {
		return nil, err
	}
	connectionRefs, err := s.connectionRefs(ctx, workspaceID, uniqueStrings(connectionIDs))
	if err != nil {
		return nil, err
	}
	machines, err := s.machineRefs(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	quotas, err := s.loadMachineToolQuotas(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	slotStates, err := s.loadSlotStates(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	access, err := s.viewerAccess(ctx, workspaceID, viewerID)
	if err != nil {
		return nil, err
	}
	service := s.modelServiceView(ctx, workspaceID)
	out := make([]Agent, 0, len(items))
	for _, p := range items {
		out = append(out, s.render(p.row, p.cfg, skillRefs, connectionRefs, machines, quotas, slotStates,
			access.forAgent(p.row.ID, p.row.CreatedBy, p.row.Visibility), service))
	}
	s.attachBotSummaries(ctx, workspaceID, out)
	s.attachIntegrationSummaries(ctx, workspaceID, out)
	return out, nil
}

// CountArchived counts the archived agents the caller can see, so the list can offer the archive
// switch without reading a full page of them.
func (s *Service) CountArchived(ctx context.Context, workspaceID, viewerID string, managesAny bool) (int, error) {
	var total int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM agents a
		WHERE a.workspace_id = $1 AND a.deleted_at IS NULL AND a.archived_at IS NOT NULL
		  AND (a.visibility = 'public' OR a.created_by = $2 OR $3)`, workspaceID, viewerID, managesAny).Scan(&total)
	if err != nil {
		return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return total, nil
}

// Get returns a single agent; invisible agents are treated as not found (404) so private configs do not leak.
func (s *Service) Get(ctx context.Context, workspaceID, agentID, viewerID string, managesAny bool) (Agent, error) {
	row, err := s.loadAgent(ctx, workspaceID, agentID)
	if err != nil {
		return Agent{}, err
	}
	if row.Visibility != "public" && row.CreatedBy != viewerID && !managesAny {
		return Agent{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	cfg, err := s.loadConfig(ctx, row.ID, row.ConfigVersion)
	if err != nil {
		return Agent{}, err
	}
	skillIDs := make([]string, 0, len(cfg.Skills))
	for _, binding := range cfg.Skills {
		skillIDs = append(skillIDs, binding.ID)
	}
	connectionIDs := make([]string, 0, len(cfg.McpServers))
	for _, binding := range cfg.McpServers {
		connectionIDs = append(connectionIDs, binding.ConnectionID)
	}
	skillRefs, err := s.skills.Refs(ctx, workspaceID, uniqueStrings(skillIDs))
	if err != nil {
		return Agent{}, err
	}
	connectionRefs, err := s.connectionRefs(ctx, workspaceID, uniqueStrings(connectionIDs))
	if err != nil {
		return Agent{}, err
	}
	machines, err := s.machineRefs(ctx, workspaceID)
	if err != nil {
		return Agent{}, err
	}
	quotas, err := s.loadMachineToolQuotas(ctx, workspaceID)
	if err != nil {
		return Agent{}, err
	}
	slotStates, err := s.loadSlotStates(ctx, workspaceID)
	if err != nil {
		return Agent{}, err
	}
	access, err := s.viewerAccess(ctx, workspaceID, viewerID)
	if err != nil {
		return Agent{}, err
	}
	rendered := s.render(row, cfg, skillRefs, connectionRefs, machines, quotas, slotStates,
		access.forAgent(row.ID, row.CreatedBy, row.Visibility), s.modelServiceView(ctx, workspaceID))
	slice := []Agent{rendered}
	s.attachBotSummaries(ctx, workspaceID, slice)
	s.attachIntegrationSummaries(ctx, workspaceID, slice)
	return slice[0], nil
}

func (s *Service) attachBotSummaries(ctx context.Context, workspaceID string, items []Agent) {
	if s.bots == nil || len(items) == 0 {
		return
	}
	summaries, err := s.bots.LoadAgentSummaries(ctx, workspaceID, items)
	if err != nil {
		if s.opts.Logger != nil {
			s.opts.Logger.Warn("bot_summary_load_failed", "workspace_id", workspaceID, "error", err)
		}
		return
	}
	for i := range items {
		if summary, ok := summaries[items[i].ID]; ok {
			copySummary := summary
			items[i].Bot = &copySummary
		}
	}
}

func (s *Service) attachIntegrationSummaries(ctx context.Context, workspaceID string, items []Agent) {
	if s.integrations == nil || len(items) == 0 {
		return
	}
	summaries, err := s.integrations.LoadAgentIntegrationSummaries(ctx, workspaceID, items)
	if err != nil {
		if s.opts.Logger != nil {
			s.opts.Logger.Warn("integration_summary_load_failed", "workspace_id", workspaceID, "error", err)
		}
		return
	}
	for i := range items {
		if list, ok := summaries[items[i].ID]; ok && len(list) > 0 {
			items[i].Integrations = list
		}
	}
}

// Create creates an agent and writes config version 1. Any workspace member may create their own agent (AG-01).
func (s *Service) Create(ctx context.Context, workspaceID, actorID string, in Write, meta RequestMeta) (Agent, error) {
	return s.save(ctx, workspaceID, actorID, "", in, nil, meta)
}

// Update fully replaces the agent config and produces a new version; the caller must have already
// checked "creator or can manage all agents".
func (s *Service) Update(ctx context.Context, workspaceID, actorID, agentID string, in Write, ifMatch *int, meta RequestMeta) (Agent, error) {
	return s.save(ctx, workspaceID, actorID, agentID, in, ifMatch, meta)
}

// SetArchived archives an agent or restores it.
//
// Archiving only records a timestamp: configuration, versions, grants and run history stay as they
// are, so a restore brings the same agent back. Archived agents are still readable by the API; the
// default list leaves them out, and they do not reserve their name.
func (s *Service) SetArchived(ctx context.Context, workspaceID, actorID, agentID string, archived bool, meta RequestMeta) (Agent, error) {
	if _, err := uuid.Parse(agentID); err != nil {
		return Agent{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Agent{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var name string
	var storedArchivedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT name, archived_at FROM agents
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
		FOR UPDATE`, workspaceID, agentID).Scan(&name, &storedArchivedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Agent{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Agent{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	// A restore puts the agent back in the live list, where names are unique again: if another
	// agent took its name meanwhile, it comes back under the next free one instead of failing.
	restoredName := name
	if !archived && storedArchivedAt != nil {
		taken, err := s.liveNameTaken(ctx, tx, workspaceID, agentID)
		if err != nil {
			return Agent{}, err
		}
		if taken(name) {
			candidate, ok := naming.Copy(name, 80, taken)
			if !ok {
				return Agent{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_name_exists"})
			}
			restoredName = candidate
		}
	}

	// Archiving twice keeps the first timestamp; restoring always clears it.
	var archivedAt any
	if archived {
		archivedAt = s.now()
	}
	tag, err := tx.Exec(ctx, `
		UPDATE agents
		SET name = $5,
		    archived_at = CASE WHEN $3::boolean THEN COALESCE(archived_at, $4::timestamptz) ELSE NULL END,
		    updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, agentID, archived, archivedAt, restoredName)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Agent{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_name_exists"})
		}
		return Agent{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if tag.RowsAffected() == 0 {
		return Agent{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	action := "agent.archive"
	if !archived {
		action = "agent.unarchive"
	}
	details := map[string]any{"archived": archived}
	if restoredName != name {
		details["renamed_to"] = restoredName
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: action, TargetKind: "agent", TargetID: agentID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: details,
	}); err != nil {
		return Agent{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Agent{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.Get(ctx, workspaceID, agentID, actorID, true)
}

// liveNameTaken reports names used by agents in the live list, compared case-insensitively. The
// agent being restored is ignored: only the others can block a name.
func (s *Service) liveNameTaken(ctx context.Context, tx pgx.Tx, workspaceID, agentID string) (func(string) bool, error) {
	rows, err := tx.Query(ctx, `
		SELECT lower(name) FROM agents
		WHERE workspace_id = $1 AND deleted_at IS NULL AND archived_at IS NULL AND id <> $2`,
		workspaceID, agentID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	used := map[string]struct{}{}
	for rows.Next() {
		var liveName string
		if err := rows.Scan(&liveName); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		used[liveName] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return func(candidate string) bool {
		_, ok := used[strings.ToLower(candidate)]
		return ok
	}, nil
}

// saveIntent carries why this save happened: restoring historical config records the source version
// and uses a different audit action.
type saveIntent struct {
	// restoreFrom non-nil means this save was triggered by restoring historical config version N.
	restoreFrom *int
}

func (s *Service) save(ctx context.Context, workspaceID, actorID, agentID string, in Write, ifMatch *int, meta RequestMeta) (Agent, error) {
	return s.saveWith(ctx, workspaceID, actorID, agentID, in, ifMatch, meta, saveIntent{})
}

func (s *Service) saveWith(ctx context.Context, workspaceID, actorID, agentID string, in Write, ifMatch *int,
	meta RequestMeta, intent saveIntent) (Agent, error) {
	// Provision the platform host before opening the transaction: the machine row the config binds
	// to must exist by the time validation resolves it.
	if err := s.provisionOfficialForWorkspace(ctx, workspaceID, in); err != nil {
		return Agent{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Agent{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	isCreate := agentID == ""
	var row agentRow
	var previous *storedConfig
	if !isCreate {
		err := tx.QueryRow(ctx, `
			SELECT id, workspace_id, name, description, visibility, machine_id::text, tool, enabled, avatar,
			       config_version, created_by, created_at, updated_at
			FROM agents
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
			FOR UPDATE`, workspaceID, agentID,
		).Scan(&row.ID, &row.WorkspaceID, &row.Name, &row.Description, &row.Visibility, &row.MachineID, &row.Tool,
			&row.Enabled, &row.Avatar, &row.ConfigVersion, &row.CreatedBy, &row.CreatedAt, &row.UpdatedAt)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return Agent{}, v1.NewAPIError(v1.ErrNotFound, nil)
			}
			return Agent{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if ifMatch != nil && *ifMatch != row.ConfigVersion {
			return Agent{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"expected": row.ConfigVersion, "actual": *ifMatch,
			})
		}
		cfg, err := loadConfigTx(ctx, tx, row.ID, row.ConfigVersion)
		if err != nil {
			return Agent{}, err
		}
		previous = &cfg
	} else if ifMatch != nil {
		return Agent{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "If-Match"})
	}

	ownerID := actorID
	if !isCreate {
		ownerID = row.CreatedBy
	}
	cfg, err := s.validateConfig(ctx, tx, workspaceID, actorID, ownerID, agentID, in, previous)
	if err != nil {
		return Agent{}, err
	}
	// Avatar is display-only: it is resolved and written directly on the agents row, not into the
	// config version snapshot, so changing it neither bumps config_version nor affects in-flight runs.
	avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindAgent, in.Avatar)
	if err != nil {
		return Agent{}, err
	}
	avatarRaw := avatarValue.String()
	// Description is like avatar: it only affects display and prompts, is not versioned, and does not change in-flight runs.
	description, err := normalizeDescription(in.Description)
	if err != nil {
		return Agent{}, err
	}
	skillsJSON, _ := json.Marshal(cfg.Skills)
	runtimeSkillsJSON, _ := json.Marshal(cfg.RuntimeSkills)
	mcpJSON, _ := json.Marshal(cfg.McpServers)
	variablesJSON, _ := json.Marshal(cfg.Variables)
	launchArgsJSON, _ := json.Marshal(cfg.LaunchArgs)
	runtimePoolJSON, _ := json.Marshal(cfg.RuntimePool)

	if isCreate {
		var machineID any
		if cfg.MachineID != nil {
			machineID = *cfg.MachineID
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO agents (workspace_id, name, description, visibility, runtime_kind, machine_id, tool, enabled, avatar, runtime_pool, config_version, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 1, $11) RETURNING id`,
			workspaceID, cfg.Name, description, cfg.Visibility, cfg.RuntimeKind, machineID, cfg.Tool, cfg.Enabled, avatarRaw, runtimePoolJSON, actorID,
		).Scan(&agentID)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return Agent{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_name_exists"})
			}
			return Agent{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		cfg.Version = 1
	} else {
		cfg.Version = row.ConfigVersion + 1
		var machineID any
		if cfg.MachineID != nil {
			machineID = *cfg.MachineID
		}
		_, err := tx.Exec(ctx, `
			UPDATE agents SET name = $2, description = $3, visibility = $4, runtime_kind = $5, machine_id = $6, tool = $7,
			       enabled = $8, avatar = $9, runtime_pool = $10, config_version = $11, updated_at = now()
			WHERE id = $1`, agentID, cfg.Name, description, cfg.Visibility, cfg.RuntimeKind, machineID, cfg.Tool, cfg.Enabled,
			avatarRaw, runtimePoolJSON, cfg.Version)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return Agent{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_name_exists"})
			}
			return Agent{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if cfg.Visibility != row.Visibility {
			// Keep the bot's persistent home topic subtree aligned with the agent's visibility.
			if _, err := tx.Exec(ctx, `
				WITH RECURSIVE tree AS (
					SELECT home_topic_id AS id FROM agent_bots
					WHERE workspace_id = $1 AND agent_id = $2 AND home_topic_id IS NOT NULL
					UNION ALL
					SELECT child.id FROM topics child
					JOIN tree ON child.parent_topic_id = tree.id
					WHERE child.workspace_id = $1 AND child.deleted_at IS NULL
				)
				UPDATE topics SET visibility = $3, version = version + 1, updated_at = now()
				WHERE workspace_id = $1 AND id IN (SELECT id FROM tree)`,
				workspaceID, agentID, cfg.Visibility); err != nil {
				return Agent{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if cfg.Visibility == "private" {
				// Private agents may only execute under their creator's grants and expose their home
				// topic subtree solely to their creator.
				if _, err := tx.Exec(ctx, `
					UPDATE agent_bots SET delegated_by = $3, version = version + 1, updated_at = now()
					WHERE workspace_id = $1 AND agent_id = $2 AND delegated_by <> $3`,
					workspaceID, agentID, row.CreatedBy); err != nil {
					return Agent{}, v1.NewAPIError(v1.ErrInternal, nil)
				}
				if _, err := tx.Exec(ctx, `
					WITH RECURSIVE tree AS (
						SELECT home_topic_id AS id FROM agent_bots
						WHERE workspace_id = $1 AND agent_id = $2 AND home_topic_id IS NOT NULL
						UNION ALL
						SELECT child.id FROM topics child
						JOIN tree ON child.parent_topic_id = tree.id
						WHERE child.workspace_id = $1 AND child.deleted_at IS NULL
					)
					UPDATE topic_participants
					SET removed_at = now()
					WHERE workspace_id = $1 AND topic_id IN (SELECT id FROM tree)
					  AND participant_kind = 'user' AND participant_id <> $3 AND removed_at IS NULL`,
					workspaceID, agentID, row.CreatedBy); err != nil {
					return Agent{}, v1.NewAPIError(v1.ErrInternal, nil)
				}
				if _, err := tx.Exec(ctx, `
					INSERT INTO topic_participants (
						workspace_id, topic_id, participant_kind, participant_id, role, added_by, added_at, removed_at
					)
					SELECT $1, ab.home_topic_id, 'user', $3, 'member', $4, now(), NULL
					FROM agent_bots ab
					JOIN workspace_members wm
					  ON wm.workspace_id = $1 AND wm.user_id = $3 AND wm.removed_at IS NULL
					WHERE ab.workspace_id = $1 AND ab.agent_id = $2 AND ab.home_topic_id IS NOT NULL
					ON CONFLICT (workspace_id, topic_id, participant_kind, participant_id) DO UPDATE
					SET removed_at = NULL`,
					workspaceID, agentID, row.CreatedBy, actorID); err != nil {
					return Agent{}, v1.NewAPIError(v1.ErrInternal, nil)
				}
			}
		}
		if err := s.clearReplacedSecrets(ctx, tx, workspaceID, previous, cfg.Variables); err != nil {
			return Agent{}, err
		}
	}

	var machineID any
	if cfg.MachineID != nil {
		machineID = *cfg.MachineID
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO agent_config_versions (
			workspace_id, agent_id, version, name, runtime_kind, visibility, machine_id, tool, model,
			thinking_level, fast_mode, launch_args, runtime_pool, role_prompt, work_dir, enabled,
			skills, runtime_skills, mcp_servers, variables, created_by,
			restored_from_version
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)`,
		workspaceID, agentID, cfg.Version, cfg.Name, cfg.RuntimeKind, cfg.Visibility, machineID, cfg.Tool, cfg.Model,
		cfg.ThinkingLevel, cfg.FastMode, launchArgsJSON, runtimePoolJSON, cfg.RolePrompt, cfg.WorkDir, cfg.Enabled,
		skillsJSON, runtimeSkillsJSON, mcpJSON, variablesJSON, actorID,
		intent.restoreFrom); err != nil {
		return Agent{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	action := "agent.update"
	if isCreate {
		action = "agent.create"
	}
	if intent.restoreFrom != nil {
		action = "agent.restore"
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: action, TargetKind: "agent", TargetID: agentID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"config_version": cfg.Version, "visibility": cfg.Visibility, "tool": cfg.Tool,
			"avatar_source": string(avatarValue.Source), "has_description": description != "",
			"enabled": cfg.Enabled,
			"skills":  len(cfg.Skills), "runtime_skills": len(cfg.RuntimeSkills),
			"mcp_servers": len(cfg.McpServers), "variables": len(cfg.Variables),
			"launch_args": len(cfg.LaunchArgs), "restored_from": intent.restoreFrom,
		},
	}); err != nil {
		return Agent{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	// Disabling voids unexecuted elevation requests immediately: a late approval cannot revive them
	// and old permissions are not honored. Single-point revocation happens on the personal grant
	// (SetPermissionGrant) and is not handled here.
	voided, err := voidRevokedOperations(ctx, tx, workspaceID, agentID, "", nil, cfg.Enabled)
	if err != nil {
		return Agent{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Agent{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitVoided(ctx, workspaceID, voided, "permission_revoked", meta)

	return s.Get(ctx, workspaceID, agentID, actorID, true)
}

// normalizeDescription collapses the responsibility blurb to one line: it is a single roster line in
// the prompt, where newlines break the layout and excessive length drowns out others.
func normalizeDescription(raw string) (string, error) {
	description := strings.Join(strings.Fields(raw), " ")
	if utf8.RuneCountInString(description) > maxDescriptionRunes {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "description"})
	}
	return description, nil
}

// validateConfig validates and normalizes a full config; it does not write (the caller stores secrets
// in the same transaction).
func (s *Service) validateConfig(ctx context.Context, tx pgx.Tx, workspaceID, actorID, ownerID, agentID string,
	in Write, previous *storedConfig) (storedConfig, error) {

	var cfg storedConfig
	cfg.Name = strings.TrimSpace(in.Name)
	if cfg.Name == "" || utf8.RuneCountInString(cfg.Name) > 80 {
		return storedConfig{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
	}
	switch in.Visibility {
	case "private", "public":
		cfg.Visibility = in.Visibility
	default:
		return storedConfig{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "visibility"})
	}
	if agentID != "" && cfg.Visibility != "private" {
		var botEnabled bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM agent_bots
				WHERE workspace_id = $1 AND agent_id = $2 AND enabled = true
			)`, workspaceID, agentID).Scan(&botEnabled); err != nil {
			return storedConfig{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if botEnabled {
			return storedConfig{}, unsupportedConfig("visibility", "bot_private_only", "visibility",
				"Bot 仅支持私有可见性", nil)
		}
	}
	cfg.RolePrompt = in.RolePrompt
	if utf8.RuneCountInString(cfg.RolePrompt) > maxRolePromptRunes {
		return storedConfig{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "role_prompt"})
	}
	if err := validateWorkDir(in.WorkDir); err != nil {
		return storedConfig{}, err
	}
	cfg.WorkDir = strings.TrimSpace(in.WorkDir)
	cfg.Enabled = true
	if in.Enabled != nil {
		cfg.Enabled = *in.Enabled
	}

	pool, tool, err := s.validatePool(ctx, tx, workspaceID, ownerID, cfg.Visibility, in, previous)
	if err != nil {
		return storedConfig{}, err
	}
	cfg.RuntimePool = pool
	primary := pool.primarySlot()
	cfg.RuntimeKind = primary.RuntimeKind
	cfg.Tool = primary.Tool
	cfg.Model = primary.Model
	cfg.ThinkingLevel = primary.ThinkingLevel
	cfg.FastMode = primary.FastMode
	cfg.LaunchArgs = append([]string{}, primary.LaunchArgs...)
	if primary.MachineID != "" {
		mID := primary.MachineID
		cfg.MachineID = &mID
	}

	checkCapability := func(capability, field string) error {
		if (cfg.RuntimeKind == RuntimeKindOfficial || cfg.RuntimeKind == RuntimeKindLocal) && tool.Tool == "" {
			return nil
		}
		return requireCapability(tool, capability, field)
	}

	skillIDs := in.Skills
	if previous == nil && skillIDs == nil && s.skills != nil {
		isDesktopPi, err := s.isDesktopPiPool(ctx, tx, workspaceID, pool)
		if err != nil {
			return storedConfig{}, err
		}
		if isDesktopPi && (tool.Tool == "" || toolHasCapability(tool, "skills")) {
			defaults, err := s.skills.BuiltinSkillIDs(ctx, workspaceID)
			if err != nil {
				return storedConfig{}, err
			}
			skillIDs = defaults
		}
	}
	skills, err := s.normalizeSkills(ctx, tx, workspaceID, skillIDs, in.FollowLatestSkills)
	if err != nil {
		return storedConfig{}, err
	}
	cfg.Skills = skills
	if len(skills) > 0 {
		if err := checkCapability("skills", "skills"); err != nil {
			return storedConfig{}, err
		}
	}
	if cfg.Model != "" {
		if err := checkCapability("model_select", "model"); err != nil {
			return storedConfig{}, err
		}
	}
	runtimeSkills, err := normalizeRuntimeSkills(in.RuntimeSkills, cfg.Tool)
	if err != nil {
		return storedConfig{}, err
	}
	cfg.RuntimeSkills = runtimeSkills
	if len(runtimeSkills) > 0 {
		if err := checkCapability("skills", "runtime_skills"); err != nil {
			return storedConfig{}, err
		}
	}
	mcpServers, err := s.normalizeMcpServers(ctx, tx, workspaceID, in.McpServers)
	if err != nil {
		return storedConfig{}, err
	}
	cfg.McpServers = mcpServers
	if len(mcpServers) > 0 {
		if err := checkCapability("mcp", "mcp_servers"); err != nil {
			return storedConfig{}, err
		}
	}

	var previousVariables []variableEntry
	if previous != nil {
		previousVariables = previous.Variables
	}
	variables, err := s.normalizeVariables(ctx, tx, workspaceID, agentID, actorID, in.Variables, previousVariables)
	if err != nil {
		return storedConfig{}, err
	}
	cfg.Variables = variables
	cfg.CreatedBy = actorID
	cfg.CreatedAt = s.now()
	return cfg, nil
}

// Runtime kinds: a user-connected machine with its own installed tool, the platform-provided Pi
// host, or the Pi bundled with the desktop app running on its owner's computer. The latter two
// take their model endpoint from the workspace model service.
const (
	RuntimeKindMachine  = "machine"
	RuntimeKindOfficial = "official"
	RuntimeKindLocal    = "local"
)

// rowQuerier is the read surface shared by the pool and a transaction.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// legacyDesktopPi reports whether a desktop Daemon that has not reported a separate bundled
// catalog still offers the app's Pi as a machine tool.
func legacyDesktopPi(kind string, hasBundledCatalog bool, tool string) bool {
	return kind == "desktop" && !hasBundledCatalog && tool == "pi"
}

// officialThinkingLevels are the levels the bundled Pi accepts; a model without reasoning only
// takes "off".
var officialThinkingLevels = map[string]bool{
	"off": true, "minimal": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true,
}

// officialMachine returns the platform host machine of a workspace.
func (s *Service) officialMachine(ctx context.Context, tx pgx.Tx, workspaceID string) (string, error) {
	var machineID string
	var revokedAt *time.Time
	err := tx.QueryRow(ctx, `
		SELECT id::text, revoked_at FROM machines WHERE workspace_id = $1 AND kind = 'official'`,
		workspaceID).Scan(&machineID, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", unsupportedConfig("runtime_kind", "official_runtime_unavailable", "model",
			"官方运行时未就绪", nil)
	}
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if revokedAt != nil {
		return "", unsupportedConfig("runtime_kind", "official_runtime_unavailable", "model",
			"官方运行时已解绑", nil)
	}
	return machineID, nil
}

// reportedTool reads the tool state the given machine last reported.
func reportedTool(ctx context.Context, tx pgx.Tx, workspaceID, machineID, name string) (machine.Tool, bool, error) {
	var toolsJSON []byte
	if err := tx.QueryRow(ctx, `
		SELECT tools FROM machines WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID,
	).Scan(&toolsJSON); err != nil {
		return machine.Tool{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	var items []machine.Tool
	if len(toolsJSON) > 0 {
		if err := json.Unmarshal(toolsJSON, &items); err != nil {
			return machine.Tool{}, false, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_tools"})
		}
	}
	item, ok := findTool(items, name)
	return item, ok && item.Installed, nil
}

// adoptOfficialModel resolves the model and thinking level for a bundled-Pi Agent (official or
// local) from the workspace model service, so the saved config names a model that endpoint
// actually offers.
func (s *Service) adoptOfficialModel(ctx context.Context, workspaceID string, cfg *storedConfig, fastMode bool) error {
	if s.models == nil {
		return unsupportedConfig("runtime_kind", "official_runtime_unavailable", "model",
			"官方运行时未就绪", nil)
	}
	service, err := s.models.Get(ctx, workspaceID)
	if err != nil {
		return err
	}
	if !service.APIKeyConfigured || len(service.Models) == 0 {
		return unsupportedConfig("model", "model_service_unconfigured", "model",
			"工作空间还没有配置模型服务", nil)
	}
	model := cfg.Model
	if model == "" {
		model = service.DefaultModel
	}
	selected, ok := findModel(service.Models, model)
	if !ok || model == "" {
		return unsupportedConfig("model", "model_not_in_service", "model",
			"该模型不在工作空间模型服务中", map[string]any{"model": model})
	}
	if fastMode {
		return unsupportedConfig("fast_mode", "official_runtime_no_fast_mode", "model",
			"官方运行时不支持快速模式", nil)
	}
	level := strings.TrimSpace(cfg.ThinkingLevel)
	if level != "" {
		allowed := officialThinkingLevels
		if len(selected.ThinkingLevels) > 0 {
			// The endpoint declared its levels: only those are valid, and switching thinking off
			// is always possible.
			allowed = map[string]bool{"off": true}
			for _, item := range selected.ThinkingLevels {
				allowed[item] = true
			}
		}
		if !allowed[level] {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "thinking_level"})
		}
		if level != "off" && !selected.Reasoning {
			return unsupportedConfig("thinking_level", "model_not_reasoning", "model",
				"该模型未声明支持思考等级", map[string]any{"model": selected.ID})
		}
	}
	cfg.Model = model
	cfg.ThinkingLevel = level
	cfg.FastMode = false
	return nil
}

func findModel(models []modelcfg.Model, id string) (modelcfg.Model, bool) {
	for _, item := range models {
		if item.ID == id {
			return item, true
		}
	}
	return modelcfg.Model{}, false
}

func validateWorkDir(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	if utf8.RuneCountInString(value) > 512 || strings.HasPrefix(value, "/") || strings.ContainsRune(value, 0) {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "work_dir"})
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == ".." {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "work_dir", "reason": "path_traversal",
			})
		}
	}
	return nil
}

// Cap on runtime skill toggles: matches the machine-reported limit to keep agent configs small.
const maxRuntimeSkillToggles = 100

// normalizeRuntimeSkills validates and normalizes an agent's runtime skill toggles.
//
// Only entries for the tool this agent uses are accepted: toggles do not apply across tools, and
// mixing in others would make the UI disagree with reality.
func normalizeRuntimeSkills(items []RuntimeSkillToggle, tool string) ([]RuntimeSkillToggle, error) {
	if len(items) > maxRuntimeSkillToggles {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills"})
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]RuntimeSkillToggle, 0, len(items))
	for _, item := range items {
		entryTool := strings.TrimSpace(item.Tool)
		if entryTool != tool {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.tool"})
		}
		name := strings.TrimSpace(item.Name)
		if name == "" || utf8.RuneCountInString(name) > 80 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.name"})
		}
		skillPath := strings.TrimSpace(item.Path)
		if skillPath == "" || utf8.RuneCountInString(skillPath) > 512 || strings.ContainsRune(skillPath, 0) {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.path"})
		}
		if _, ok := seen[skillPath]; ok {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills"})
		}
		seen[skillPath] = struct{}{}
		out = append(out, RuntimeSkillToggle{Tool: entryTool, Name: name, Path: skillPath, Enabled: item.Enabled})
	}
	return out, nil
}

// normalizeLaunchArgs validates custom launch args: each item is kept verbatim (no splitting, no
// trimming inner whitespace), and only values that would lose meaning or fail to reach the child
// process are rejected. The executor does no re-parsing and never goes through a shell.
func normalizeLaunchArgs(items []string) ([]string, error) {
	if len(items) > maxLaunchArgs {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "launch_args", "reason": "too_many", "max": maxLaunchArgs,
		})
	}
	out := make([]string, 0, len(items))
	total := 0
	for _, item := range items {
		if item == "" {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "launch_args", "reason": "empty_argument",
			})
		}
		if utf8.RuneCountInString(item) > maxLaunchArgRunes {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "launch_args", "reason": "argument_too_long", "max": maxLaunchArgRunes,
			})
		}
		// NUL and newlines cannot be passed verbatim as a single argv item; reject rather than silently drop.
		if strings.ContainsAny(item, "\x00\r\n") {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "launch_args", "reason": "invalid_character",
			})
		}
		total += utf8.RuneCountInString(item)
		if total > maxLaunchArgsRunes {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "launch_args", "reason": "too_long", "max": maxLaunchArgsRunes,
			})
		}
		out = append(out, item)
	}
	return out, nil
}

func normalizePermissionPoints(points []string) ([]string, error) {
	seen := make(map[string]struct{}, len(points))
	out := make([]string, 0, len(points))
	for _, raw := range points {
		point := v1.PermissionPoint(strings.TrimSpace(raw))
		if point == "" {
			continue
		}
		if _, ok := v1.PermissionSpecFor(point); !ok {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "permission_points", "reason": "unknown_permission_point", "point": string(point),
			})
		}
		if _, ok := seen[string(point)]; ok {
			continue
		}
		seen[string(point)] = struct{}{}
		out = append(out, string(point))
	}
	return out, nil
}

func (s *Service) isDesktopPiPool(ctx context.Context, tx pgx.Tx, workspaceID string, pool RuntimePool) (bool, error) {
	var machineIDs []string
	for _, slot := range pool.Slots {
		if !slot.Enabled {
			continue
		}
		if slot.RuntimeKind == RuntimeKindLocal {
			return true, nil
		}
		if slot.RuntimeKind == RuntimeKindMachine && slot.Tool == "pi" && slot.MachineID != "" {
			machineIDs = append(machineIDs, slot.MachineID)
		}
	}
	if len(machineIDs) == 0 {
		return false, nil
	}
	var count int
	err := tx.QueryRow(ctx, `
		SELECT count(*) FROM machines
		WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND kind = 'desktop' AND revoked_at IS NULL`,
		workspaceID, machineIDs).Scan(&count)
	if err != nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return count > 0, nil
}

func toolHasCapability(tool machine.Tool, capability string) bool {
	for _, item := range tool.Capabilities {
		if item.Name == capability {
			return item.Status == "supported"
		}
	}
	return false
}

func (s *Service) normalizeSkills(ctx context.Context, tx pgx.Tx, workspaceID string, ids, followLatestIDs []string) ([]skillBinding, error) {
	unique := uniqueStrings(ids)
	if len(unique) == 0 {
		return []skillBinding{}, nil
	}
	followSet := make(map[string]bool, len(followLatestIDs))
	for _, id := range followLatestIDs {
		followSet[strings.TrimSpace(id)] = true
	}
	refs, err := s.skills.Refs(ctx, workspaceID, unique)
	if err != nil {
		return nil, err
	}
	out := make([]skillBinding, 0, len(unique))
	for _, id := range unique {
		if _, err := uuid.Parse(id); err != nil {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "skills", "reason": "skill_unavailable", "skill_id": id,
			})
		}
		ref, ok := refs[id]
		if !ok {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "skills", "reason": "skill_unavailable", "skill_id": id,
			})
		}
		if ref.Deleted {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "skills", "reason": "skill_deleted", "skill_id": id,
			})
		}
		out = append(out, skillBinding{ID: ref.ID, Version: ref.Version, FollowLatest: followSet[ref.ID]})
	}
	return out, nil
}

func (s *Service) normalizeMcpServers(ctx context.Context, tx pgx.Tx, workspaceID string, ids []string) ([]mcpBinding, error) {
	unique := uniqueStrings(ids)
	if len(unique) == 0 {
		return []mcpBinding{}, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT id, kind, deleted_at IS NOT NULL FROM connections
		WHERE workspace_id = $1 AND id = ANY($2::uuid[])`, workspaceID, unique)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	found := map[string]string{}
	deleted := map[string]bool{}
	for rows.Next() {
		var id, kind string
		var isDeleted bool
		if err := rows.Scan(&id, &kind, &isDeleted); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		found[id] = kind
		deleted[id] = isDeleted
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	out := make([]mcpBinding, 0, len(unique))
	for _, id := range unique {
		if _, err := uuid.Parse(id); err != nil {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "mcp_servers", "reason": "connection_unavailable", "connection_id": id,
			})
		}
		kind, ok := found[id]
		if !ok {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "mcp_servers", "reason": "connection_unavailable", "connection_id": id,
			})
		}
		if deleted[id] {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "mcp_servers", "reason": "connection_deleted", "connection_id": id,
			})
		}
		if kind != "mcp" {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "mcp_servers", "reason": "connection_kind_mismatch", "connection_id": id,
			})
		}
		out = append(out, mcpBinding{ConnectionID: id})
	}
	return out, nil
}

// normalizeVariables handles keep/set/clear and writes sensitive values to secrets (ciphertext only).
func (s *Service) normalizeVariables(ctx context.Context, tx pgx.Tx, workspaceID, agentID, actorID string,
	in []VariableWrite, previous []variableEntry) ([]variableEntry, error) {

	if len(in) > maxVariables {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "variables", "reason": "too_many"})
	}
	prevByKey := make(map[string]variableEntry, len(previous))
	for _, entry := range previous {
		prevByKey[entry.Key] = entry
	}
	seen := map[string]struct{}{}
	out := make([]variableEntry, 0, len(in))
	for _, item := range in {
		key := strings.TrimSpace(item.Key)
		if !variableKeyPattern.MatchString(key) {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "variables", "reason": "invalid_key", "key": key,
			})
		}
		if _, ok := seen[key]; ok {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "variables", "reason": "duplicate_key", "key": key,
			})
		}
		seen[key] = struct{}{}
		operation := strings.TrimSpace(item.Operation)
		if operation == "" {
			if strings.TrimSpace(item.Value) != "" {
				operation = "set"
			} else {
				operation = "keep"
			}
		}
		if operation != "keep" && operation != "set" && operation != "clear" && operation != "restore" {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "variables", "reason": "invalid_operation", "key": key,
			})
		}
		entry := variableEntry{Key: key, Secret: item.Secret}
		if operation == "restore" {
			// Restore-historical-config only: reference ciphertext from the snapshot; never treat the
			// current value as the historical one. An HTTP request carrying "restore" without a
			// server-filled ciphertext reference is always rejected.
			if !item.Secret || item.secretRef == "" {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "variables", "reason": "previous_value_required", "key": key,
				})
			}
			entry.SecretID = item.secretRef
			entry.Version = item.refVersion
			entry.HasValue = true
			out = append(out, entry)
			continue
		}
		prev, hadPrev := prevByKey[key]
		switch operation {
		case "keep":
			if !hadPrev || !prev.HasValue || prev.Secret != item.Secret {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "variables", "reason": "previous_value_required", "key": key,
				})
			}
			entry.Value = prev.Value
			entry.SecretID = prev.SecretID
			entry.Version = prev.Version
			entry.HasValue = prev.HasValue
		case "clear":
			entry.HasValue = false
			if hadPrev && prev.Secret && prev.SecretID != "" {
				entry.Version = prev.Version + 1
			}
		case "set":
			value := item.Value
			if strings.TrimSpace(value) == "" {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "variables", "reason": "value_required", "key": key,
				})
			}
			if utf8.RuneCountInString(value) > maxVariableValue {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "variables", "reason": "value_too_long", "key": key,
				})
			}
			if item.Secret {
				if s.vault == nil {
					return nil, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
				}
				if isMaskedValue(value) {
					return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
						"field": "variables", "reason": "masked_value", "key": key,
					})
				}
				version := 1
				if hadPrev && prev.Secret {
					version = prev.Version + 1
				}
				secretID, err := s.storeVariableSecret(ctx, tx, workspaceID, agentID, key, value, version, actorID)
				if err != nil {
					return nil, err
				}
				entry.SecretID = secretID
				entry.Version = version
				entry.HasValue = true
			} else {
				entry.Value = value
				entry.HasValue = true
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

// clearReplacedSecrets clears ciphertext for sensitive variables replaced or removed by this save.
func (s *Service) clearReplacedSecrets(ctx context.Context, tx pgx.Tx, workspaceID string,
	previous *storedConfig, next []variableEntry) error {
	if previous == nil {
		return nil
	}
	keep := map[string]struct{}{}
	for _, entry := range next {
		if entry.Secret && entry.SecretID != "" {
			keep[entry.SecretID] = struct{}{}
		}
	}
	drop := make([]string, 0)
	for _, entry := range previous.Variables {
		if entry.Secret && entry.SecretID != "" {
			if _, ok := keep[entry.SecretID]; !ok {
				drop = append(drop, entry.SecretID)
			}
		}
	}
	if len(drop) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx,
		`UPDATE secrets SET cleared_at = now(), updated_at = now()
		 WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND cleared_at IS NULL`,
		workspaceID, drop); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

func (s *Service) storeVariableSecret(ctx context.Context, tx pgx.Tx, workspaceID, agentID, key, value string,
	version int, actorID string) (string, error) {
	ciphertext, err := s.vault.Seal([]byte(value))
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "secret_encryption_failed"})
	}
	var id string
	if err := tx.QueryRow(ctx, `
		INSERT INTO secrets (workspace_id, purpose, key_hint, ciphertext, key_version, secret_version)
		VALUES ($1, 'agent_variable', $2, $3, $4, $5) RETURNING id`,
		workspaceID, "agent:"+agentID+":"+key, ciphertext, s.vault.Version(), version).Scan(&id); err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	return id, nil
}

func (s *Service) machineTools(ctx context.Context, tx pgx.Tx, workspaceID, machineID string) ([]machine.Tool, error) {
	var toolsJSON []byte
	var revokedAt *time.Time
	// The platform host resolves its own tool and model configuration and must not be reachable as
	// a plain machine choice; a Daemon the user connected and the one the desktop app carries are
	// both real machines for an Agent.
	err := tx.QueryRow(ctx, `
		SELECT tools, revoked_at FROM machines WHERE workspace_id = $1 AND id = $2 AND kind <> 'official'`,
		workspaceID, machineID).Scan(&toolsJSON, &revokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "machine_id", "reason": "machine_not_registered",
			})
		}
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if revokedAt != nil {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "machine_id", "reason": "machine_revoked",
		})
	}
	var tools []machine.Tool
	if len(toolsJSON) > 0 {
		if err := json.Unmarshal(toolsJSON, &tools); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_tools"})
		}
	}
	return tools, nil
}

func findTool(tools []machine.Tool, name string) (machine.Tool, bool) {
	for _, tool := range tools {
		if tool.Tool == name {
			return tool, true
		}
	}
	return machine.Tool{}, false
}

// requireCapability rejects config combinations the tool does not support and gives an actionable
// reason. Missing capability entries are treated as unsupported.
// validateModelOptions validates thinking level and fast mode against the machine-reported model catalog.
//
// The rules match the capability matrix: no evidence means unsupported. If the catalog lacks the
// model, its thinking level cannot be confirmed and fast mode is not allowed; choosing the default
// model (empty model) accepts neither option, avoiding "set but ignored".
func validateModelOptions(tool machine.Tool, model, thinkingLevel string, fastMode bool) error {
	if thinkingLevel == "" && !fastMode {
		return nil
	}
	if model == "" {
		return unsupportedConfig("thinking_level", "model_required", "model_select",
			"先选择具体模型，再设置思考等级或快速模式", map[string]any{"tool": tool.Tool})
	}
	var option *machine.ModelOption
	for index := range tool.Models {
		if tool.Models[index].ID == model {
			option = &tool.Models[index]
			break
		}
	}
	if option == nil {
		return unsupportedConfig("thinking_level", "model_not_reported", "model_select",
			"机器没有上报该模型的思考等级，不能确认支持", map[string]any{"model": model, "tool": tool.Tool})
	}
	if thinkingLevel != "" {
		supported := false
		for _, level := range option.ThinkingLevels {
			if level == thinkingLevel {
				supported = true
				break
			}
		}
		if !supported {
			return unsupportedConfig("thinking_level", "thinking_level_unsupported", "model_select",
				"该模型不支持所选思考等级", map[string]any{
					"model": model, "thinking_level": thinkingLevel,
					"supported": option.ThinkingLevels,
				})
		}
	}
	if fastMode && option.FastTier == "" {
		return unsupportedConfig("fast_mode", "fast_mode_unsupported", "model_select",
			"该模型没有更快的档位", map[string]any{"model": model})
	}
	return nil
}

func requireCapability(tool machine.Tool, capability, field string) error {
	for _, item := range tool.Capabilities {
		if item.Name != capability {
			continue
		}
		if item.Status == "supported" {
			return nil
		}
		return unsupportedConfig(field, "tool_capability_unsupported", capability,
			firstNonEmpty(item.Note, "所选工具不支持该配置"), map[string]any{
				"capability": capability, "status": item.Status, "tool": tool.Tool,
			})
	}
	return unsupportedConfig(field, "tool_capability_unsupported", capability,
		"该工具未上报此能力支持信息", map[string]any{"capability": capability, "status": "missing", "tool": tool.Tool})
}

func unsupportedConfig(field, reason, capability, detail string, extra map[string]any) error {
	details := map[string]any{"field": field, "reason": reason, "capability": capability, "detail": detail}
	for key, value := range extra {
		details[key] = value
	}
	return v1.NewAPIError(v1.ErrUnsupported, details)
}

func (s *Service) connectionRefs(ctx context.Context, workspaceID string, ids []string) (map[string]McpRef, error) {
	out := make(map[string]McpRef, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, endpoint, deleted_at IS NULL FROM connections
		WHERE workspace_id = $1 AND id = ANY($2::uuid[])`, workspaceID, ids)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	for rows.Next() {
		var ref McpRef
		var active bool
		if err := rows.Scan(&ref.ConnectionID, &ref.Name, &ref.Endpoint, &active); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		ref.Available = active
		out[ref.ConnectionID] = ref
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

type machineRef struct {
	State        string
	OwnerID      string
	Tools        []machine.Tool
	BundledTools []machine.Tool
}

func (s *Service) machineRefs(ctx context.Context, workspaceID string) (map[string]machineRef, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, last_seen_at, coalesce(owner_user_id::text, ''), tools, bundled_tools, revoked_at
		FROM machines WHERE workspace_id = $1`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := map[string]machineRef{}
	now := s.now()
	for rows.Next() {
		var id, ownerID string
		var lastSeen *time.Time
		var toolsJSON, bundledJSON []byte
		var revokedAt *time.Time
		if err := rows.Scan(&id, &lastSeen, &ownerID, &toolsJSON, &bundledJSON, &revokedAt); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		// Online state comes from the last heartbeat, not the last self-reported value: a machine
		// that stopped reporting must not keep an Agent looking ready.
		ref := machineRef{State: machineOnlineState(lastSeen, now, s.opts.OfflineAfter), OwnerID: ownerID}
		if revokedAt != nil {
			ref.State = "revoked"
		}
		if len(toolsJSON) > 0 {
			if err := json.Unmarshal(toolsJSON, &ref.Tools); err != nil {
				return nil, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		if len(bundledJSON) > 0 {
			if err := json.Unmarshal(bundledJSON, &ref.BundledTools); err != nil {
				return nil, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		out[id] = ref
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// machineOnlineState derives the runtime-facing state of a machine from its last heartbeat.
func machineOnlineState(lastSeen *time.Time, now time.Time, offlineAfter time.Duration) string {
	if lastSeen == nil {
		return "unknown"
	}
	if now.Sub(*lastSeen) > offlineAfter {
		return "offline"
	}
	return "online"
}

func (s *Service) render(row agentRow, cfg storedConfig, skillRefs map[string]skill.Ref,
	connectionRefs map[string]McpRef, machines map[string]machineRef,
	quotas map[string]map[string]v1.ToolQuota, slotStates map[string]map[string]slotHealth,
	access agentAccess, service modelcfg.View) Agent {

	pool := hydratePool(row.ID, row.CreatedBy, cfg.effectivePool(), machines, quotas, slotStates, service, s.now())
	primary := pool.primarySlot()
	item := Agent{
		ID:                        row.ID,
		Name:                      row.Name,
		Description:               row.Description,
		Visibility:                row.Visibility,
		Public:                    row.Visibility == "public",
		Enabled:                   row.Enabled,
		ConfigVersion:             row.ConfigVersion,
		RuntimeKind:               cfg.RuntimeKind,
		Tool:                      row.Tool,
		Model:                     cfg.Model,
		ThinkingLevel:             cfg.ThinkingLevel,
		FastMode:                  cfg.FastMode,
		LaunchArgs:                cfg.LaunchArgs,
		RuntimePool:               pool,
		RolePrompt:                cfg.RolePrompt,
		WorkDir:                   cfg.WorkDir,
		MyPermissionPoints:        access.points,
		GrantablePermissionPoints: access.grantable,
		CanUse:                    access.canUse,
		Skills:                    make([]SkillRef, 0, len(cfg.Skills)),
		RuntimeSkills:             make([]RuntimeSkillToggle, 0, len(cfg.RuntimeSkills)),
		McpServers:                make([]McpRef, 0, len(cfg.McpServers)),
		Variables:                 make([]VariableRef, 0, len(cfg.Variables)),
		Avatar:                    row.Avatar,
		CreatedBy:                 row.CreatedBy,
		CreatedAt:                 row.CreatedAt,
		UpdatedAt:                 row.UpdatedAt,
		ArchivedAt:                row.ArchivedAt,
	}
	if row.MachineID != nil {
		item.MachineID = *row.MachineID
	}
	if item.LaunchArgs == nil {
		item.LaunchArgs = []string{}
	}
	item.RuntimeSkills = append(item.RuntimeSkills, cfg.RuntimeSkills...)
	for _, binding := range cfg.Skills {
		ref := SkillRef{ID: binding.ID, Version: binding.Version, FollowLatest: binding.FollowLatest}
		if resolved, ok := skillRefs[binding.ID]; ok {
			ref.Name = resolved.Name
			ref.LatestVersion = resolved.Version
			ref.Available = !resolved.Deleted
			if binding.FollowLatest && !resolved.Deleted {
				ref.Version = resolved.Version
			}
		}
		item.Skills = append(item.Skills, ref)
	}
	for _, binding := range cfg.McpServers {
		ref := McpRef{ConnectionID: binding.ConnectionID}
		if resolved, ok := connectionRefs[binding.ConnectionID]; ok {
			ref.Name = resolved.Name
			ref.Endpoint = resolved.Endpoint
			ref.Available = resolved.Available
		}
		item.McpServers = append(item.McpServers, ref)
	}
	for _, entry := range cfg.Variables {
		item.Variables = append(item.Variables, VariableRef{
			Key: entry.Key, Secret: entry.Secret, Configured: entry.HasValue, Version: entry.Version,
		})
	}
	if primary.Runtime != nil {
		item.Runtime = primary.Runtime
	}
	if primary.ModelService != nil {
		item.ModelService = primary.ModelService
	}
	if item.Runtime == nil && cfg.RuntimeKind == RuntimeKindLocal {
		targetID := ""
		if row.MachineID != nil {
			targetID = *row.MachineID
		}
		machineID, found := resolveLocalMachine(machines, row.CreatedBy, targetID)
		item.Runtime, item.ModelService = localRuntimeSummary(machineID, found, cfg.Model, machines, service)
	} else if item.Runtime == nil && row.MachineID != nil {
		if cfg.RuntimeKind == RuntimeKindOfficial {
			item.Runtime, item.ModelService = officialRuntimeSummary(*row.MachineID, cfg.Model, machines, service)
		} else {
			item.Runtime = runtimeSummary(*row.MachineID, row.Tool, machines)
		}
	}
	return item
}

// modelServiceView reads the workspace model endpoint; an unreadable configuration degrades to
// "not configured" so the agent list keeps working and the blocker stays visible.
func (s *Service) modelServiceView(ctx context.Context, workspaceID string) modelcfg.View {
	if s.models == nil {
		return modelcfg.View{Models: []modelcfg.Model{}}
	}
	view, err := s.models.Get(ctx, workspaceID)
	if err != nil {
		return modelcfg.View{Models: []modelcfg.Model{}}
	}
	return view
}

// officialRuntimeSummary describes the platform host plus the workspace model endpoint. It reuses
// the machine-reported facts so the UI explains an unusable official Agent the same way it
// explains an unusable machine.
func officialRuntimeSummary(machineID, cfgModel string, machines map[string]machineRef, service modelcfg.View) (*RuntimeSummary, *ModelServiceSummary) {
	summary := runtimeSummary(machineID, "pi", machines)
	model, blockers := modelServiceSummary(service, cfgModel)
	summary.Blockers = append(summary.Blockers, blockers...)
	if summary.MachineState != "online" && summary.MachineState != "missing" {
		summary.Blockers = append(summary.Blockers, RuntimeBlocker{
			Field: "runtime_kind", Reason: "official_runtime_offline", Detail: "官方运行时未在线",
		})
	}
	return summary, model
}

// localRuntimeSummary describes the desktop machine owned by the Agent's creator. A missing device
// is not an error: the Agent stays configured and the panel explains how to turn the runtime on.
//
// Device state comes before the tool matrix: a device that is not online has no current report, so
// its device blocker is the only cause worth showing and a missing report must not read as "the
// tool is not installed".
func localRuntimeSummary(machineID string, found bool, cfgModel string, machines map[string]machineRef, service modelcfg.View) (*RuntimeSummary, *ModelServiceSummary) {
	model, modelBlockers := modelServiceSummary(service, cfgModel)
	if !found {
		return &RuntimeSummary{
			MachineState: "missing",
			Capabilities: []machine.Capability{},
			Blockers: append([]RuntimeBlocker{{
				Field: "runtime_kind", Reason: "local_runtime_unavailable",
				Detail: "本机还没有启用本地运行时",
			}}, modelBlockers...),
		}, model
	}
	summary := toolRuntimeSummary(machines[machineID], "pi", bundledRuntimeTools(machines[machineID]))
	if summary.MachineState == "online" {
		summary.Blockers = append(summary.Blockers, modelBlockers...)
		return summary, model
	}
	summary.Blockers = append([]RuntimeBlocker{{
		Field: "runtime_kind", Reason: "local_runtime_offline", Detail: "本机未在线",
	}}, modelBlockers...)
	return summary, model
}

// resolveLocalMachine resolves either a specifically bound desktop machine or, for legacy
// unassigned agents, the user's active desktop machine.
func resolveLocalMachine(machines map[string]machineRef, userID, machineID string) (string, bool) {
	if machineID != "" {
		ref, ok := machines[machineID]
		if !ok || ref.OwnerID != userID || ref.State == "revoked" {
			return "", false
		}
		return machineID, true
	}
	return localMachineOf(machines, userID)
}

// localMachineOf returns the active desktop machine owned by the user, preferring online devices
// in deterministic order when multiple desktop devices exist.
func localMachineOf(machines map[string]machineRef, userID string) (string, bool) {
	candidates := make([]string, 0, 2)
	for id, ref := range machines {
		if ref.OwnerID == userID && ref.State != "revoked" {
			candidates = append(candidates, id)
		}
	}
	if len(candidates) == 0 {
		return "", false
	}
	sort.Slice(candidates, func(i, j int) bool {
		leftOnline := machines[candidates[i]].State == "online"
		rightOnline := machines[candidates[j]].State == "online"
		if leftOnline != rightOnline {
			return leftOnline
		}
		return candidates[i] < candidates[j]
	})
	return candidates[0], true
}

func modelServiceSummary(service modelcfg.View, cfgModel string) (*ModelServiceSummary, []RuntimeBlocker) {
	model := &ModelServiceSummary{
		Configured:   service.APIKeyConfigured && len(service.Models) > 0,
		API:          service.API,
		Models:       len(service.Models),
		DefaultModel: service.DefaultModel,
	}
	var blockers []RuntimeBlocker
	if !model.Configured {
		blockers = append(blockers, RuntimeBlocker{
			Field: "model", Reason: "model_service_unconfigured", Detail: "工作空间还没有配置模型服务",
		})
	}
	if cfgModel != "" {
		if _, ok := findModel(service.Models, cfgModel); !ok {
			blockers = append(blockers, RuntimeBlocker{
				Field: "model", Reason: "model_unavailable", Detail: "所选模型不在工作空间模型服务中",
			})
		}
	}
	return model, blockers
}

func runtimeSummary(machineID, toolName string, machines map[string]machineRef) *RuntimeSummary {
	entry, ok := machines[machineID]
	if !ok {
		return &RuntimeSummary{
			MachineState: "missing",
			Capabilities: []machine.Capability{},
			Blockers: []RuntimeBlocker{{
				Field: "machine_id", Reason: "machine_not_registered", Detail: "机器已不在本空间登记",
			}},
		}
	}
	return toolRuntimeSummary(entry, toolName, entry.Tools)
}

// bundledRuntimeTools lists what the host ships for its local runtime. Daemons that predate the
// separate catalog report the app's Pi as a machine tool, so that report is used instead.
func bundledRuntimeTools(entry machineRef) []machine.Tool {
	if len(entry.BundledTools) == 0 {
		return entry.Tools
	}
	return entry.BundledTools
}

func toolRuntimeSummary(entry machineRef, toolName string, tools []machine.Tool) *RuntimeSummary {
	summary := &RuntimeSummary{
		MachineState: entry.State,
		Capabilities: []machine.Capability{},
		Blockers:     []RuntimeBlocker{},
	}
	if entry.State == "revoked" {
		summary.Blockers = append(summary.Blockers, RuntimeBlocker{
			Field: "machine_id", Reason: "machine_revoked", Detail: "机器已解绑，需重新接入后才能执行",
		})
	}
	for _, tool := range tools {
		if tool.Tool == toolName {
			copyTool := tool
			summary.Tool = &copyTool
			summary.Capabilities = append(summary.Capabilities, tool.Capabilities...)
			if !tool.Installed {
				summary.Blockers = append(summary.Blockers, RuntimeBlocker{
					Field: "tool", Reason: "tool_not_installed",
					Detail: firstNonEmpty(tool.Reason, "机器未检测到该工具"),
				})
			} else if tool.VersionSupported != nil && !*tool.VersionSupported {
				summary.Blockers = append(summary.Blockers, RuntimeBlocker{
					Field: "tool", Reason: "tool_version_unsupported",
					Detail: firstNonEmpty(tool.Reason, "工具版本低于支持下限"),
				})
			}
			break
		}
	}
	if summary.Tool == nil {
		summary.Blockers = append(summary.Blockers, RuntimeBlocker{
			Field: "tool", Reason: "tool_not_installed", Detail: "机器未上报该工具的核验结果",
		})
	}
	return summary
}

func loadConfigTx(ctx context.Context, tx pgx.Tx, agentID string, version int) (storedConfig, error) {
	cfg, err := scanConfig(tx.QueryRow(ctx, `
		SELECT `+configColumns+`
		FROM agent_config_versions WHERE agent_id = $1 AND version = $2`, agentID, version))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return storedConfig{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "config_version_missing"})
		}
		return storedConfig{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return cfg, nil
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, value := range in {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func isMaskedValue(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	for _, r := range trimmed {
		if r != '•' && r != '*' && r != '·' && r != '.' {
			return false
		}
	}
	return true
}
