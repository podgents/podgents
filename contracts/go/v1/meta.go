package v1

// InstanceMeta is the response of GET /api/v1/meta: instance info readable before login.
//
// Contract points:
//   - Login methods and capability switches are expressed via features; the UI must not assume a feature exists;
//   - limits are the real release parameters (retry, heartbeat, retention, sampling, replay); acceptance records must cite actual values;
//   - Hosted and self-hosted fields are identical; only instance_mode differs.
//
// The server must build responses with this type (not hand-written maps) and generate JSON Schema / TypeScript from it,
// so the same Meta is not written twice on frontend and backend.
type InstanceMeta struct {
	// Version is the running control-plane build version; every artifact shares the repository version.
	Version       string `json:"version"`
	Product       string `json:"product" jsonschema:"enum=podgents"`
	APIVersion    string `json:"api_version" jsonschema:"enum=v1"`
	SchemaVersion string `json:"schema_version" jsonschema:"enum=v1"`
	InstanceMode  string `json:"instance_mode" jsonschema:"enum=hosted,enum=self_hosted"`
	// PublicURL is the instance's external address, provided by config when self-hosted.
	PublicURL     string   `json:"public_url,omitempty"`
	Locales       []string `json:"locales"`
	DefaultLocale string   `json:"default_locale" jsonschema:"enum=zh-CN,enum=en"`
	// DesktopDownloadURL is the operator-provided page or file for downloading the desktop client.
	// The control plane does not serve desktop updates; a packaged client checks and installs them itself.
	DesktopDownloadURL string `json:"desktop_download_url,omitempty"`
	// DesktopVersion is the desktop app version this instance ships, taken from the release versions
	// pinned in the repository. A client that cannot update itself in place compares against it to
	// tell whether a newer build exists.
	DesktopVersion string `json:"desktop_version,omitempty"`
	// ICPNumber is the operator-configured ICP filing number displayed in the website footer.
	ICPNumber string `json:"icp_number,omitempty"`
	// ICPURL is the optional filing lookup URL linked from the ICP number in the website footer.
	ICPURL string `json:"icp_url,omitempty"`
	// Features holds login methods and instance capability switches, keyed by stable identifiers (e.g. password_login / github_login).
	Features map[string]bool `json:"features"`
	// VirtualDesktop advertises the recommended OCI image and selectable tags for virtual desktops.
	VirtualDesktop *MetaVirtualDesktop `json:"virtual_desktop,omitempty"`
	Support        MetaSupport         `json:"support"`
	Limits         MetaLimits          `json:"limits"`
}

// MetaVirtualDesktop describes the recommended virtual desktop OCI image and known selectable tags.
type MetaVirtualDesktop struct {
	Repository       string   `json:"repository"`
	RecommendedTag   string   `json:"recommended_tag"`
	RecommendedImage string   `json:"recommended_image"`
	AvailableTags    []string `json:"available_tags,omitempty"`
}

// MetaSupport is the minimum client versions declared in the support matrix.
type MetaSupport struct {
	MinDaemonVersion     string `json:"min_daemon_version"`
	MinWebVersion        string `json:"min_web_version"`
	MinKubernetesVersion string `json:"min_kubernetes_version"`
}

// MetaLimits holds release parameters. Units are encoded in key names so consumers need not guess.
type MetaLimits struct {
	RunRetryMaxAttempts          int   `json:"run_retry_max_attempts"`
	RunHeartbeatTimeoutSeconds   int   `json:"run_heartbeat_timeout_seconds"`
	ResultSubmitWindowHours      int   `json:"result_submit_window_hours"`
	LogRetentionDays             int   `json:"log_retention_days"`
	MetricsSampleIntervalSeconds int   `json:"metrics_sample_interval_seconds"`
	EventReplayMax               int   `json:"event_replay_max"`
	MaxUploadBytes               int64 `json:"max_upload_bytes"`
	// EventStreamHeartbeatSeconds is the interval in whole seconds between SSE heartbeat frames.
	// This is the effective interval: unset or <= 0 falls back to 20 seconds; meta and event stream share the same calculation.
	EventStreamHeartbeatSeconds int `json:"event_stream_heartbeat_seconds"`
	// RunContextBudgetTokens is the token estimate budget for one run's assembled context;
	// history is trimmed to the budget with the omitted range disclosed, and the UI reports "trimmed" using the actual value.
	RunContextBudgetTokens int `json:"run_context_budget_tokens"`
}
