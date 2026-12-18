package bot

import "time"

// FieldFilter checks one dotted JSON path with exact equality or case-insensitive substring match.
type FieldFilter struct {
	Path  string `json:"path"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

// WatcherFilter defines optional zero-token pre-filtering rules applied after a digest change.
type WatcherFilter struct {
	Keywords     []string      `json:"keywords,omitempty"`
	FieldFilters []FieldFilter `json:"field_filters,omitempty"`
}

// WatcherConfig holds optional kind-specific probe settings (never store secrets here).
type WatcherConfig struct {
	Method         string            `json:"method,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	CWD            string            `json:"cwd,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
}

// Watcher is a zero-token change detector bound to a Bot.
type Watcher struct {
	ID                 string        `json:"id"`
	WorkspaceID        string        `json:"workspace_id"`
	AgentID            string        `json:"agent_id"`
	Name               string        `json:"name"`
	Kind               string        `json:"kind"`
	Target             string        `json:"target"`
	Config             WatcherConfig `json:"config"`
	Filter             WatcherFilter `json:"filter"`
	Prompt             string        `json:"prompt"`
	SlotID             string        `json:"slot_id,omitempty"`
	IntervalMinutes    int           `json:"interval_minutes"`
	Enabled            bool          `json:"enabled"`
	LastDigest         string        `json:"last_digest,omitempty"`
	LastCheckedAt      *time.Time    `json:"last_checked_at,omitempty"`
	LastChangedAt      *time.Time    `json:"last_changed_at,omitempty"`
	LastError          string        `json:"last_error,omitempty"`
	NextCheckAt        *time.Time    `json:"next_check_at,omitempty"`
	SkipUnchangedCount int64         `json:"skip_unchanged_count"`
	SkipFilteredCount  int64         `json:"skip_filtered_count"`
	TriggerCount       int64         `json:"trigger_count"`
	CreatedByKind      string        `json:"created_by_kind,omitempty"`
	CreatedByID        string        `json:"created_by_id,omitempty"`
	OriginUserID       string        `json:"origin_user_id,omitempty"`
	Version            int           `json:"version"`
	CreatedAt          time.Time     `json:"created_at"`
	UpdatedAt          time.Time     `json:"updated_at"`
}

// WatcherCreateInput creates a new zero-token change watcher for a Bot.
type WatcherCreateInput struct {
	Name            string        `json:"name"`
	Kind            string        `json:"kind"`
	Target          string        `json:"target"`
	Config          WatcherConfig `json:"config,omitempty"`
	Filter          WatcherFilter `json:"filter,omitempty"`
	Prompt          string        `json:"prompt,omitempty"`
	SlotID          string        `json:"slot_id,omitempty"`
	IntervalMinutes int           `json:"interval_minutes,omitempty"`
	Enabled         *bool         `json:"enabled,omitempty"`
}

// WatcherUpdateInput partially updates an existing Bot watcher.
type WatcherUpdateInput struct {
	Name            *string        `json:"name,omitempty"`
	Target          *string        `json:"target,omitempty"`
	Config          *WatcherConfig `json:"config,omitempty"`
	Filter          *WatcherFilter `json:"filter,omitempty"`
	Prompt          *string        `json:"prompt,omitempty"`
	SlotID          *string        `json:"slot_id,omitempty"`
	IntervalMinutes *int           `json:"interval_minutes,omitempty"`
	Enabled         *bool          `json:"enabled,omitempty"`
	IfMatch         *int           `json:"-"`
}

// WatcherRunResult summarizes one synchronous HTTP check, queued daemon dispatch, or daemon report.
type WatcherRunResult struct {
	Status   string  `json:"status"`
	Changed  bool    `json:"changed"`
	Digest   string  `json:"digest,omitempty"`
	Diff     string  `json:"diff,omitempty"`
	Reason   string  `json:"reason,omitempty"`
	Error    string  `json:"error,omitempty"`
	WakeupID string  `json:"wakeup_id,omitempty"`
	Watcher  Watcher `json:"watcher"`
}

// DaemonWatcherTask describes a command or file watcher assigned to a Daemon for local probing.
type DaemonWatcherTask struct {
	ID             string        `json:"id"`
	AgentID        string        `json:"agent_id"`
	Name           string        `json:"name"`
	Kind           string        `json:"kind"`
	Target         string        `json:"target"`
	Config         WatcherConfig `json:"config"`
	LastDigest     string        `json:"last_digest,omitempty"`
	LastSnapshot   string        `json:"last_snapshot,omitempty"`
	MaxBytes       int           `json:"max_bytes"`
	TimeoutSeconds int           `json:"timeout_seconds"`
}

// DaemonWatcherClaim is returned by POST /api/v1/machines/bot-watchers/claim.
type DaemonWatcherClaim struct {
	Assigned bool               `json:"assigned"`
	Watcher  *DaemonWatcherTask `json:"watcher,omitempty"`
}

// DaemonWatcherReport carries the SHA-256 digest and bounded snapshot/diff from a Daemon probe.
type DaemonWatcherReport struct {
	Digest   string `json:"digest,omitempty"`
	Snapshot string `json:"snapshot,omitempty"`
	Diff     string `json:"diff,omitempty"`
	Bytes    int    `json:"bytes,omitempty"`
	Error    string `json:"error,omitempty"`
}

// Webhook is a signed inbound webhook endpoint bound to a Bot (secret material is never included).
type Webhook struct {
	ID                string        `json:"id"`
	WorkspaceID       string        `json:"workspace_id"`
	AgentID           string        `json:"agent_id"`
	Name              string        `json:"name"`
	IngestPath        string        `json:"ingest_path,omitempty"`
	WebhookURL        string        `json:"webhook_url,omitempty"`
	SecretVersion     int           `json:"secret_version"`
	EventTypes        []string      `json:"event_types"`
	Keywords          []string      `json:"keywords"`
	FieldFilters      []FieldFilter `json:"field_filters"`
	Prompt            string        `json:"prompt"`
	SlotID            string        `json:"slot_id,omitempty"`
	Enabled           bool          `json:"enabled"`
	LastReceivedAt    *time.Time    `json:"last_received_at,omitempty"`
	LastTriggeredAt   *time.Time    `json:"last_triggered_at,omitempty"`
	SkipFilteredCount int64         `json:"skip_filtered_count"`
	TriggerCount      int64         `json:"trigger_count"`
	CreatedByKind     string        `json:"created_by_kind,omitempty"`
	CreatedByID       string        `json:"created_by_id,omitempty"`
	OriginUserID      string        `json:"origin_user_id,omitempty"`
	Version           int           `json:"version"`
	CreatedAt         time.Time     `json:"created_at"`
	UpdatedAt         time.Time     `json:"updated_at"`
}

// WebhookWithSecret is returned only once on webhook creation or secret rotation.
type WebhookWithSecret struct {
	Webhook
	Secret string `json:"secret"`
}

// WebhookCreateInput creates a new signed inbound webhook for a Bot.
type WebhookCreateInput struct {
	Name         string        `json:"name"`
	EventTypes   []string      `json:"event_types,omitempty"`
	Keywords     []string      `json:"keywords,omitempty"`
	FieldFilters []FieldFilter `json:"field_filters,omitempty"`
	Prompt       string        `json:"prompt,omitempty"`
	SlotID       string        `json:"slot_id,omitempty"`
	Enabled      *bool         `json:"enabled,omitempty"`
}

// WebhookUpdateInput partially updates a Bot inbound webhook without altering its secret.
type WebhookUpdateInput struct {
	Name         *string        `json:"name,omitempty"`
	EventTypes   *[]string      `json:"event_types,omitempty"`
	Keywords     *[]string      `json:"keywords,omitempty"`
	FieldFilters *[]FieldFilter `json:"field_filters,omitempty"`
	Prompt       *string        `json:"prompt,omitempty"`
	SlotID       *string        `json:"slot_id,omitempty"`
	Enabled      *bool          `json:"enabled,omitempty"`
	IfMatch      *int           `json:"-"`
}

// WebhookTestInput optionally overrides the event type and payload of a synthetic test event.
type WebhookTestInput struct {
	EventType string `json:"event_type,omitempty"`
	Payload   any    `json:"payload,omitempty"`
}

// WebhookDeliveryResult reports the outcome of an inbound or test webhook delivery.
type WebhookDeliveryResult struct {
	Status            string `json:"status"`
	Reason            string `json:"reason,omitempty"`
	WakeupID          string `json:"wakeup_id,omitempty"`
	DeliveryID        string `json:"delivery_id,omitempty"`
	EventType         string `json:"event_type,omitempty"`
	SignatureVerified bool   `json:"signature_verified,omitempty"`
}

// Takeover is a non-blocking human-in-the-loop assistance request posted in a Bot's home topic.
type Takeover struct {
	ID               string     `json:"id"`
	WorkspaceID      string     `json:"workspace_id"`
	AgentID          string     `json:"agent_id"`
	TopicID          string     `json:"topic_id"`
	RunID            string     `json:"run_id,omitempty"`
	MessageID        string     `json:"message_id,omitempty"`
	Reason           string     `json:"reason"`
	TargetURL        string     `json:"target_url,omitempty"`
	SessionName      string     `json:"session_name"`
	Status           string     `json:"status"`
	ControllerUserID string     `json:"controller_user_id,omitempty"`
	ControllerName   string     `json:"controller_name,omitempty"`
	ResolvedByUserID string     `json:"resolved_by_user_id,omitempty"`
	ResolvedByName   string     `json:"resolved_by_name,omitempty"`
	Note             string     `json:"note,omitempty"`
	ResumeWakeupID   string     `json:"resume_wakeup_id,omitempty"`
	Provenance       string     `json:"-"`
	CreatedByKind    string     `json:"created_by_kind"`
	CreatedByID      string     `json:"created_by_id,omitempty"`
	OriginUserID     string     `json:"origin_user_id,omitempty"`
	Version          int        `json:"version"`
	ExpiresAt        time.Time  `json:"expires_at"`
	TakenOverAt      *time.Time `json:"taken_over_at,omitempty"`
	ResolvedAt       *time.Time `json:"resolved_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// TakeoverCreateInput creates a pending human takeover card in the active or specified topic.
type TakeoverCreateInput struct {
	Reason           string `json:"reason"`
	TargetURL        string `json:"target_url,omitempty"`
	SessionName      string `json:"session_name,omitempty"`
	TopicID          string `json:"topic_id,omitempty"`
	ExpiresInSeconds int    `json:"expires_in_seconds,omitempty"`
}

// TakeoverResolveInput carries an optional human note when completing, skipping, or cancelling a takeover.
type TakeoverResolveInput struct {
	Note string `json:"note,omitempty"`
}

// TakeoverFilter scopes takeover listing for a Bot or topic.
type TakeoverFilter struct {
	Status  string
	TopicID string
	Limit   int
}

// StageTarget describes an authorized remote browser/desktop relay target for a Bot or topic agent.
type StageTarget struct {
	WorkspaceID string `json:"workspace_id"`
	TopicID     string `json:"topic_id,omitempty"`
	TopicTitle  string `json:"topic_title,omitempty"`
	AgentID     string `json:"agent_id"`
	AgentName   string `json:"agent_name"`
	MachineID   string `json:"machine_id"`
	MachineName string `json:"machine_name"`
	SessionName string `json:"session_name"`
	TakeoverID  string `json:"takeover_id,omitempty"`
	UserID      string `json:"user_id"`
	UserName    string `json:"user_name"`
	IsManager   bool   `json:"is_manager"`
}
