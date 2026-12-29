// Package agent implements agent configuration, extensions (skills/MCP/runtime variables), and
// usage eligibility.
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
//   - Personal grants are not versioned and are evaluated live against the latest row:
//     revocation takes effect immediately for subsequent tool requests.
//
// Secrets:
//   - Sensitive runtime variable values and MCP connection secrets are stored only as ciphertext
//     references in secrets; responses and config snapshots keep only the reference and a
//     "configured" marker. Plaintext is decrypted only inside PrepareExecution and is never
//     written to logs or events.
package agent

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/vault"
)

// RequestMeta carries request identifiers for auditing (shared with the identity module).
type RequestMeta = identity.RequestMeta

// Runtime kinds identify where an agent executes: a user-connected machine with its own installed
// tool, the platform-provided Pi host, or the Pi bundled with the desktop app on its owner's computer.
const (
	RuntimeKindMachine  = "machine"
	RuntimeKindOfficial = "official"
	RuntimeKindLocal    = "local"

	KindStandard    = "standard"
	KindDirectModel = "direct_model"
)

// Agent is the externally visible agent configuration. Sensitive variables expose only
// "configured" and version, never plaintext.
type Agent struct {
	ID                        string               `json:"id"`
	Name                      string               `json:"name"`
	Description               string               `json:"description"`
	Visibility                string               `json:"visibility"`
	Public                    bool                 `json:"public"`
	Enabled                   bool                 `json:"enabled"`
	ConfigVersion             int                  `json:"config_version"`
	RuntimeKind               string               `json:"runtime_kind"`
	MachineID                 string               `json:"machine_id"`
	Tool                      string               `json:"tool"`
	Model                     string               `json:"model"`
	ThinkingLevel             string               `json:"thinking_level"`
	FastMode                  bool                 `json:"fast_mode"`
	LaunchArgs                []string             `json:"launch_args"`
	RuntimePool               RuntimePool          `json:"runtime_pool"`
	RolePrompt                string               `json:"role_prompt"`
	WorkDir                   string               `json:"work_dir"`
	MyPermissionPoints        []string             `json:"my_permission_points"`
	GrantablePermissionPoints []string             `json:"grantable_permission_points"`
	CanUse                    bool                 `json:"can_use"`
	Skills                    []SkillRef           `json:"skills"`
	RuntimeSkills             []RuntimeSkillToggle `json:"runtime_skills"`
	McpServers                []McpRef             `json:"mcp_servers"`
	Variables                 []VariableRef        `json:"variables"`
	ModelService              *ModelServiceSummary `json:"model_service,omitempty"`
	Avatar                    string               `json:"avatar"`
	CreatedBy                 string               `json:"created_by"`
	CreatedAt                 time.Time            `json:"created_at"`
	UpdatedAt                 time.Time            `json:"updated_at"`
	ArchivedAt                *time.Time           `json:"archived_at,omitempty"`
	Runtime                   *RuntimeSummary      `json:"runtime,omitempty"`
	Bot                       *BotSummary          `json:"bot,omitempty"`
	Integrations              []IntegrationSummary `json:"integrations,omitempty"`
}

// IntegrationSummary is a lightweight projection of one agent integration embedded in agent responses.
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

// BotSummary is the lightweight Bot mode projection embedded in agent list and detail responses.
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

// RuntimeBlocker explains why the current configuration cannot execute safely.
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

// RuntimeSkillToggle is an agent's switch for a tool's built-in skills.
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
type VariableWrite struct {
	Key        string `json:"key"`
	Secret     bool   `json:"secret"`
	Operation  string `json:"operation"`
	Value      string `json:"value"`
	secretRef  string
	refVersion int
}

// Write is the input for creating or fully replacing an agent configuration.
type Write struct {
	Name               string               `json:"name"`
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
	Avatar             string               `json:"avatar"`
	Description        string               `json:"description"`
}

// Options are the service instance parameters.
type Options struct {
	ElevationTTL  time.Duration
	RunVisibility RunVisibility
	Logger        *slog.Logger
	OfflineAfter  time.Duration
}

// OfficialRuntime provisions the platform-provided execution host for a workspace.
type OfficialRuntime interface {
	Enabled() bool
	Ensure(ctx context.Context, workspaceID string) (string, error)
}

// ModelService reads the workspace model endpoint.
type ModelService interface {
	Get(ctx context.Context, workspaceID string) (modelcfg.View, error)
	Resolve(ctx context.Context, q sqlkit.Querier, workspaceID string) (modelcfg.Resolved, error)
}

// Service is the single entry point for agent configuration and one-time elevation.
type Service struct {
	pool         *pgxpool.Pool
	vault        *vault.Vault
	skills       *skill.Service
	pub          *events.Publisher
	opts         Options
	now          func() time.Time
	official     OfficialRuntime
	models       ModelService
	bots         BotSummaryLoader
	integrations IntegrationSummaryLoader
}

// New constructs the agent service. skills is the skill catalog; publisher may be nil.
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

// SetRunVisibility injects the run visibility check from the run module.
func (s *Service) SetRunVisibility(visibility RunVisibility) { s.opts.RunVisibility = visibility }

// SetOfficialRuntime injects the platform-provided execution host.
func (s *Service) SetOfficialRuntime(runtime OfficialRuntime) { s.official = runtime }

// SetModelService injects the workspace model endpoint source.
func (s *Service) SetModelService(models ModelService) { s.models = models }

// SetBotSummaryLoader injects batch Bot summary hydration for agent list and detail responses.
func (s *Service) SetBotSummaryLoader(loader BotSummaryLoader) { s.bots = loader }

// SetIntegrationSummaryLoader injects batch integration summary hydration for agent responses.
func (s *Service) SetIntegrationSummaryLoader(loader IntegrationSummaryLoader) {
	s.integrations = loader
}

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
	Kind          string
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

// withTx runs fn inside a transaction, preserving API errors and mapping begin/commit failures.
func (s *Service) withTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	ran := false
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		ran = true
		return fn(tx)
	})
	if err == nil {
		return nil
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return err
	}
	if ran {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return v1.NewAPIError(v1.ErrUnavailable, nil)
}
