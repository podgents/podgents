-- Consolidated baseline: the complete schema at the point the migration chain was squashed.
-- Migrations added after this point start at 0002 and only ever extend this file.
-- The final section pre-creates daily partitions for log_entries and metric_samples.

-- Extension

CREATE EXTENSION IF NOT EXISTS pg_trgm;
-- Tables

CREATE TABLE agent_action_records (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    run_id uuid,
    topic_id uuid,
    incident_id uuid,
    delegated_by uuid,
    permission_point text NOT NULL,
    http_method text NOT NULL,
    target_path text NOT NULL,
    object_kind text DEFAULT ''::text NOT NULL,
    object_id uuid,
    object_name text DEFAULT ''::text NOT NULL,
    action_label text DEFAULT ''::text NOT NULL,
    auth_mode text DEFAULT 'pregranted'::text NOT NULL,
    operation_id uuid,
    status_code integer DEFAULT 0 NOT NULL,
    outcome text DEFAULT 'succeeded'::text NOT NULL,
    request_summary jsonb DEFAULT '{}'::jsonb NOT NULL,
    response_summary jsonb DEFAULT '{}'::jsonb NOT NULL,
    duration_ms integer DEFAULT 0 NOT NULL,
    notified boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT agent_action_records_auth_mode_check CHECK ((auth_mode = ANY (ARRAY['pregranted'::text, 'elevated'::text]))),
    CONSTRAINT agent_action_records_object_kind_check CHECK ((object_kind = ANY (ARRAY[''::text, 'machine'::text, 'cluster'::text, 'environment'::text, 'app'::text, 'project'::text, 'alert'::text, 'other'::text]))),
    CONSTRAINT agent_action_records_outcome_check CHECK ((outcome = ANY (ARRAY['succeeded'::text, 'failed'::text, 'denied'::text, 'awaiting_approval'::text])))
);

CREATE TABLE agent_config_versions (
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    version integer NOT NULL,
    name text NOT NULL,
    visibility text NOT NULL,
    machine_id uuid,
    tool text NOT NULL,
    model text DEFAULT ''::text NOT NULL,
    role_prompt text DEFAULT ''::text NOT NULL,
    work_dir text DEFAULT ''::text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    skills jsonb DEFAULT '[]'::jsonb NOT NULL,
    mcp_servers jsonb DEFAULT '[]'::jsonb NOT NULL,
    variables jsonb DEFAULT '[]'::jsonb NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    thinking_level text DEFAULT ''::text NOT NULL,
    fast_mode boolean DEFAULT false NOT NULL,
    runtime_skills jsonb DEFAULT '[]'::jsonb NOT NULL,
    launch_args jsonb DEFAULT '[]'::jsonb NOT NULL,
    restored_from_version integer,
    runtime_kind text DEFAULT 'machine'::text NOT NULL,
    runtime_pool jsonb DEFAULT '{"slots": [], "failover": {"enabled": true, "max_attempts": 3, "allow_cross_tool": true, "cooldown_seconds": 300}, "scheduling_mode": "priority"}'::jsonb NOT NULL,
    CONSTRAINT agent_config_versions_local_runtime_private CHECK (((runtime_kind <> 'local'::text) OR (visibility = 'private'::text))),
    CONSTRAINT agent_config_versions_runtime_kind_check CHECK ((runtime_kind = ANY (ARRAY['machine'::text, 'official'::text, 'local'::text]))),
    CONSTRAINT agent_config_versions_tool_check CHECK ((tool = ANY (ARRAY['claude-code'::text, 'codex'::text, 'pi'::text, 'gemini'::text, 'qoder'::text, 'qoderclicn'::text, 'cursor'::text, 'codebuddy'::text, 'qwen'::text, 'kimi'::text, 'copilot'::text, 'opencode'::text, 'deveco'::text, 'codearts'::text, 'openclaw'::text, 'hermes'::text, 'reasonix'::text, 'kiro'::text, 'traecli'::text, 'grok'::text, 'antigravity'::text, 'qwenpaw'::text, 'mcode'::text, 'dsh'::text, 'dim'::text, 'zeroclaw'::text]))),
    CONSTRAINT agent_config_versions_visibility_check CHECK ((visibility = ANY (ARRAY['private'::text, 'public'::text])))
);

CREATE TABLE agent_ops_incidents (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    assignment_id uuid,
    object_kind text NOT NULL,
    object_id uuid NOT NULL,
    object_name text DEFAULT ''::text NOT NULL,
    agent_id uuid NOT NULL,
    delegated_by uuid NOT NULL,
    trigger_kind text NOT NULL,
    alert_event_id uuid,
    topic_id uuid,
    run_id uuid,
    state text DEFAULT 'queued'::text NOT NULL,
    title text DEFAULT ''::text NOT NULL,
    diagnosis text DEFAULT ''::text NOT NULL,
    resolution text DEFAULT ''::text NOT NULL,
    actions_count integer DEFAULT 0 NOT NULL,
    started_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT agent_ops_incidents_object_kind_check CHECK ((object_kind = ANY (ARRAY['machine'::text, 'cluster'::text, 'environment'::text, 'app'::text, 'project'::text]))),
    CONSTRAINT agent_ops_incidents_state_check CHECK ((state = ANY (ARRAY['queued'::text, 'investigating'::text, 'acting'::text, 'awaiting_approval'::text, 'resolved'::text, 'failed'::text, 'cancelled'::text]))),
    CONSTRAINT agent_ops_incidents_trigger_kind_check CHECK ((trigger_kind = ANY (ARRAY['alert'::text, 'manual_check'::text, 'alert_resolved'::text])))
);

CREATE TABLE agent_permission_grants (
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    user_id uuid NOT NULL,
    permission_points text[] DEFAULT '{}'::text[] NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE agent_runtime_slot_states (
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    slot_id text NOT NULL,
    cooldown_until timestamp with time zone,
    cooldown_reason text DEFAULT ''::text NOT NULL,
    failure_count integer DEFAULT 0 NOT NULL,
    last_failure_at timestamp with time zone,
    last_success_at timestamp with time zone,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE agents (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    visibility text NOT NULL,
    machine_id uuid,
    tool text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    config_version integer DEFAULT 1 NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    deleted_at timestamp with time zone,
    avatar text DEFAULT ''::text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    runtime_kind text DEFAULT 'machine'::text NOT NULL,
    archived_at timestamp with time zone,
    runtime_pool jsonb DEFAULT '{"slots": [], "failover": {"enabled": true, "max_attempts": 3, "allow_cross_tool": true, "cooldown_seconds": 300}, "scheduling_mode": "priority"}'::jsonb NOT NULL,
    runtime_rr_cursor integer DEFAULT 0 NOT NULL,
    CONSTRAINT agents_avatar_shape CHECK (((avatar = ''::text) OR (avatar ~ '^(set:(agent|group|project):[a-z]+-[0-9]{2}-[a-z0-9-]+|icon:[a-z0-9-]+|emoji:.{1,32}|upload:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$'::text))),
    CONSTRAINT agents_local_runtime_private CHECK (((runtime_kind <> 'local'::text) OR (visibility = 'private'::text))),
    CONSTRAINT agents_runtime_kind_check CHECK ((runtime_kind = ANY (ARRAY['machine'::text, 'official'::text, 'local'::text]))),
    CONSTRAINT agents_tool_check CHECK ((tool = ANY (ARRAY['claude-code'::text, 'codex'::text, 'pi'::text, 'gemini'::text, 'qoder'::text, 'qoderclicn'::text, 'cursor'::text, 'codebuddy'::text, 'qwen'::text, 'kimi'::text, 'copilot'::text, 'opencode'::text, 'deveco'::text, 'codearts'::text, 'openclaw'::text, 'hermes'::text, 'reasonix'::text, 'kiro'::text, 'traecli'::text, 'grok'::text, 'antigravity'::text, 'qwenpaw'::text, 'mcode'::text, 'dsh'::text, 'dim'::text, 'zeroclaw'::text]))),
    CONSTRAINT agents_visibility_check CHECK ((visibility = ANY (ARRAY['private'::text, 'public'::text])))
);

CREATE TABLE alert_channels (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    channel_type text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    is_default boolean DEFAULT false NOT NULL,
    config jsonb DEFAULT '{}'::jsonb NOT NULL,
    secret_ciphertext bytea,
    has_secrets boolean DEFAULT false NOT NULL,
    created_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT alert_channels_channel_type_check CHECK ((channel_type = ANY (ARRAY['in_app'::text, 'webhook'::text, 'feishu'::text, 'wecom'::text, 'sms'::text, 'voice'::text])))
);

CREATE TABLE alert_deliveries (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    event_id uuid NOT NULL,
    channel_id uuid,
    channel_type text NOT NULL,
    recipient_user_id uuid,
    status text NOT NULL,
    error_message text DEFAULT ''::text NOT NULL,
    sent_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT alert_deliveries_status_check CHECK ((status = ANY (ARRAY['sent'::text, 'failed'::text, 'suppressed'::text])))
);

CREATE TABLE alert_event_activities (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    event_id uuid NOT NULL,
    action text NOT NULL,
    actor_kind text DEFAULT 'system'::text NOT NULL,
    actor_id text DEFAULT ''::text NOT NULL,
    actor_name text DEFAULT ''::text NOT NULL,
    message text DEFAULT ''::text NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT alert_event_activities_action_check CHECK ((action = ANY (ARRAY['triggered'::text, 'notified'::text, 'silenced'::text, 'acknowledged'::text, 'unacknowledged'::text, 'commented'::text, 'resolved'::text, 'closed'::text, 'reopened'::text, 'agent_dispatched'::text, 'agent_acted'::text, 'agent_resolved'::text])))
);

CREATE TABLE alert_events (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    rule_id uuid,
    fingerprint text NOT NULL,
    rule_name text NOT NULL,
    scope_kind text NOT NULL,
    scope_id uuid,
    target_name text DEFAULT ''::text NOT NULL,
    severity text NOT NULL,
    state text DEFAULT 'firing'::text NOT NULL,
    metric_name text DEFAULT ''::text NOT NULL,
    trigger_expr text DEFAULT ''::text NOT NULL,
    trigger_value double precision DEFAULT 0 NOT NULL,
    threshold double precision DEFAULT 0 NOT NULL,
    operator text DEFAULT '>'::text NOT NULL,
    labels jsonb DEFAULT '{}'::jsonb NOT NULL,
    annotations jsonb DEFAULT '{}'::jsonb NOT NULL,
    started_at timestamp with time zone DEFAULT now() NOT NULL,
    last_eval_at timestamp with time zone DEFAULT now() NOT NULL,
    acked_at timestamp with time zone,
    acked_by uuid,
    ack_note text DEFAULT ''::text NOT NULL,
    resolved_at timestamp with time zone,
    resolved_by uuid,
    resolve_reason text DEFAULT ''::text NOT NULL,
    closed_at timestamp with time zone,
    closed_by uuid,
    close_note text DEFAULT ''::text NOT NULL,
    last_notified_at timestamp with time zone,
    notify_count integer DEFAULT 0 NOT NULL,
    silenced_by_id uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT alert_events_scope_kind_check CHECK ((scope_kind = ANY (ARRAY['machine'::text, 'cluster'::text, 'environment'::text, 'app'::text, 'system'::text]))),
    CONSTRAINT alert_events_severity_check CHECK ((severity = ANY (ARRAY['critical'::text, 'warning'::text, 'info'::text]))),
    CONSTRAINT alert_events_state_check CHECK ((state = ANY (ARRAY['firing'::text, 'acknowledged'::text, 'resolved'::text, 'closed'::text])))
);

CREATE TABLE alert_rule_states (
    rule_id uuid NOT NULL,
    fingerprint text NOT NULL,
    workspace_id uuid NOT NULL,
    state text NOT NULL,
    pending_since timestamp with time zone NOT NULL,
    last_value double precision DEFAULT 0 NOT NULL,
    last_eval_at timestamp with time zone DEFAULT now() NOT NULL,
    labels jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT alert_rule_states_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'firing'::text])))
);

CREATE TABLE alert_rules (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    scope_kind text NOT NULL,
    scope_id uuid,
    is_builtin boolean DEFAULT false NOT NULL,
    builtin_key text DEFAULT ''::text NOT NULL,
    preset_id text DEFAULT ''::text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    severity text DEFAULT 'warning'::text NOT NULL,
    query_mode text DEFAULT 'visual'::text NOT NULL,
    metric_name text DEFAULT ''::text NOT NULL,
    aggregation text DEFAULT 'avg'::text NOT NULL,
    window_seconds integer DEFAULT 300 NOT NULL,
    label_matchers jsonb DEFAULT '[]'::jsonb NOT NULL,
    operator text DEFAULT '>'::text NOT NULL,
    threshold double precision DEFAULT 0 NOT NULL,
    no_data_behavior text DEFAULT 'ignore'::text NOT NULL,
    promql_expr text DEFAULT ''::text NOT NULL,
    eval_interval_seconds integer DEFAULT 30 NOT NULL,
    for_seconds integer DEFAULT 60 NOT NULL,
    repeat_interval_seconds integer DEFAULT 1800 NOT NULL,
    notify_on_resolve boolean DEFAULT true NOT NULL,
    labels jsonb DEFAULT '{}'::jsonb NOT NULL,
    annotations jsonb DEFAULT '{}'::jsonb NOT NULL,
    last_eval_at timestamp with time zone,
    last_eval_error text DEFAULT ''::text NOT NULL,
    created_by uuid,
    updated_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT alert_rules_aggregation_check CHECK ((aggregation = ANY (ARRAY['avg'::text, 'max'::text, 'min'::text, 'sum'::text, 'last'::text, 'rate'::text, 'increase'::text]))),
    CONSTRAINT alert_rules_eval_interval_seconds_check CHECK (((eval_interval_seconds >= 15) AND (eval_interval_seconds <= 3600))),
    CONSTRAINT alert_rules_for_seconds_check CHECK (((for_seconds >= 0) AND (for_seconds <= 86400))),
    CONSTRAINT alert_rules_no_data_behavior_check CHECK ((no_data_behavior = ANY (ARRAY['ignore'::text, 'alert'::text]))),
    CONSTRAINT alert_rules_operator_check CHECK ((operator = ANY (ARRAY['>'::text, '>='::text, '<'::text, '<='::text, '=='::text, '!='::text]))),
    CONSTRAINT alert_rules_query_mode_check CHECK ((query_mode = ANY (ARRAY['visual'::text, 'promql'::text]))),
    CONSTRAINT alert_rules_repeat_interval_seconds_check CHECK (((repeat_interval_seconds >= 0) AND (repeat_interval_seconds <= 604800))),
    CONSTRAINT alert_rules_scope_kind_check CHECK ((scope_kind = ANY (ARRAY['machine'::text, 'cluster'::text, 'environment'::text, 'app'::text, 'system'::text]))),
    CONSTRAINT alert_rules_severity_check CHECK ((severity = ANY (ARRAY['critical'::text, 'warning'::text, 'info'::text]))),
    CONSTRAINT alert_rules_window_seconds_check CHECK (((window_seconds >= 15) AND (window_seconds <= 86400)))
);

CREATE TABLE alert_silences (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    comment text DEFAULT ''::text NOT NULL,
    scope_kind text DEFAULT ''::text NOT NULL,
    scope_id uuid,
    rule_id uuid,
    severity text DEFAULT ''::text NOT NULL,
    matchers jsonb DEFAULT '[]'::jsonb NOT NULL,
    starts_at timestamp with time zone NOT NULL,
    ends_at timestamp with time zone NOT NULL,
    expired_early_at timestamp with time zone,
    created_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT alert_silences_check CHECK ((ends_at > starts_at)),
    CONSTRAINT alert_silences_scope_kind_check CHECK ((scope_kind = ANY (ARRAY[''::text, 'machine'::text, 'cluster'::text, 'environment'::text, 'app'::text, 'system'::text]))),
    CONSTRAINT alert_silences_severity_check CHECK ((severity = ANY (ARRAY[''::text, 'critical'::text, 'warning'::text, 'info'::text])))
);

CREATE TABLE alert_subscriptions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    target_type text NOT NULL,
    scope_kind text DEFAULT ''::text NOT NULL,
    scope_id uuid,
    rule_id uuid,
    severities text[] DEFAULT ARRAY['critical'::text, 'warning'::text, 'info'::text] NOT NULL,
    channel_ids uuid[] DEFAULT ARRAY[]::uuid[] NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT alert_subscriptions_scope_kind_check CHECK ((scope_kind = ANY (ARRAY[''::text, 'machine'::text, 'cluster'::text, 'environment'::text, 'app'::text, 'system'::text]))),
    CONSTRAINT alert_subscriptions_target_type_check CHECK ((target_type = ANY (ARRAY['rule'::text, 'object'::text, 'scope'::text])))
);

CREATE TABLE app_build_logs (
    build_id uuid NOT NULL,
    seq bigint NOT NULL,
    at timestamp with time zone DEFAULT now() NOT NULL,
    level text DEFAULT 'info'::text NOT NULL,
    stage text,
    message text NOT NULL,
    CONSTRAINT app_build_logs_level_check CHECK ((level = ANY (ARRAY['info'::text, 'warn'::text, 'error'::text])))
);

CREATE TABLE app_builds (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    app_id uuid NOT NULL,
    kind text NOT NULL,
    state text DEFAULT 'queued'::text NOT NULL,
    stage text DEFAULT 'queued'::text NOT NULL,
    params jsonb DEFAULT '{}'::jsonb NOT NULL,
    commit_sha text,
    commit_pinned_at timestamp with time zone,
    machine_id uuid,
    image_digest text,
    image_ref text,
    architecture text DEFAULT ''::text NOT NULL,
    os text DEFAULT ''::text NOT NULL,
    app_version_id uuid,
    error jsonb,
    attempt integer DEFAULT 1 NOT NULL,
    retry_of_build_id uuid,
    lease_expires_at timestamp with time zone,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    origin_run_id uuid,
    commit_message text DEFAULT ''::text NOT NULL,
    commit_author text DEFAULT ''::text NOT NULL,
    commit_at timestamp with time zone,
    conflict jsonb,
    CONSTRAINT app_builds_kind_check CHECK ((kind = ANY (ARRAY['build'::text, 'image'::text]))),
    CONSTRAINT app_builds_state_check CHECK ((state = ANY (ARRAY['queued'::text, 'running'::text, 'conflict'::text, 'succeeded'::text, 'failed'::text, 'cancelled'::text, 'unknown'::text])))
);

CREATE TABLE app_deploys (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    app_id uuid NOT NULL,
    environment_id uuid NOT NULL,
    mode text NOT NULL,
    state text DEFAULT 'building'::text NOT NULL,
    ref text DEFAULT ''::text NOT NULL,
    commit_sha text DEFAULT ''::text NOT NULL,
    commit_message text DEFAULT ''::text NOT NULL,
    commit_author text DEFAULT ''::text NOT NULL,
    commit_at timestamp with time zone,
    trunk_branch text DEFAULT ''::text NOT NULL,
    trunk_sha text DEFAULT ''::text NOT NULL,
    merge_branches text[] DEFAULT '{}'::text[] NOT NULL,
    merge_heads jsonb DEFAULT '{}'::jsonb NOT NULL,
    image_ref text DEFAULT ''::text NOT NULL,
    conflict jsonb,
    conflict_resolutions jsonb DEFAULT '{}'::jsonb NOT NULL,
    build_id uuid,
    app_version_id uuid,
    release_id uuid,
    error jsonb,
    actor_kind text DEFAULT 'user'::text NOT NULL,
    actor_id uuid NOT NULL,
    agent_run_id uuid,
    trace_id text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT app_deploys_actor_kind_check CHECK ((actor_kind = ANY (ARRAY['user'::text, 'agent'::text]))),
    CONSTRAINT app_deploys_mode_check CHECK ((mode = ANY (ARRAY['trunk'::text, 'ref'::text, 'integration'::text, 'image'::text]))),
    CONSTRAINT app_deploys_state_check CHECK ((state = ANY (ARRAY['building'::text, 'conflict'::text, 'deploying'::text, 'succeeded'::text, 'partial'::text, 'failed'::text, 'cancelled'::text])))
);

CREATE TABLE app_env_changes (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    app_id uuid NOT NULL,
    environment_id uuid NOT NULL,
    kind text NOT NULL,
    state text DEFAULT 'running'::text NOT NULL,
    release_id uuid,
    actor_kind text NOT NULL,
    actor_id uuid NOT NULL,
    agent_run_id uuid,
    target jsonb DEFAULT '{}'::jsonb NOT NULL,
    result jsonb DEFAULT '{}'::jsonb NOT NULL,
    trace_id text DEFAULT ''::text NOT NULL,
    started_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT app_env_changes_actor_kind_check CHECK ((actor_kind = ANY (ARRAY['user'::text, 'agent'::text]))),
    CONSTRAINT app_env_changes_kind_check CHECK ((kind = ANY (ARRAY['release'::text, 'rollback'::text, 'retry_failed'::text, 'restart'::text, 'scale'::text]))),
    CONSTRAINT app_env_changes_state_check CHECK ((state = ANY (ARRAY['running'::text, 'succeeded'::text, 'partial'::text, 'failed'::text])))
);

CREATE TABLE app_env_configs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    app_id uuid NOT NULL,
    environment_id uuid NOT NULL,
    config_version integer NOT NULL,
    app_version_id uuid,
    service_port integer NOT NULL,
    command text[] DEFAULT '{}'::text[] NOT NULL,
    args text[] DEFAULT '{}'::text[] NOT NULL,
    resources jsonb DEFAULT '{}'::jsonb NOT NULL,
    replicas integer DEFAULT 1 NOT NULL,
    health_check jsonb DEFAULT '{}'::jsonb NOT NULL,
    env jsonb DEFAULT '{}'::jsonb NOT NULL,
    secret_refs jsonb DEFAULT '[]'::jsonb NOT NULL,
    cluster_ids uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    deploy_intent jsonb,
    saved_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    change_summary jsonb DEFAULT '{}'::jsonb NOT NULL,
    origin jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT app_env_configs_config_version_check CHECK ((config_version >= 1)),
    CONSTRAINT app_env_configs_replicas_check CHECK ((replicas >= 0)),
    CONSTRAINT app_env_configs_service_port_check CHECK (((service_port >= 1) AND (service_port <= 65535)))
);

CREATE TABLE app_env_replica_baselines (
    workspace_id uuid NOT NULL,
    app_id uuid NOT NULL,
    environment_id uuid NOT NULL,
    cluster_id uuid NOT NULL,
    replicas integer NOT NULL,
    updated_by uuid NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT app_env_replica_baselines_replicas_check CHECK ((replicas >= 0))
);

CREATE TABLE app_environment_scopes (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    app_id uuid NOT NULL,
    environment_id uuid NOT NULL,
    mode text NOT NULL,
    cluster_ids uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    pending jsonb,
    effective jsonb,
    effective_at timestamp with time zone,
    effective_release_id uuid,
    updated_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    CONSTRAINT app_environment_scopes_mode_check CHECK ((mode = ANY (ARRAY['all'::text, 'selected'::text])))
);

CREATE TABLE app_versions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    app_id uuid NOT NULL,
    source text NOT NULL,
    commit_sha text,
    image_digest text NOT NULL,
    image_ref text NOT NULL,
    architecture text DEFAULT ''::text NOT NULL,
    os text DEFAULT ''::text NOT NULL,
    build_id uuid,
    build_params jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    commit_message text DEFAULT ''::text NOT NULL,
    commit_author text DEFAULT ''::text NOT NULL,
    commit_at timestamp with time zone,
    CONSTRAINT app_versions_source_check CHECK ((source = ANY (ARRAY['git'::text, 'image'::text])))
);

CREATE TABLE apps (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    owner_id uuid NOT NULL,
    source text NOT NULL,
    service_port integer DEFAULT 8080 NOT NULL,
    source_connection_id uuid,
    source_config jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    deleted_at timestamp with time zone,
    version integer DEFAULT 1 NOT NULL,
    avatar text DEFAULT ''::text NOT NULL,
    trunk_branch text DEFAULT ''::text NOT NULL,
    CONSTRAINT apps_avatar_shape CHECK (((avatar = ''::text) OR (avatar ~ '^(set:(agent|group|project):[a-z]+-[0-9]{2}-[a-z0-9-]+|icon:[a-z0-9-]+|emoji:.{1,32}|upload:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$'::text))),
    CONSTRAINT apps_service_port_check CHECK (((service_port >= 1) AND (service_port <= 65535))),
    CONSTRAINT apps_source_check CHECK ((source = ANY (ARRAY['git'::text, 'image'::text])))
);

CREATE TABLE audit_log (
    id bigint NOT NULL,
    workspace_id uuid,
    actor_kind text NOT NULL,
    actor_id text NOT NULL,
    action text NOT NULL,
    target_kind text DEFAULT ''::text NOT NULL,
    target_id text DEFAULT ''::text NOT NULL,
    request_id text DEFAULT ''::text NOT NULL,
    trace_id text DEFAULT ''::text NOT NULL,
    details jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE automation_run_nodes (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    automation_run_id uuid NOT NULL,
    node_id text NOT NULL,
    node_path text NOT NULL,
    kind text NOT NULL,
    iteration_index integer DEFAULT 0 NOT NULL,
    iteration_max integer DEFAULT 0 NOT NULL,
    exec_index integer DEFAULT 1 NOT NULL,
    state text DEFAULT 'pending'::text NOT NULL,
    waiting_reason text DEFAULT ''::text NOT NULL,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    agent_run_id uuid,
    work_item_id uuid,
    output_message_id uuid,
    output_digest text DEFAULT ''::text NOT NULL,
    failure_reason text DEFAULT ''::text NOT NULL,
    verdict text DEFAULT ''::text NOT NULL,
    verdict_reason text DEFAULT ''::text NOT NULL,
    branch text DEFAULT ''::text NOT NULL,
    decided_by text DEFAULT ''::text NOT NULL,
    model text DEFAULT ''::text NOT NULL,
    prompt_version text DEFAULT ''::text NOT NULL,
    input_digest text DEFAULT ''::text NOT NULL,
    input_text jsonb,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT automation_run_nodes_branch_check CHECK ((branch = ANY (ARRAY[''::text, 'then'::text, 'else'::text]))),
    CONSTRAINT automation_run_nodes_decided_by_check CHECK ((decided_by = ANY (ARRAY[''::text, 'model'::text, 'human'::text]))),
    CONSTRAINT automation_run_nodes_failure_reason_check CHECK ((failure_reason = ANY (ARRAY[''::text, 'agent_run_failed'::text, 'output_unavailable'::text, 'node_timeout'::text]))),
    CONSTRAINT automation_run_nodes_kind_check CHECK ((kind = ANY (ARRAY['agent_task'::text, 'condition'::text, 'loop'::text, 'break'::text]))),
    CONSTRAINT automation_run_nodes_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'running'::text, 'waiting'::text, 'succeeded'::text, 'failed'::text, 'skipped'::text, 'cancelled'::text]))),
    CONSTRAINT automation_run_nodes_verdict_check CHECK ((verdict = ANY (ARRAY[''::text, 'true'::text, 'false'::text, 'undetermined'::text]))),
    CONSTRAINT automation_run_nodes_waiting_reason_check CHECK ((waiting_reason = ANY (ARRAY[''::text, 'run_active'::text, 'machine_offline'::text, 'condition_undetermined'::text, 'awaiting_approval'::text, 'identity_unavailable'::text])))
);

CREATE TABLE automation_runs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    automation_id uuid NOT NULL,
    definition_version integer NOT NULL,
    definition jsonb NOT NULL,
    topic_id uuid NOT NULL,
    round_id uuid NOT NULL,
    run_as_user_id uuid NOT NULL,
    trigger_kind text NOT NULL,
    fire_id uuid,
    scheduled_for timestamp with time zone,
    state text DEFAULT 'queued'::text NOT NULL,
    waiting_since timestamp with time zone,
    paused_reason text DEFAULT ''::text NOT NULL,
    paused_at timestamp with time zone,
    paused_expires_at timestamp with time zone,
    pending_node_path text DEFAULT ''::text NOT NULL,
    pending_node_id text DEFAULT ''::text NOT NULL,
    pending_operation_id uuid,
    deadline_at timestamp with time zone NOT NULL,
    steps_max integer NOT NULL,
    agent_runs_max integer NOT NULL,
    steps_used integer DEFAULT 0 NOT NULL,
    agent_runs_used integer DEFAULT 0 NOT NULL,
    tokens_used bigint DEFAULT 0 NOT NULL,
    failure_stage text DEFAULT ''::text NOT NULL,
    failure_reason text DEFAULT ''::text NOT NULL,
    cancel_requested_at timestamp with time zone,
    cancel_requested_by uuid,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT automation_runs_paused_reason_check CHECK ((paused_reason = ANY (ARRAY[''::text, 'condition_undetermined'::text, 'awaiting_approval'::text, 'identity_unavailable'::text]))),
    CONSTRAINT automation_runs_state_check CHECK ((state = ANY (ARRAY['queued'::text, 'running'::text, 'waiting'::text, 'paused'::text, 'succeeded'::text, 'failed'::text, 'cancelled'::text, 'unknown'::text]))),
    CONSTRAINT automation_runs_trigger_kind_check CHECK ((trigger_kind = ANY (ARRAY['manual'::text, 'schedule'::text])))
);

CREATE TABLE automation_schedules (
    automation_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    kind text NOT NULL,
    expr text NOT NULL,
    timezone text DEFAULT 'UTC'::text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    next_fire_at timestamp with time zone,
    last_fired_at timestamp with time zone,
    misfire_count integer DEFAULT 0 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT automation_schedules_kind_check CHECK ((kind = ANY (ARRAY['cron'::text, 'at'::text, 'interval'::text])))
);

CREATE TABLE automation_tokens (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    label text NOT NULL,
    token_hash bytea NOT NULL,
    token_hint text NOT NULL,
    scopes text[] NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    last_used_at timestamp with time zone,
    revoked_at timestamp with time zone,
    revoked_by uuid,
    CONSTRAINT automation_tokens_label_check CHECK (((char_length(label) >= 1) AND (char_length(label) <= 80))),
    CONSTRAINT automation_tokens_scopes_check CHECK (((array_length(scopes, 1) >= 1) AND (scopes <@ ARRAY['read'::text, 'write'::text, 'secrets'::text, 'destructive'::text]) AND ('read'::text = ANY (scopes))))
);

CREATE TABLE automation_trigger_fires (
    schedule_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    automation_id uuid NOT NULL,
    scheduled_for timestamp with time zone NOT NULL,
    dedup_count integer DEFAULT 1 NOT NULL,
    automation_run_id uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE automation_versions (
    automation_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    version integer NOT NULL,
    definition jsonb NOT NULL,
    required_scopes text[] DEFAULT '{}'::text[] NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE automations (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    definition jsonb NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    owner_user_id uuid NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    deleted_at timestamp with time zone
);

CREATE TABLE certificates (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    certificate_pem text NOT NULL,
    key_secret_id uuid NOT NULL,
    subject text DEFAULT ''::text NOT NULL,
    issuer text DEFAULT ''::text NOT NULL,
    san_domains text[] DEFAULT '{}'::text[] NOT NULL,
    not_before timestamp with time zone NOT NULL,
    not_after timestamp with time zone NOT NULL,
    fingerprint_sha256 text NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    deleted_at timestamp with time zone
);

CREATE TABLE cli_login_codes (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    code_hash bytea NOT NULL,
    challenge text NOT NULL,
    redirect_uri text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    used_at timestamp with time zone
);

CREATE TABLE cluster_nodes (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    cluster_id uuid NOT NULL,
    machine_id uuid,
    name text NOT NULL,
    role text DEFAULT 'worker'::text NOT NULL,
    state text DEFAULT 'joining'::text NOT NULL,
    ready boolean DEFAULT false NOT NULL,
    schedulable boolean DEFAULT true NOT NULL,
    kubelet_version text DEFAULT ''::text NOT NULL,
    cpu_millicores integer,
    memory_bytes bigint,
    pods integer,
    last_observed_at timestamp with time zone,
    observation jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    joined_at timestamp with time zone,
    drained_at timestamp with time zone,
    removed_at timestamp with time zone,
    version integer DEFAULT 1 NOT NULL,
    CONSTRAINT cluster_nodes_role_check CHECK ((role = ANY (ARRAY['control_plane'::text, 'worker'::text]))),
    CONSTRAINT cluster_nodes_state_check CHECK ((state = ANY (ARRAY['joining'::text, 'ready'::text, 'not_ready'::text, 'draining'::text, 'drained'::text, 'drain_failed'::text, 'removing'::text, 'removed'::text])))
);

CREATE TABLE clusters (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    origin text NOT NULL,
    state text DEFAULT 'pending'::text NOT NULL,
    api_server text DEFAULT ''::text NOT NULL,
    ca_cert_pem text,
    credential_secret_id uuid,
    kubernetes_version text DEFAULT ''::text NOT NULL,
    distribution text DEFAULT ''::text NOT NULL,
    capabilities jsonb DEFAULT '{}'::jsonb NOT NULL,
    connectivity jsonb DEFAULT '{}'::jsonb NOT NULL,
    last_error jsonb,
    join_token_secret_id uuid,
    precheck_operation_id uuid,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    detached_at timestamp with time zone,
    destroyed_at timestamp with time zone,
    version integer DEFAULT 1 NOT NULL,
    ingress_class text DEFAULT ''::text NOT NULL,
    CONSTRAINT clusters_origin_check CHECK ((origin = ANY (ARRAY['adopted'::text, 'created'::text]))),
    CONSTRAINT clusters_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'installing'::text, 'ready'::text, 'degraded'::text, 'unreachable'::text, 'failed'::text, 'detaching'::text, 'detached'::text, 'destroying'::text, 'destroyed'::text])))
);

CREATE TABLE connections (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    kind text NOT NULL,
    name text NOT NULL,
    endpoint text DEFAULT ''::text NOT NULL,
    config jsonb DEFAULT '{}'::jsonb NOT NULL,
    secret_id uuid,
    version integer DEFAULT 1 NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    deleted_at timestamp with time zone,
    CONSTRAINT connections_kind_check CHECK ((kind = ANY (ARRAY['git'::text, 'registry'::text, 'mcp'::text, 'smtp'::text])))
);

CREATE TABLE deployment_targets (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    app_id uuid NOT NULL,
    environment_id uuid NOT NULL,
    cluster_id uuid NOT NULL,
    state text DEFAULT 'pending'::text NOT NULL,
    workload jsonb DEFAULT '{}'::jsonb NOT NULL,
    last_release_id uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    exited_at timestamp with time zone,
    app_version_id uuid,
    config_version integer,
    CONSTRAINT deployment_targets_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'deploying'::text, 'verifying'::text, 'succeeded'::text, 'failed'::text, 'unknown'::text, 'exited'::text])))
);

CREATE TABLE email_login_codes (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    email text NOT NULL,
    code_hash bytea NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    consumed_at timestamp with time zone
);

CREATE TABLE environment_clusters (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    environment_id uuid NOT NULL,
    cluster_id uuid NOT NULL,
    namespace text NOT NULL,
    state text DEFAULT 'active'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT environment_clusters_state_check CHECK ((state = ANY (ARRAY['active'::text, 'detached'::text])))
);

CREATE TABLE environments (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    version integer DEFAULT 1 NOT NULL
);

CREATE TABLE event_journal (
    workspace_id uuid NOT NULL,
    sequence bigint NOT NULL,
    event_id uuid NOT NULL,
    type text NOT NULL,
    schema_version text DEFAULT 'v1'::text NOT NULL,
    occurred_at timestamp with time zone NOT NULL,
    source_kind text NOT NULL,
    source_id text NOT NULL,
    trace_id text NOT NULL,
    correlation_id text,
    subject jsonb DEFAULT '{}'::jsonb NOT NULL,
    versions jsonb DEFAULT '{}'::jsonb NOT NULL,
    payload jsonb NOT NULL
);

CREATE TABLE field_definitions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    resource_kind text NOT NULL,
    field_key text NOT NULL,
    label text NOT NULL,
    field_type text NOT NULL,
    options jsonb DEFAULT '[]'::jsonb NOT NULL,
    required boolean DEFAULT false NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    deleted_at timestamp with time zone,
    CONSTRAINT field_definitions_field_type_check CHECK ((field_type = ANY (ARRAY['text'::text, 'number'::text, 'date'::text, 'select'::text])))
);

CREATE TABLE field_values (
    workspace_id uuid NOT NULL,
    resource_kind text NOT NULL,
    resource_id text NOT NULL,
    field_id uuid NOT NULL,
    definition_snapshot jsonb NOT NULL,
    value jsonb NOT NULL,
    updated_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE files (
    id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    uploader_id uuid NOT NULL,
    name text NOT NULL,
    content_type text NOT NULL,
    size_bytes bigint NOT NULL,
    checksum text NOT NULL,
    storage_key text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    deleted_at timestamp with time zone,
    CONSTRAINT files_size_bytes_check CHECK ((size_bytes >= 0))
);

CREATE TABLE idempotency_keys (
    scope text NOT NULL,
    scope_id text DEFAULT ''::text NOT NULL,
    idempotency_key text NOT NULL,
    actor_id text DEFAULT ''::text NOT NULL,
    request_digest text NOT NULL,
    response_status integer NOT NULL,
    response_body jsonb,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL
);

CREATE TABLE infra_operation_logs (
    operation_id uuid NOT NULL,
    seq bigint NOT NULL,
    at timestamp with time zone DEFAULT now() NOT NULL,
    level text DEFAULT 'info'::text NOT NULL,
    stage text,
    message text NOT NULL,
    attributes jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT infra_operation_logs_level_check CHECK ((level = ANY (ARRAY['info'::text, 'warn'::text, 'error'::text])))
);

CREATE TABLE infra_operation_steps (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    operation_id uuid NOT NULL,
    name text NOT NULL,
    seq integer NOT NULL,
    machine_id uuid,
    state text DEFAULT 'queued'::text NOT NULL,
    params jsonb DEFAULT '{}'::jsonb NOT NULL,
    result jsonb DEFAULT '{}'::jsonb NOT NULL,
    error jsonb,
    attempt integer DEFAULT 1 NOT NULL,
    lease_expires_at timestamp with time zone,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT infra_operation_steps_state_check CHECK ((state = ANY (ARRAY['queued'::text, 'running'::text, 'succeeded'::text, 'failed'::text, 'skipped'::text, 'blocked'::text])))
);

CREATE TABLE infra_operations (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    kind text NOT NULL,
    state text DEFAULT 'queued'::text NOT NULL,
    cluster_id uuid,
    node_id uuid,
    environment_id uuid,
    target jsonb DEFAULT '{}'::jsonb NOT NULL,
    plan jsonb DEFAULT '{}'::jsonb NOT NULL,
    result jsonb DEFAULT '{}'::jsonb NOT NULL,
    error jsonb,
    stage text,
    progress integer DEFAULT 0 NOT NULL,
    attempt integer DEFAULT 1 NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    ingress_id uuid,
    CONSTRAINT infra_operations_kind_check CHECK ((kind = ANY (ARRAY['cluster.adopt'::text, 'cluster.precheck'::text, 'cluster.create'::text, 'cluster.detach'::text, 'cluster.destroy'::text, 'node.join'::text, 'node.drain'::text, 'node.remove'::text, 'ingress.apply'::text, 'cluster.reconcile'::text]))),
    CONSTRAINT infra_operations_state_check CHECK ((state = ANY (ARRAY['queued'::text, 'running'::text, 'succeeded'::text, 'failed'::text, 'blocked'::text, 'cancelled'::text, 'unknown'::text])))
);

CREATE TABLE ingress_routes (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    app_id uuid NOT NULL,
    environment_id uuid NOT NULL,
    host text NOT NULL,
    path text DEFAULT '/'::text NOT NULL,
    path_type text DEFAULT 'prefix'::text NOT NULL,
    service_port integer NOT NULL,
    priority integer DEFAULT 100 NOT NULL,
    tls boolean DEFAULT false NOT NULL,
    certificate_id uuid,
    backend jsonb DEFAULT '{}'::jsonb NOT NULL,
    observations jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    CONSTRAINT ingress_routes_path_type_check CHECK ((path_type = ANY (ARRAY['prefix'::text, 'exact'::text]))),
    CONSTRAINT ingress_routes_priority_check CHECK (((priority >= 0) AND (priority <= 1000))),
    CONSTRAINT ingress_routes_service_port_check CHECK (((service_port >= 1) AND (service_port <= 65535)))
);

CREATE TABLE log_collector_cursors (
    workspace_id uuid NOT NULL,
    cluster_id uuid NOT NULL,
    namespace text NOT NULL,
    pod text NOT NULL,
    container text NOT NULL,
    last_ts timestamp with time zone NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE log_entries (
    id bigint NOT NULL,
    workspace_id uuid NOT NULL,
    ts timestamp with time zone NOT NULL,
    source text NOT NULL,
    resource_id uuid NOT NULL,
    environment_id uuid,
    scope jsonb DEFAULT '{}'::jsonb NOT NULL,
    level text DEFAULT 'info'::text NOT NULL,
    message text NOT NULL,
    attrs jsonb DEFAULT '{}'::jsonb NOT NULL
)
PARTITION BY RANGE (ts);

CREATE TABLE machine_connect_tokens (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    token_hash bytea NOT NULL,
    created_by uuid NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    used_at timestamp with time zone,
    machine_id uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    progress_stage text,
    failure_stage text,
    failure_reason text,
    progress_at timestamp with time zone,
    artifacts_version text,
    kind text DEFAULT 'user'::text NOT NULL,
    CONSTRAINT machine_connect_tokens_failure_check CHECK ((((failure_stage IS NULL) AND (failure_reason IS NULL)) OR ((failure_stage = ANY (ARRAY['download'::text, 'verify'::text, 'install'::text, 'service'::text, 'enroll'::text])) AND (failure_reason = ANY (ARRAY['checksum_mismatch'::text, 'download_failed'::text, 'version_mismatch'::text, 'target_unsupported'::text, 'permission_denied'::text, 'service_start_failed'::text, 'host_lock_conflict'::text, 'enroll_failed'::text, 'connect_token_invalid'::text, 'connect_token_used'::text, 'connect_token_expired'::text, 'unsupported_platform'::text, 'identity_unprovable'::text, 'user_manager_unavailable'::text, 'linger_unavailable'::text, 'service_privilege_required'::text, 'service_scope_unknown'::text, 'data_owner_mixed'::text, 'service_busy'::text]))))),
    CONSTRAINT machine_connect_tokens_kind_check CHECK ((kind = ANY (ARRAY['user'::text, 'desktop'::text]))),
    CONSTRAINT machine_connect_tokens_progress_stage_check CHECK (((progress_stage IS NULL) OR (progress_stage = ANY (ARRAY['manifest_ok'::text, 'downloaded'::text, 'installed'::text, 'service_started'::text, 'reused_existing'::text]))))
);

CREATE TABLE machine_credentials (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    machine_id uuid NOT NULL,
    token_hash bytea NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_used_at timestamp with time zone,
    expires_at timestamp with time zone,
    revoked_at timestamp with time zone
);

CREATE TABLE machine_tool_quotas (
    workspace_id uuid NOT NULL,
    machine_id uuid NOT NULL,
    tool text NOT NULL,
    provider text DEFAULT ''::text NOT NULL,
    quota_kind text DEFAULT 'unknown'::text NOT NULL,
    plan text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'unknown'::text NOT NULL,
    windows jsonb DEFAULT '[]'::jsonb NOT NULL,
    balance jsonb,
    source text DEFAULT ''::text NOT NULL,
    detail text DEFAULT ''::text NOT NULL,
    detected_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE machine_update_operations (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    target_version text NOT NULL,
    state text DEFAULT 'running'::text NOT NULL,
    machine_total integer DEFAULT 0 NOT NULL,
    forced boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT machine_update_operations_state_check CHECK ((state = ANY (ARRAY['running'::text, 'succeeded'::text, 'partial'::text, 'failed'::text, 'canceled'::text])))
);

CREATE TABLE machines (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    os text NOT NULL,
    arch text NOT NULL,
    daemon_version text,
    daemon_state text DEFAULT 'unknown'::text NOT NULL,
    last_seen_at timestamp with time zone,
    tools jsonb DEFAULT '[]'::jsonb NOT NULL,
    capacity integer,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    revoked_at timestamp with time zone,
    version integer DEFAULT 1 NOT NULL,
    runtime_skills jsonb DEFAULT '[]'::jsonb NOT NULL,
    host_id text,
    update_capabilities text[] DEFAULT '{}'::text[] NOT NULL,
    update_policy text DEFAULT 'unknown'::text NOT NULL,
    desired_daemon_version text,
    update_state text DEFAULT 'idle'::text NOT NULL,
    update_target_version text,
    update_error_code text,
    update_attempts integer DEFAULT 0 NOT NULL,
    update_deferred_seconds integer DEFAULT 0 NOT NULL,
    update_requested_at timestamp with time zone,
    update_completed_at timestamp with time zone,
    update_operation_id uuid,
    infra_version text,
    runtime_skills_probed_at timestamp with time zone,
    skill_probe_requested_at timestamp with time zone,
    skill_probe_paths jsonb DEFAULT '[]'::jsonb NOT NULL,
    runtime_mcp_servers jsonb DEFAULT '[]'::jsonb NOT NULL,
    hostname text,
    tool_probe_requested_at timestamp with time zone,
    tools_probed_at timestamp with time zone,
    kind text DEFAULT 'user'::text NOT NULL,
    owner_user_id uuid,
    collector_config jsonb,
    collector_revision bigint DEFAULT 0 NOT NULL,
    collector_status jsonb,
    collector_seen_at timestamp with time zone,
    revocation_reason text,
    device_id text,
    bundled_tools jsonb DEFAULT '[]'::jsonb NOT NULL,
    CONSTRAINT machines_daemon_state_check CHECK ((daemon_state = ANY (ARRAY['online'::text, 'offline'::text, 'unknown'::text]))),
    CONSTRAINT machines_kind_check CHECK ((kind = ANY (ARRAY['user'::text, 'official'::text, 'desktop'::text]))),
    CONSTRAINT machines_update_policy_check CHECK ((update_policy = ANY (ARRAY['unknown'::text, 'auto'::text, 'notify'::text, 'off'::text]))),
    CONSTRAINT machines_update_state_check CHECK ((update_state = ANY (ARRAY['idle'::text, 'pending'::text, 'downloading'::text, 'verifying'::text, 'awaiting_approval'::text, 'deferred'::text, 'activating'::text, 'failed'::text, 'rolled_back'::text, 'blocked'::text])))
);

CREATE TABLE metric_samples (
    ts timestamp with time zone NOT NULL,
    workspace_id uuid NOT NULL,
    series_id bigint NOT NULL,
    value double precision NOT NULL
)
PARTITION BY RANGE (ts);

CREATE TABLE metric_series (
    id bigint NOT NULL,
    workspace_id uuid NOT NULL,
    fingerprint text NOT NULL,
    metric_name text NOT NULL,
    target_kind text DEFAULT 'machine'::text NOT NULL,
    target_id text DEFAULT ''::text NOT NULL,
    plugin text DEFAULT ''::text NOT NULL,
    labels jsonb DEFAULT '{}'::jsonb NOT NULL,
    first_seen_at timestamp with time zone DEFAULT now() NOT NULL,
    last_seen_at timestamp with time zone DEFAULT now() NOT NULL,
    last_value double precision DEFAULT 0 NOT NULL
);

CREATE TABLE monitoring_configs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    scope_kind text NOT NULL,
    scope_id uuid,
    plugin text NOT NULL,
    mode text DEFAULT 'form'::text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    interval_seconds integer DEFAULT 15 NOT NULL,
    labels jsonb DEFAULT '{}'::jsonb NOT NULL,
    form_values jsonb DEFAULT '{}'::jsonb NOT NULL,
    raw_toml text DEFAULT ''::text NOT NULL,
    revision bigint DEFAULT 1 NOT NULL,
    created_by uuid,
    updated_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    secret_ciphertext bytea,
    has_secrets boolean DEFAULT false NOT NULL,
    CONSTRAINT monitoring_configs_interval_seconds_check CHECK (((interval_seconds >= 5) AND (interval_seconds <= 3600))),
    CONSTRAINT monitoring_configs_mode_check CHECK ((mode = ANY (ARRAY['form'::text, 'raw'::text]))),
    CONSTRAINT monitoring_configs_scope_kind_check CHECK ((scope_kind = ANY (ARRAY['workspace'::text, 'machine'::text, 'cluster'::text, 'app'::text])))
);

CREATE TABLE monitoring_dashboards (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    time_range text DEFAULT '1h'::text NOT NULL,
    refresh_seconds integer DEFAULT 0 NOT NULL,
    is_default boolean DEFAULT false NOT NULL,
    panels jsonb DEFAULT '[]'::jsonb NOT NULL,
    created_by uuid,
    updated_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    filters jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT monitoring_dashboards_refresh_seconds_check CHECK (((refresh_seconds >= 0) AND (refresh_seconds <= 3600)))
);

CREATE TABLE monitoring_settings (
    workspace_id uuid NOT NULL,
    retention_days integer DEFAULT 15 NOT NULL,
    default_interval_seconds integer DEFAULT 15 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT monitoring_settings_default_interval_seconds_check CHECK (((default_interval_seconds >= 5) AND (default_interval_seconds <= 3600))),
    CONSTRAINT monitoring_settings_retention_days_check CHECK (((retention_days >= 1) AND (retention_days <= 90)))
);

CREATE TABLE notification_preferences (
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    type text NOT NULL,
    enabled boolean NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE notifications (
    seq bigint NOT NULL,
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    recipient_user_id uuid NOT NULL,
    category text NOT NULL,
    type text NOT NULL,
    severity text NOT NULL,
    title text NOT NULL,
    body text DEFAULT ''::text NOT NULL,
    link text DEFAULT ''::text NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    event_id uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    read_at timestamp with time zone,
    CONSTRAINT notifications_severity_check CHECK ((severity = ANY (ARRAY['info'::text, 'success'::text, 'warning'::text, 'error'::text])))
);

CREATE TABLE object_agent_assignments (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    object_kind text NOT NULL,
    object_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    assigned_by uuid NOT NULL,
    autonomy_mode text DEFAULT 'auto'::text NOT NULL,
    alert_severities text[] DEFAULT ARRAY['critical'::text, 'warning'::text] NOT NULL,
    cooldown_seconds integer DEFAULT 300 NOT NULL,
    notify_on_action boolean DEFAULT true NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT object_agent_assignments_autonomy_mode_check CHECK ((autonomy_mode = ANY (ARRAY['auto'::text, 'observe'::text]))),
    CONSTRAINT object_agent_assignments_cooldown_seconds_check CHECK (((cooldown_seconds >= 0) AND (cooldown_seconds <= 86400))),
    CONSTRAINT object_agent_assignments_object_kind_check CHECK ((object_kind = ANY (ARRAY['machine'::text, 'cluster'::text, 'environment'::text, 'app'::text, 'project'::text])))
);

CREATE TABLE operation_journal (
    id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    run_id uuid,
    agent_id uuid,
    permission_point text NOT NULL,
    target_resource text NOT NULL,
    params_digest text NOT NULL,
    state text NOT NULL,
    requested_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    decided_by uuid,
    decided_at timestamp with time zone,
    result jsonb,
    external_evidence text,
    topic_id uuid,
    attempt_id uuid,
    app_id text DEFAULT ''::text NOT NULL,
    summary_key text DEFAULT ''::text NOT NULL,
    requested_by uuid,
    decided_by_role text,
    note text DEFAULT ''::text NOT NULL
);

CREATE TABLE password_resets (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    token_hash bytea NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    used_at timestamp with time zone
);

CREATE TABLE project_apps (
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    app_id text NOT NULL,
    linked_by uuid NOT NULL,
    linked_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE projects (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    deleted_at timestamp with time zone,
    avatar text DEFAULT ''::text NOT NULL,
    links jsonb DEFAULT '[]'::jsonb NOT NULL,
    archived_at timestamp with time zone,
    CONSTRAINT projects_avatar_shape CHECK (((avatar = ''::text) OR (avatar ~ '^(set:(agent|group|project):[a-z]+-[0-9]{2}-[a-z0-9-]+|icon:[a-z0-9-]+|emoji:.{1,32}|upload:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$'::text))),
    CONSTRAINT projects_links_is_array CHECK ((jsonb_typeof(links) = 'array'::text))
);

CREATE TABLE release_targets (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    release_id uuid NOT NULL,
    app_id uuid NOT NULL,
    environment_id uuid NOT NULL,
    cluster_id uuid NOT NULL,
    namespace text NOT NULL,
    state text DEFAULT 'pending'::text NOT NULL,
    health text DEFAULT 'unknown'::text NOT NULL,
    ingress text DEFAULT 'unknown'::text NOT NULL,
    detail text DEFAULT ''::text NOT NULL,
    app_version_id uuid,
    config_version integer,
    replicas integer DEFAULT 1 NOT NULL,
    workload jsonb DEFAULT '{}'::jsonb NOT NULL,
    evidence jsonb DEFAULT '{}'::jsonb NOT NULL,
    error jsonb,
    attempt integer DEFAULT 1 NOT NULL,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT release_targets_health_check CHECK ((health = ANY (ARRAY['unknown'::text, 'ready'::text, 'not_ready'::text]))),
    CONSTRAINT release_targets_ingress_check CHECK ((ingress = ANY (ARRAY['unknown'::text, 'ready'::text, 'not_ready'::text, 'not_configured'::text]))),
    CONSTRAINT release_targets_replicas_check CHECK ((replicas >= 0)),
    CONSTRAINT release_targets_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'deploying'::text, 'verifying'::text, 'succeeded'::text, 'failed'::text, 'unknown'::text, 'exited'::text])))
);

CREATE TABLE releases (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    app_id uuid NOT NULL,
    environment_id uuid NOT NULL,
    intent text NOT NULL,
    state text DEFAULT 'created'::text NOT NULL,
    app_version_id uuid NOT NULL,
    config_version integer NOT NULL,
    image_ref text NOT NULL,
    image_digest text NOT NULL,
    snapshot jsonb NOT NULL,
    snapshot_digest text NOT NULL,
    rollback_of_release_id uuid,
    retry_of_release_id uuid,
    reasons jsonb DEFAULT '[]'::jsonb NOT NULL,
    actor_kind text NOT NULL,
    actor_id uuid NOT NULL,
    agent_run_id uuid,
    trace_id text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT releases_actor_kind_check CHECK ((actor_kind = ANY (ARRAY['user'::text, 'agent'::text]))),
    CONSTRAINT releases_intent_check CHECK ((intent = ANY (ARRAY['deploy'::text, 'rollback'::text, 'retry_failed'::text]))),
    CONSTRAINT releases_state_check CHECK ((state = ANY (ARRAY['created'::text, 'deploying'::text, 'succeeded'::text, 'partial'::text, 'failed'::text])))
);

CREATE TABLE resource_samples (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    app_id uuid NOT NULL,
    environment_id uuid NOT NULL,
    cluster_id uuid NOT NULL,
    namespace text NOT NULL,
    observed_at timestamp with time zone NOT NULL,
    sampled_at timestamp with time zone,
    cpu_millicores integer,
    memory_bytes bigint,
    pods integer DEFAULT 0 NOT NULL,
    reason text DEFAULT ''::text NOT NULL,
    source text DEFAULT 'metrics.k8s.io'::text NOT NULL,
    CONSTRAINT resource_samples_values_or_reason CHECK ((((cpu_millicores IS NOT NULL) AND (memory_bytes IS NOT NULL) AND (reason = ''::text)) OR ((cpu_millicores IS NULL) AND (memory_bytes IS NULL) AND (reason <> ''::text))))
);

CREATE TABLE run_attempts (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    run_id uuid NOT NULL,
    attempt_no integer NOT NULL,
    state text DEFAULT 'leased'::text NOT NULL,
    daemon_instance text NOT NULL,
    machine_id uuid NOT NULL,
    tool text NOT NULL,
    tool_version text DEFAULT ''::text NOT NULL,
    model text DEFAULT ''::text NOT NULL,
    config_version integer NOT NULL,
    session_ref text DEFAULT ''::text NOT NULL,
    session_reuse text DEFAULT 'new'::text NOT NULL,
    dir_ref text DEFAULT ''::text NOT NULL,
    dir_reuse text DEFAULT 'new'::text NOT NULL,
    context_gap text DEFAULT ''::text NOT NULL,
    prefix_hash text DEFAULT ''::text NOT NULL,
    failure_stage text DEFAULT ''::text NOT NULL,
    retryable boolean DEFAULT false NOT NULL,
    continue_key text DEFAULT ''::text NOT NULL,
    usage jsonb,
    tool_calls jsonb,
    result jsonb,
    late_reports integer DEFAULT 0 NOT NULL,
    lease_expires_at timestamp with time zone,
    last_heartbeat_at timestamp with time zone,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    failure_reason text DEFAULT ''::text NOT NULL,
    failure_detail text DEFAULT ''::text NOT NULL,
    thinking_level text DEFAULT ''::text NOT NULL,
    fast_mode boolean DEFAULT false NOT NULL,
    model_service boolean DEFAULT false NOT NULL,
    slot_id text DEFAULT ''::text NOT NULL,
    CONSTRAINT run_attempts_dir_reuse_check CHECK ((dir_reuse = ANY (ARRAY['resumed'::text, 'recreated'::text, 'new'::text]))),
    CONSTRAINT run_attempts_failure_stage_check CHECK ((failure_stage = ANY (ARRAY[''::text, 'lease'::text, 'spawn'::text, 'tool'::text, 'auth'::text, 'context'::text, 'report'::text, 'reconcile'::text, 'unknown'::text]))),
    CONSTRAINT run_attempts_session_reuse_check CHECK ((session_reuse = ANY (ARRAY['resumed'::text, 'rebuilt'::text, 'new'::text]))),
    CONSTRAINT run_attempts_state_check CHECK ((state = ANY (ARRAY['leased'::text, 'running'::text, 'cancelled'::text, 'succeeded'::text, 'failed'::text, 'unknown'::text, 'abandoned'::text])))
);

CREATE TABLE run_contexts (
    workspace_id uuid NOT NULL,
    topic_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    tool text NOT NULL,
    session_ref text DEFAULT ''::text NOT NULL,
    session_updated_at timestamp with time zone,
    dir_ref text DEFAULT ''::text NOT NULL,
    dir_updated_at timestamp with time zone,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE run_inputs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    run_id uuid NOT NULL,
    work_item_id uuid NOT NULL,
    message_id uuid,
    watermark bigint NOT NULL,
    mode text DEFAULT 'queued'::text NOT NULL,
    state text DEFAULT 'delivered'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    consumed_at timestamp with time zone,
    CONSTRAINT run_inputs_mode_check CHECK ((mode = ANY (ARRAY['appended'::text, 'queued'::text]))),
    CONSTRAINT run_inputs_state_check CHECK ((state = ANY (ARRAY['delivered'::text, 'consumed'::text, 'requeued'::text])))
);

CREATE TABLE run_log_chunks (
    id bigint NOT NULL,
    workspace_id uuid NOT NULL,
    run_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    chunk_index bigint NOT NULL,
    stream text DEFAULT 'assistant'::text NOT NULL,
    content text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT run_log_chunks_stream_check CHECK ((stream = ANY (ARRAY['assistant'::text, 'thinking'::text, 'tool'::text, 'system'::text])))
);

CREATE TABLE runs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    topic_id uuid NOT NULL,
    round_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    machine_id uuid,
    work_item_id uuid NOT NULL,
    correlation_id text NOT NULL,
    trigger text NOT NULL,
    input_watermark bigint NOT NULL,
    origin_user_id uuid NOT NULL,
    config_version integer NOT NULL,
    state text DEFAULT 'queued'::text NOT NULL,
    waiting_reason text DEFAULT ''::text NOT NULL,
    attempt_count integer DEFAULT 0 NOT NULL,
    current_attempt_id uuid,
    next_attempt_at timestamp with time zone,
    failure_stage text DEFAULT ''::text NOT NULL,
    retryable boolean DEFAULT false NOT NULL,
    continue_key text DEFAULT ''::text NOT NULL,
    result_outcome text DEFAULT ''::text NOT NULL,
    result_message_id uuid,
    usage jsonb,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    failure_reason text DEFAULT ''::text NOT NULL,
    failure_detail text DEFAULT ''::text NOT NULL,
    cancel_requested_at timestamp with time zone,
    cancel_requested_by uuid,
    target_slot_id text DEFAULT ''::text NOT NULL,
    attempted_slot_ids text[] DEFAULT '{}'::text[] NOT NULL,
    CONSTRAINT runs_result_outcome_check CHECK ((result_outcome = ANY (ARRAY[''::text, 'replied'::text, 'no_reply'::text]))),
    CONSTRAINT runs_state_check CHECK ((state = ANY (ARRAY['queued'::text, 'leased'::text, 'running'::text, 'waiting'::text, 'cancelled'::text, 'succeeded'::text, 'failed'::text, 'unknown'::text]))),
    CONSTRAINT runs_trigger_check CHECK ((trigger = ANY (ARRAY['mention'::text, 'direct'::text, 'group_first'::text, 'group_handoff'::text, 'free'::text, 'automation'::text, 'start'::text, 'schedule'::text])))
);

CREATE TABLE secrets (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    purpose text DEFAULT ''::text NOT NULL,
    key_hint text DEFAULT ''::text NOT NULL,
    ciphertext bytea NOT NULL,
    key_version integer DEFAULT 1 NOT NULL,
    secret_version integer DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    cleared_at timestamp with time zone
);

CREATE TABLE sessions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    token_hash bytea NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    revoked_at timestamp with time zone,
    last_seen_at timestamp with time zone DEFAULT now() NOT NULL,
    revoked_reason text
);

CREATE TABLE shell_frames (
    seq bigint NOT NULL,
    session_id uuid NOT NULL,
    direction text NOT NULL,
    stream text NOT NULL,
    payload bytea NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT shell_frames_direction_check CHECK ((direction = ANY (ARRAY['in'::text, 'out'::text]))),
    CONSTRAINT shell_frames_stream_check CHECK ((stream = ANY (ARRAY['stdin'::text, 'stdout'::text, 'stderr'::text, 'resize'::text, 'eof'::text])))
);

CREATE TABLE shell_sessions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    created_by uuid NOT NULL,
    actor_kind text DEFAULT 'user'::text NOT NULL,
    actor_id text DEFAULT ''::text NOT NULL,
    target_kind text NOT NULL,
    machine_id uuid NOT NULL,
    cluster_id uuid,
    namespace text,
    pod_name text,
    container text,
    command text DEFAULT ''::text NOT NULL,
    term text DEFAULT ''::text NOT NULL,
    tty boolean DEFAULT true NOT NULL,
    cols integer DEFAULT 0 NOT NULL,
    rows integer DEFAULT 0 NOT NULL,
    state text DEFAULT 'queued'::text NOT NULL,
    close_reason text,
    exit_code integer,
    error_code text,
    error_detail text,
    client_addr text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    claimed_at timestamp with time zone,
    last_seen_at timestamp with time zone,
    reader_seen_at timestamp with time zone,
    closed_at timestamp with time zone,
    expires_at timestamp with time zone NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    CONSTRAINT shell_sessions_actor_kind_check CHECK ((actor_kind = ANY (ARRAY['user'::text, 'agent'::text]))),
    CONSTRAINT shell_sessions_state_check CHECK ((state = ANY (ARRAY['queued'::text, 'claimed'::text, 'closed'::text]))),
    CONSTRAINT shell_sessions_target_kind_check CHECK ((target_kind = ANY (ARRAY['machine'::text, 'pod'::text])))
);

CREATE TABLE skill_versions (
    workspace_id uuid NOT NULL,
    skill_id uuid NOT NULL,
    version integer NOT NULL,
    content text NOT NULL,
    created_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE skills (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    created_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    deleted_at timestamp with time zone,
    source text DEFAULT 'manual'::text NOT NULL,
    origin jsonb DEFAULT '{}'::jsonb NOT NULL,
    auto_update boolean DEFAULT false NOT NULL,
    last_synced_at timestamp with time zone,
    last_sync_status text DEFAULT ''::text NOT NULL,
    last_sync_error text DEFAULT ''::text NOT NULL,
    is_builtin boolean DEFAULT false NOT NULL,
    builtin_key text DEFAULT ''::text NOT NULL,
    CONSTRAINT skills_auto_update_source CHECK (((NOT auto_update) OR (source = ANY (ARRAY['repo'::text, 'runtime'::text])))),
    CONSTRAINT skills_last_sync_status_check CHECK ((last_sync_status = ANY (ARRAY[''::text, 'ok'::text, 'failed'::text]))),
    CONSTRAINT skills_source_check CHECK ((source = ANY (ARRAY['manual'::text, 'repo'::text, 'runtime'::text, 'builtin'::text])))
);

CREATE TABLE topic_agent_state (
    workspace_id uuid NOT NULL,
    topic_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    last_processed_sequence bigint DEFAULT 0 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE topic_conclusions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    parent_topic_id uuid NOT NULL,
    child_topic_id uuid NOT NULL,
    body text NOT NULL,
    child_status text NOT NULL,
    message_id uuid,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE topic_handoffs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    topic_id uuid NOT NULL,
    from_agent_id uuid NOT NULL,
    to_agent_id uuid NOT NULL,
    source_run_id uuid,
    note text DEFAULT ''::text NOT NULL,
    message_id uuid,
    dedupe_key text NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    decision_id uuid
);

CREATE TABLE topic_message_attachments (
    workspace_id uuid NOT NULL,
    message_id uuid NOT NULL,
    file_id uuid NOT NULL,
    status text DEFAULT 'attached'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT topic_message_attachments_status_check CHECK ((status = ANY (ARRAY['attached'::text, 'removed'::text])))
);

CREATE TABLE topic_messages (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    topic_id uuid NOT NULL,
    sequence bigint NOT NULL,
    round_id uuid,
    author_kind text NOT NULL,
    author_id text NOT NULL,
    caused_by uuid,
    body_format text NOT NULL,
    body text DEFAULT ''::text NOT NULL,
    mentions uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    state text DEFAULT 'pending'::text NOT NULL,
    meta jsonb DEFAULT '{}'::jsonb NOT NULL,
    dedupe_key text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT topic_messages_author_kind_check CHECK ((author_kind = ANY (ARRAY['user'::text, 'agent'::text, 'system'::text]))),
    CONSTRAINT topic_messages_body_format_check CHECK ((body_format = ANY (ARRAY['markdown'::text, 'code'::text, 'attachment_only'::text]))),
    CONSTRAINT topic_messages_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'delivered'::text, 'processed'::text, 'failed'::text])))
);

CREATE TABLE topic_participants (
    workspace_id uuid NOT NULL,
    topic_id uuid NOT NULL,
    participant_kind text NOT NULL,
    participant_id uuid NOT NULL,
    role text DEFAULT 'member'::text NOT NULL,
    added_by uuid NOT NULL,
    added_at timestamp with time zone DEFAULT now() NOT NULL,
    removed_at timestamp with time zone,
    CONSTRAINT topic_participants_participant_kind_check CHECK ((participant_kind = ANY (ARRAY['user'::text, 'agent'::text]))),
    CONSTRAINT topic_participants_role_check CHECK ((role = ANY (ARRAY['owner'::text, 'member'::text])))
);

CREATE TABLE topic_rounds (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    topic_id uuid NOT NULL,
    state text NOT NULL,
    mode text NOT NULL,
    trigger_message_id uuid,
    opened_at timestamp with time zone DEFAULT now() NOT NULL,
    opened_by uuid,
    ended_at timestamp with time zone,
    ended_by uuid,
    end_in_flight integer DEFAULT 0 NOT NULL,
    end_cancelled integer DEFAULT 0 NOT NULL,
    watermark bigint DEFAULT 0 NOT NULL,
    silent_watermark bigint DEFAULT 0 NOT NULL,
    CONSTRAINT topic_rounds_mode_check CHECK ((mode = ANY (ARRAY['directed'::text, 'free'::text]))),
    CONSTRAINT topic_rounds_state_check CHECK ((state = ANY (ARRAY['open'::text, 'ended'::text])))
);

CREATE TABLE topic_routing_decisions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    topic_id uuid NOT NULL,
    round_id uuid,
    source_run_id uuid,
    from_agent_id uuid NOT NULL,
    rule_id text NOT NULL,
    outcome text DEFAULT ''::text NOT NULL,
    action text NOT NULL,
    target_agent_ids uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    decided_by text NOT NULL,
    input_digest text DEFAULT ''::text NOT NULL,
    input_text jsonb,
    reason text DEFAULT ''::text NOT NULL,
    dedupe_key text NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    automation_id uuid,
    workflow_run_id uuid,
    CONSTRAINT topic_routing_decisions_action_check CHECK ((action = ANY (ARRAY['handoff'::text, 'choose'::text, 'end'::text, 'automation'::text]))),
    CONSTRAINT topic_routing_decisions_decided_by_check CHECK ((decided_by = ANY (ARRAY['agent'::text, 'model'::text, 'rule'::text])))
);

CREATE TABLE topic_work_items (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    topic_id uuid NOT NULL,
    round_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    source_event_key text NOT NULL,
    triggers text[] DEFAULT '{}'::text[] NOT NULL,
    trigger_message_id uuid,
    trigger_handoff_id uuid,
    input_watermark bigint NOT NULL,
    origin_user_id uuid NOT NULL,
    state text DEFAULT 'pending'::text NOT NULL,
    outcome text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    claimed_at timestamp with time zone,
    completed_at timestamp with time zone,
    CONSTRAINT topic_work_items_outcome_check CHECK ((outcome = ANY (ARRAY[''::text, 'replied'::text, 'no_reply'::text, 'failed'::text]))),
    CONSTRAINT topic_work_items_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'claimed'::text, 'completed'::text, 'cancelled'::text])))
);

CREATE TABLE topics (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    parent_topic_id uuid,
    title text NOT NULL,
    visibility text NOT NULL,
    mode text NOT NULL,
    status text DEFAULT 'todo'::text NOT NULL,
    owner_kind text NOT NULL,
    owner_id uuid NOT NULL,
    project_id uuid,
    group_id uuid,
    group_name text DEFAULT ''::text NOT NULL,
    group_prompt text DEFAULT ''::text NOT NULL,
    group_first_handler_id uuid,
    group_roster uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    background text DEFAULT ''::text NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    last_message_sequence bigint DEFAULT 0 NOT NULL,
    deleted_at timestamp with time zone,
    pinned_at timestamp with time zone,
    archived_at timestamp with time zone,
    automation_id uuid,
    group_routing_rules jsonb DEFAULT '[]'::jsonb NOT NULL,
    hidden boolean DEFAULT false NOT NULL,
    started_at timestamp with time zone,
    started_by uuid,
    creator_kind text DEFAULT 'user'::text NOT NULL,
    creator_id uuid NOT NULL,
    CONSTRAINT topics_creator_kind_check CHECK ((creator_kind = ANY (ARRAY['user'::text, 'agent'::text]))),
    CONSTRAINT topics_mode_check CHECK ((mode = ANY (ARRAY['directed'::text, 'free'::text]))),
    CONSTRAINT topics_owner_kind_check CHECK ((owner_kind = ANY (ARRAY['user'::text, 'agent'::text]))),
    CONSTRAINT topics_status_check CHECK ((status = ANY (ARRAY['todo'::text, 'in_progress'::text, 'awaiting_feedback'::text, 'done'::text, 'cancelled'::text]))),
    CONSTRAINT topics_visibility_check CHECK ((visibility = ANY (ARRAY['public'::text, 'private'::text])))
);

CREATE TABLE user_identities (
    provider text NOT NULL,
    provider_user_id text NOT NULL,
    user_id uuid NOT NULL,
    email text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT user_identities_provider_check CHECK ((provider = ANY (ARRAY['github'::text, 'gitlab'::text, 'google'::text])))
);

CREATE TABLE users (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    email text NOT NULL,
    display_name text NOT NULL,
    locale text DEFAULT 'en'::text NOT NULL,
    timezone text DEFAULT 'UTC'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    password_hash text,
    avatar_color text,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    disabled_at timestamp with time zone,
    avatar text DEFAULT ''::text NOT NULL,
    CONSTRAINT users_avatar_shape CHECK (((avatar = ''::text) OR (avatar ~ '^(set:(agent|group|project):[a-z]+-[0-9]{2}-[a-z0-9-]+|icon:[a-z0-9-]+|emoji:.{1,32})$'::text))),
    CONSTRAINT users_locale_check CHECK ((locale = ANY (ARRAY['zh-CN'::text, 'en'::text])))
);

CREATE TABLE work_group_members (
    workspace_id uuid NOT NULL,
    group_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    added_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE work_groups (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    group_prompt text DEFAULT ''::text NOT NULL,
    first_handler_agent_id uuid,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    deleted_at timestamp with time zone,
    avatar text DEFAULT ''::text NOT NULL,
    routing_rules jsonb DEFAULT '[]'::jsonb NOT NULL,
    archived_at timestamp with time zone,
    CONSTRAINT work_groups_avatar_shape CHECK (((avatar = ''::text) OR (avatar ~ '^(set:(agent|group|project):[a-z]+-[0-9]{2}-[a-z0-9-]+|icon:[a-z0-9-]+|emoji:.{1,32}|upload:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$'::text)))
);

CREATE TABLE workflow_event_fires (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    workflow_id uuid NOT NULL,
    event_key text NOT NULL,
    event text NOT NULL,
    topic_id uuid,
    run_id uuid,
    status text DEFAULT 'started'::text NOT NULL,
    reason text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT workflow_event_fires_status_check CHECK ((status = ANY (ARRAY['started'::text, 'skipped_active'::text, 'skipped_round_ended'::text, 'skipped_identity'::text, 'failed'::text])))
);

CREATE TABLE workflow_run_steps (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    run_id uuid NOT NULL,
    step_id text NOT NULL,
    parent_step_id text DEFAULT ''::text NOT NULL,
    kind text NOT NULL,
    status text DEFAULT 'running'::text NOT NULL,
    iteration integer DEFAULT 0 NOT NULL,
    input text DEFAULT ''::text NOT NULL,
    output text DEFAULT ''::text NOT NULL,
    error text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    decision_id uuid,
    work_item_id uuid,
    CONSTRAINT workflow_run_steps_status_check CHECK ((status = ANY (ARRAY['running'::text, 'succeeded'::text, 'failed'::text, 'skipped'::text])))
);

CREATE TABLE workflow_runs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    workflow_id uuid NOT NULL,
    status text DEFAULT 'queued'::text NOT NULL,
    trigger text DEFAULT 'manual'::text NOT NULL,
    input text DEFAULT ''::text NOT NULL,
    output text DEFAULT ''::text NOT NULL,
    error text DEFAULT ''::text NOT NULL,
    created_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    topic_id uuid,
    definition_version integer DEFAULT 0 NOT NULL,
    definition jsonb DEFAULT '{}'::jsonb NOT NULL,
    detached_at timestamp with time zone,
    CONSTRAINT workflow_runs_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'running'::text, 'succeeded'::text, 'failed'::text, 'cancelled'::text]))),
    CONSTRAINT workflow_runs_trigger_check CHECK ((trigger = ANY (ARRAY['manual'::text, 'schedule'::text, 'event'::text, 'handoff'::text])))
);

CREATE TABLE workflows (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    work_group_id uuid,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    icon text DEFAULT 'sparkles'::text NOT NULL,
    color text DEFAULT 'terra'::text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    trigger jsonb DEFAULT '{"kind": "manual"}'::jsonb NOT NULL,
    steps jsonb DEFAULT '[]'::jsonb NOT NULL,
    next_run_at timestamp with time zone,
    last_run_at timestamp with time zone,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    deleted_at timestamp with time zone,
    hide_topic boolean DEFAULT false NOT NULL,
    archived_at timestamp with time zone
);

CREATE TABLE workspace_build_machines (
    workspace_id uuid NOT NULL,
    machine_id uuid NOT NULL,
    "position" integer NOT NULL,
    assigned_at timestamp with time zone,
    CONSTRAINT workspace_build_machines_position_check CHECK (("position" >= 0))
);

CREATE TABLE workspace_build_targets (
    workspace_id uuid NOT NULL,
    updated_by uuid NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    strategy text DEFAULT 'auto'::text NOT NULL,
    CONSTRAINT workspace_build_targets_strategy_check CHECK ((strategy = ANY (ARRAY['auto'::text, 'round_robin'::text, 'preferred'::text])))
);

CREATE TABLE workspace_deletions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    state text NOT NULL,
    requested_by uuid NOT NULL,
    requested_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    impact jsonb DEFAULT '{}'::jsonb NOT NULL,
    blockers jsonb DEFAULT '[]'::jsonb NOT NULL,
    results jsonb DEFAULT '[]'::jsonb NOT NULL,
    detail text DEFAULT ''::text NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT workspace_deletions_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'running'::text, 'succeeded'::text, 'blocked'::text, 'failed'::text])))
);

CREATE TABLE workspace_invitations (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    email text,
    role text NOT NULL,
    token_hash bytea NOT NULL,
    invited_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    accepted_at timestamp with time zone,
    accepted_user_id uuid,
    revoked_at timestamp with time zone,
    role_id uuid,
    CONSTRAINT workspace_invitations_role_check CHECK ((role = ANY (ARRAY['superadmin'::text, 'admin'::text, 'member'::text])))
);

CREATE TABLE workspace_links (
    workspace_id uuid NOT NULL,
    url text NOT NULL,
    created_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE workspace_members (
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    role text NOT NULL,
    app_ids text[] DEFAULT '{}'::text[] NOT NULL,
    joined_at timestamp with time zone DEFAULT now() NOT NULL,
    removed_at timestamp with time zone,
    version integer DEFAULT 1 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    role_id uuid,
    CONSTRAINT workspace_members_custom_role_member_only CHECK (((role_id IS NULL) OR (role = 'member'::text))),
    CONSTRAINT workspace_members_role_check CHECK ((role = ANY (ARRAY['superadmin'::text, 'admin'::text, 'member'::text])))
);

CREATE TABLE workspace_model_quota_members (
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    token_limit bigint NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT workspace_model_quota_members_token_limit_check CHECK ((token_limit >= 0))
);

CREATE TABLE workspace_model_quotas (
    workspace_id uuid NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    mode text DEFAULT 'per_member'::text NOT NULL,
    period text DEFAULT 'month'::text NOT NULL,
    token_limit bigint DEFAULT 0 NOT NULL,
    updated_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT workspace_model_quotas_mode_check CHECK ((mode = ANY (ARRAY['per_member'::text, 'shared'::text]))),
    CONSTRAINT workspace_model_quotas_period_check CHECK ((period = ANY (ARRAY['day'::text, 'week'::text, 'month'::text]))),
    CONSTRAINT workspace_model_quotas_token_limit_check CHECK ((token_limit >= 0))
);

CREATE TABLE workspace_model_services (
    workspace_id uuid NOT NULL,
    base_url text NOT NULL,
    api text DEFAULT 'openai-completions'::text NOT NULL,
    models jsonb DEFAULT '[]'::jsonb NOT NULL,
    default_model text DEFAULT ''::text NOT NULL,
    secret_id uuid,
    updated_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT workspace_model_services_api_check CHECK ((api = ANY (ARRAY['openai-completions'::text, 'openai-responses'::text, 'anthropic-messages'::text])))
);

CREATE TABLE workspace_repo_caches (
    workspace_id uuid NOT NULL,
    repo_id uuid NOT NULL,
    machine_id uuid NOT NULL,
    worktree_count integer DEFAULT 0 NOT NULL,
    last_used_at timestamp with time zone,
    reported_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT workspace_repo_caches_worktree_count_check CHECK ((worktree_count >= 0))
);

CREATE TABLE workspace_repos (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    url text NOT NULL,
    name text NOT NULL,
    default_branch text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE workspace_roles (
    id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    permission_points text[] DEFAULT '{}'::text[] NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE workspaces (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    deleted_at timestamp with time zone,
    version integer DEFAULT 1 NOT NULL,
    deletion_state text DEFAULT 'active'::text NOT NULL,
    settings jsonb DEFAULT '{}'::jsonb NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT workspaces_deletion_state_check CHECK ((deletion_state = ANY (ARRAY['active'::text, 'pending'::text, 'deleting'::text, 'deleted'::text, 'failed'::text])))
);
-- Sequences

CREATE SEQUENCE audit_log_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

CREATE SEQUENCE log_entries_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

CREATE SEQUENCE metric_series_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

CREATE SEQUENCE notifications_seq_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

CREATE SEQUENCE run_log_chunks_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

CREATE SEQUENCE shell_frames_seq_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE audit_log_id_seq OWNED BY audit_log.id;

ALTER SEQUENCE log_entries_id_seq OWNED BY log_entries.id;

ALTER SEQUENCE metric_series_id_seq OWNED BY metric_series.id;

ALTER SEQUENCE notifications_seq_seq OWNED BY notifications.seq;

ALTER SEQUENCE run_log_chunks_id_seq OWNED BY run_log_chunks.id;

ALTER SEQUENCE shell_frames_seq_seq OWNED BY shell_frames.seq;
-- Primary, unique and check constraints

ALTER TABLE ONLY audit_log ALTER COLUMN id SET DEFAULT nextval('audit_log_id_seq'::regclass);

ALTER TABLE ONLY log_entries ALTER COLUMN id SET DEFAULT nextval('log_entries_id_seq'::regclass);

ALTER TABLE ONLY metric_series ALTER COLUMN id SET DEFAULT nextval('metric_series_id_seq'::regclass);

ALTER TABLE ONLY notifications ALTER COLUMN seq SET DEFAULT nextval('notifications_seq_seq'::regclass);

ALTER TABLE ONLY run_log_chunks ALTER COLUMN id SET DEFAULT nextval('run_log_chunks_id_seq'::regclass);

ALTER TABLE ONLY shell_frames ALTER COLUMN seq SET DEFAULT nextval('shell_frames_seq_seq'::regclass);

ALTER TABLE ONLY agent_action_records
    ADD CONSTRAINT agent_action_records_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agent_config_versions
    ADD CONSTRAINT agent_config_versions_pkey PRIMARY KEY (agent_id, version);

ALTER TABLE ONLY agent_ops_incidents
    ADD CONSTRAINT agent_ops_incidents_pkey PRIMARY KEY (id);

ALTER TABLE ONLY agent_permission_grants
    ADD CONSTRAINT agent_permission_grants_pkey PRIMARY KEY (agent_id, user_id);

ALTER TABLE ONLY agent_runtime_slot_states
    ADD CONSTRAINT agent_runtime_slot_states_pkey PRIMARY KEY (agent_id, slot_id);

ALTER TABLE ONLY agents
    ADD CONSTRAINT agents_pkey PRIMARY KEY (id);

ALTER TABLE ONLY alert_channels
    ADD CONSTRAINT alert_channels_pkey PRIMARY KEY (id);

ALTER TABLE ONLY alert_deliveries
    ADD CONSTRAINT alert_deliveries_pkey PRIMARY KEY (id);

ALTER TABLE ONLY alert_event_activities
    ADD CONSTRAINT alert_event_activities_pkey PRIMARY KEY (id);

ALTER TABLE ONLY alert_events
    ADD CONSTRAINT alert_events_pkey PRIMARY KEY (id);

ALTER TABLE ONLY alert_rule_states
    ADD CONSTRAINT alert_rule_states_pkey PRIMARY KEY (rule_id, fingerprint);

ALTER TABLE ONLY alert_rules
    ADD CONSTRAINT alert_rules_pkey PRIMARY KEY (id);

ALTER TABLE ONLY alert_silences
    ADD CONSTRAINT alert_silences_pkey PRIMARY KEY (id);

ALTER TABLE ONLY alert_subscriptions
    ADD CONSTRAINT alert_subscriptions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY app_build_logs
    ADD CONSTRAINT app_build_logs_pkey PRIMARY KEY (build_id, seq);

ALTER TABLE ONLY app_builds
    ADD CONSTRAINT app_builds_pkey PRIMARY KEY (id);

ALTER TABLE ONLY app_deploys
    ADD CONSTRAINT app_deploys_pkey PRIMARY KEY (id);

ALTER TABLE ONLY app_env_changes
    ADD CONSTRAINT app_env_changes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY app_env_configs
    ADD CONSTRAINT app_env_configs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY app_env_configs
    ADD CONSTRAINT app_env_configs_workspace_id_app_id_environment_id_config_v_key UNIQUE (workspace_id, app_id, environment_id, config_version);

ALTER TABLE ONLY app_env_replica_baselines
    ADD CONSTRAINT app_env_replica_baselines_pkey PRIMARY KEY (workspace_id, app_id, environment_id, cluster_id);

ALTER TABLE ONLY app_environment_scopes
    ADD CONSTRAINT app_environment_scopes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY app_environment_scopes
    ADD CONSTRAINT app_environment_scopes_workspace_id_app_id_environment_id_key UNIQUE (workspace_id, app_id, environment_id);

ALTER TABLE ONLY app_versions
    ADD CONSTRAINT app_versions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY apps
    ADD CONSTRAINT apps_pkey PRIMARY KEY (id);

ALTER TABLE ONLY audit_log
    ADD CONSTRAINT audit_log_pkey PRIMARY KEY (id);

ALTER TABLE ONLY automation_run_nodes
    ADD CONSTRAINT automation_run_nodes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY automation_runs
    ADD CONSTRAINT automation_runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY automation_schedules
    ADD CONSTRAINT automation_schedules_pkey PRIMARY KEY (automation_id);

ALTER TABLE ONLY automation_tokens
    ADD CONSTRAINT automation_tokens_pkey PRIMARY KEY (id);

ALTER TABLE ONLY automation_tokens
    ADD CONSTRAINT automation_tokens_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY automation_trigger_fires
    ADD CONSTRAINT automation_trigger_fires_pkey PRIMARY KEY (schedule_id, scheduled_for);

ALTER TABLE ONLY automation_versions
    ADD CONSTRAINT automation_versions_pkey PRIMARY KEY (automation_id, version);

ALTER TABLE ONLY automations
    ADD CONSTRAINT automations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY certificates
    ADD CONSTRAINT certificates_pkey PRIMARY KEY (id);

ALTER TABLE ONLY cli_login_codes
    ADD CONSTRAINT cli_login_codes_code_hash_key UNIQUE (code_hash);

ALTER TABLE ONLY cli_login_codes
    ADD CONSTRAINT cli_login_codes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY cluster_nodes
    ADD CONSTRAINT cluster_nodes_cluster_id_name_key UNIQUE (cluster_id, name);

ALTER TABLE ONLY cluster_nodes
    ADD CONSTRAINT cluster_nodes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY clusters
    ADD CONSTRAINT clusters_pkey PRIMARY KEY (id);

ALTER TABLE ONLY connections
    ADD CONSTRAINT connections_pkey PRIMARY KEY (id);

ALTER TABLE ONLY deployment_targets
    ADD CONSTRAINT deployment_targets_pkey PRIMARY KEY (id);

ALTER TABLE ONLY deployment_targets
    ADD CONSTRAINT deployment_targets_workspace_id_app_id_environment_id_clust_key UNIQUE (workspace_id, app_id, environment_id, cluster_id);

ALTER TABLE ONLY email_login_codes
    ADD CONSTRAINT email_login_codes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY environment_clusters
    ADD CONSTRAINT environment_clusters_environment_id_cluster_id_key UNIQUE (environment_id, cluster_id);

ALTER TABLE ONLY environment_clusters
    ADD CONSTRAINT environment_clusters_pkey PRIMARY KEY (id);

ALTER TABLE ONLY environments
    ADD CONSTRAINT environments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY environments
    ADD CONSTRAINT environments_workspace_id_name_key UNIQUE (workspace_id, name);

ALTER TABLE ONLY event_journal
    ADD CONSTRAINT event_journal_pkey PRIMARY KEY (workspace_id, sequence);

ALTER TABLE ONLY event_journal
    ADD CONSTRAINT event_journal_workspace_id_event_id_key UNIQUE (workspace_id, event_id);

ALTER TABLE ONLY field_definitions
    ADD CONSTRAINT field_definitions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY field_values
    ADD CONSTRAINT field_values_pkey PRIMARY KEY (workspace_id, resource_kind, resource_id, field_id);

ALTER TABLE ONLY files
    ADD CONSTRAINT files_pkey PRIMARY KEY (id);

ALTER TABLE ONLY idempotency_keys
    ADD CONSTRAINT idempotency_keys_pkey PRIMARY KEY (scope, scope_id, idempotency_key);

ALTER TABLE ONLY infra_operation_logs
    ADD CONSTRAINT infra_operation_logs_pkey PRIMARY KEY (operation_id, seq);

ALTER TABLE ONLY infra_operation_steps
    ADD CONSTRAINT infra_operation_steps_operation_id_seq_key UNIQUE (operation_id, seq);

ALTER TABLE ONLY infra_operation_steps
    ADD CONSTRAINT infra_operation_steps_pkey PRIMARY KEY (id);

ALTER TABLE ONLY infra_operations
    ADD CONSTRAINT infra_operations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY ingress_routes
    ADD CONSTRAINT ingress_routes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY log_collector_cursors
    ADD CONSTRAINT log_collector_cursors_pkey PRIMARY KEY (workspace_id, cluster_id, namespace, pod, container);

ALTER TABLE ONLY log_entries
    ADD CONSTRAINT log_entries_pkey PRIMARY KEY (ts, id);

ALTER TABLE ONLY machine_connect_tokens
    ADD CONSTRAINT machine_connect_tokens_pkey PRIMARY KEY (id);

ALTER TABLE ONLY machine_connect_tokens
    ADD CONSTRAINT machine_connect_tokens_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY machine_credentials
    ADD CONSTRAINT machine_credentials_pkey PRIMARY KEY (id);

ALTER TABLE ONLY machine_credentials
    ADD CONSTRAINT machine_credentials_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY machine_tool_quotas
    ADD CONSTRAINT machine_tool_quotas_pkey PRIMARY KEY (workspace_id, machine_id, tool);

ALTER TABLE ONLY machine_update_operations
    ADD CONSTRAINT machine_update_operations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY machines
    ADD CONSTRAINT machines_pkey PRIMARY KEY (id);

ALTER TABLE ONLY metric_samples
    ADD CONSTRAINT metric_samples_pkey PRIMARY KEY (ts, series_id);

ALTER TABLE ONLY metric_series
    ADD CONSTRAINT metric_series_pkey PRIMARY KEY (id);

ALTER TABLE ONLY metric_series
    ADD CONSTRAINT metric_series_workspace_id_fingerprint_key UNIQUE (workspace_id, fingerprint);

ALTER TABLE ONLY monitoring_configs
    ADD CONSTRAINT monitoring_configs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY monitoring_dashboards
    ADD CONSTRAINT monitoring_dashboards_pkey PRIMARY KEY (id);

ALTER TABLE ONLY monitoring_settings
    ADD CONSTRAINT monitoring_settings_pkey PRIMARY KEY (workspace_id);

ALTER TABLE ONLY notification_preferences
    ADD CONSTRAINT notification_preferences_pkey PRIMARY KEY (workspace_id, user_id, type);

ALTER TABLE ONLY notifications
    ADD CONSTRAINT notifications_id_key UNIQUE (id);

ALTER TABLE ONLY notifications
    ADD CONSTRAINT notifications_pkey PRIMARY KEY (seq);

ALTER TABLE ONLY notifications
    ADD CONSTRAINT notifications_workspace_id_recipient_user_id_event_id_key UNIQUE (workspace_id, recipient_user_id, event_id);

ALTER TABLE ONLY object_agent_assignments
    ADD CONSTRAINT object_agent_assignments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY object_agent_assignments
    ADD CONSTRAINT object_agent_assignments_workspace_id_object_kind_object_id_key UNIQUE (workspace_id, object_kind, object_id);

ALTER TABLE ONLY operation_journal
    ADD CONSTRAINT operation_journal_pkey PRIMARY KEY (id);

ALTER TABLE ONLY password_resets
    ADD CONSTRAINT password_resets_pkey PRIMARY KEY (id);

ALTER TABLE ONLY password_resets
    ADD CONSTRAINT password_resets_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY project_apps
    ADD CONSTRAINT project_apps_pkey PRIMARY KEY (project_id, app_id);

ALTER TABLE ONLY projects
    ADD CONSTRAINT projects_pkey PRIMARY KEY (id);

ALTER TABLE ONLY release_targets
    ADD CONSTRAINT release_targets_pkey PRIMARY KEY (id);

ALTER TABLE ONLY release_targets
    ADD CONSTRAINT release_targets_release_id_cluster_id_key UNIQUE (release_id, cluster_id);

ALTER TABLE ONLY releases
    ADD CONSTRAINT releases_pkey PRIMARY KEY (id);

ALTER TABLE ONLY resource_samples
    ADD CONSTRAINT resource_samples_pkey PRIMARY KEY (id);

ALTER TABLE ONLY run_attempts
    ADD CONSTRAINT run_attempts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY run_attempts
    ADD CONSTRAINT run_attempts_run_id_attempt_no_key UNIQUE (run_id, attempt_no);

ALTER TABLE ONLY run_contexts
    ADD CONSTRAINT run_contexts_pkey PRIMARY KEY (workspace_id, topic_id, agent_id, tool);

ALTER TABLE ONLY run_inputs
    ADD CONSTRAINT run_inputs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY run_inputs
    ADD CONSTRAINT run_inputs_workspace_id_work_item_id_key UNIQUE (workspace_id, work_item_id);

ALTER TABLE ONLY run_log_chunks
    ADD CONSTRAINT run_log_chunks_attempt_id_chunk_index_key UNIQUE (attempt_id, chunk_index);

ALTER TABLE ONLY run_log_chunks
    ADD CONSTRAINT run_log_chunks_pkey PRIMARY KEY (id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY secrets
    ADD CONSTRAINT secrets_pkey PRIMARY KEY (id);

ALTER TABLE ONLY sessions
    ADD CONSTRAINT sessions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY sessions
    ADD CONSTRAINT sessions_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY shell_frames
    ADD CONSTRAINT shell_frames_pkey PRIMARY KEY (seq);

ALTER TABLE ONLY shell_sessions
    ADD CONSTRAINT shell_sessions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY skill_versions
    ADD CONSTRAINT skill_versions_pkey PRIMARY KEY (skill_id, version);

ALTER TABLE ONLY skills
    ADD CONSTRAINT skills_pkey PRIMARY KEY (id);

ALTER TABLE ONLY topic_agent_state
    ADD CONSTRAINT topic_agent_state_pkey PRIMARY KEY (workspace_id, topic_id, agent_id);

ALTER TABLE ONLY topic_conclusions
    ADD CONSTRAINT topic_conclusions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY topic_handoffs
    ADD CONSTRAINT topic_handoffs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY topic_handoffs
    ADD CONSTRAINT topic_handoffs_workspace_id_topic_id_dedupe_key_key UNIQUE (workspace_id, topic_id, dedupe_key);

ALTER TABLE ONLY topic_message_attachments
    ADD CONSTRAINT topic_message_attachments_pkey PRIMARY KEY (message_id, file_id);

ALTER TABLE ONLY topic_messages
    ADD CONSTRAINT topic_messages_pkey PRIMARY KEY (id);

ALTER TABLE ONLY topic_messages
    ADD CONSTRAINT topic_messages_workspace_id_topic_id_sequence_key UNIQUE (workspace_id, topic_id, sequence);

ALTER TABLE ONLY topic_participants
    ADD CONSTRAINT topic_participants_pkey PRIMARY KEY (workspace_id, topic_id, participant_kind, participant_id);

ALTER TABLE ONLY topic_rounds
    ADD CONSTRAINT topic_rounds_pkey PRIMARY KEY (id);

ALTER TABLE ONLY topic_routing_decisions
    ADD CONSTRAINT topic_routing_decisions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY topic_work_items
    ADD CONSTRAINT topic_work_items_pkey PRIMARY KEY (id);

ALTER TABLE ONLY topic_work_items
    ADD CONSTRAINT topic_work_items_workspace_id_topic_id_agent_id_source_even_key UNIQUE (workspace_id, topic_id, agent_id, source_event_key);

ALTER TABLE ONLY topics
    ADD CONSTRAINT topics_pkey PRIMARY KEY (id);

ALTER TABLE ONLY user_identities
    ADD CONSTRAINT user_identities_pkey PRIMARY KEY (provider, provider_user_id);

ALTER TABLE ONLY users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);

ALTER TABLE ONLY work_group_members
    ADD CONSTRAINT work_group_members_pkey PRIMARY KEY (group_id, agent_id);

ALTER TABLE ONLY work_groups
    ADD CONSTRAINT work_groups_pkey PRIMARY KEY (id);

ALTER TABLE ONLY workflow_event_fires
    ADD CONSTRAINT workflow_event_fires_pkey PRIMARY KEY (id);

ALTER TABLE ONLY workflow_event_fires
    ADD CONSTRAINT workflow_event_fires_workflow_id_event_key_key UNIQUE (workflow_id, event_key);

ALTER TABLE ONLY workflow_run_steps
    ADD CONSTRAINT workflow_run_steps_pkey PRIMARY KEY (id);

ALTER TABLE ONLY workflow_runs
    ADD CONSTRAINT workflow_runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY workflows
    ADD CONSTRAINT workflows_pkey PRIMARY KEY (id);

ALTER TABLE ONLY workspace_build_machines
    ADD CONSTRAINT workspace_build_machines_pkey PRIMARY KEY (workspace_id, machine_id);

ALTER TABLE ONLY workspace_build_machines
    ADD CONSTRAINT workspace_build_machines_workspace_id_position_key UNIQUE (workspace_id, "position");

ALTER TABLE ONLY workspace_build_targets
    ADD CONSTRAINT workspace_build_targets_pkey PRIMARY KEY (workspace_id);

ALTER TABLE ONLY workspace_deletions
    ADD CONSTRAINT workspace_deletions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY workspace_invitations
    ADD CONSTRAINT workspace_invitations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY workspace_invitations
    ADD CONSTRAINT workspace_invitations_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY workspace_links
    ADD CONSTRAINT workspace_links_pkey PRIMARY KEY (workspace_id, url);

ALTER TABLE ONLY workspace_members
    ADD CONSTRAINT workspace_members_pkey PRIMARY KEY (workspace_id, user_id);

ALTER TABLE ONLY workspace_model_quota_members
    ADD CONSTRAINT workspace_model_quota_members_pkey PRIMARY KEY (workspace_id, user_id);

ALTER TABLE ONLY workspace_model_quotas
    ADD CONSTRAINT workspace_model_quotas_pkey PRIMARY KEY (workspace_id);

ALTER TABLE ONLY workspace_model_services
    ADD CONSTRAINT workspace_model_services_pkey PRIMARY KEY (workspace_id);

ALTER TABLE ONLY workspace_repo_caches
    ADD CONSTRAINT workspace_repo_caches_pkey PRIMARY KEY (repo_id, machine_id);

ALTER TABLE ONLY workspace_repos
    ADD CONSTRAINT workspace_repos_pkey PRIMARY KEY (id);

ALTER TABLE ONLY workspace_repos
    ADD CONSTRAINT workspace_repos_workspace_id_url_key UNIQUE (workspace_id, url);

ALTER TABLE ONLY workspace_roles
    ADD CONSTRAINT workspace_roles_id_workspace_id_key UNIQUE (id, workspace_id);

ALTER TABLE ONLY workspace_roles
    ADD CONSTRAINT workspace_roles_pkey PRIMARY KEY (id);

ALTER TABLE ONLY workspaces
    ADD CONSTRAINT workspaces_pkey PRIMARY KEY (id);
-- Indexes

CREATE INDEX agent_action_records_incident ON agent_action_records USING btree (workspace_id, incident_id, created_at) WHERE (incident_id IS NOT NULL);

CREATE INDEX agent_action_records_ws_agent ON agent_action_records USING btree (workspace_id, agent_id, created_at DESC);

CREATE INDEX agent_action_records_ws_created ON agent_action_records USING btree (workspace_id, created_at DESC);

CREATE INDEX agent_action_records_ws_object ON agent_action_records USING btree (workspace_id, object_kind, object_id, created_at DESC) WHERE (object_id IS NOT NULL);

CREATE INDEX agent_config_versions_workspace ON agent_config_versions USING btree (workspace_id, created_at DESC);

CREATE UNIQUE INDEX agent_ops_incidents_active_alert ON agent_ops_incidents USING btree (workspace_id, alert_event_id) WHERE ((alert_event_id IS NOT NULL) AND (state = ANY (ARRAY['queued'::text, 'investigating'::text, 'acting'::text, 'awaiting_approval'::text])));

CREATE INDEX agent_ops_incidents_alert ON agent_ops_incidents USING btree (workspace_id, alert_event_id) WHERE (alert_event_id IS NOT NULL);

CREATE INDEX agent_ops_incidents_run ON agent_ops_incidents USING btree (workspace_id, run_id) WHERE (run_id IS NOT NULL);

CREATE INDEX agent_ops_incidents_topic ON agent_ops_incidents USING btree (workspace_id, topic_id) WHERE (topic_id IS NOT NULL);

CREATE INDEX agent_ops_incidents_ws_agent ON agent_ops_incidents USING btree (workspace_id, agent_id, state, created_at DESC);

CREATE INDEX agent_ops_incidents_ws_created ON agent_ops_incidents USING btree (workspace_id, created_at DESC);

CREATE INDEX agent_ops_incidents_ws_object ON agent_ops_incidents USING btree (workspace_id, object_kind, object_id, created_at DESC);

CREATE INDEX agent_permission_grants_user ON agent_permission_grants USING btree (workspace_id, user_id);

CREATE INDEX agent_runtime_slot_states_workspace ON agent_runtime_slot_states USING btree (workspace_id, agent_id);

CREATE INDEX agents_workspace ON agents USING btree (workspace_id, created_at DESC) WHERE (deleted_at IS NULL);

CREATE UNIQUE INDEX agents_workspace_name ON agents USING btree (workspace_id, lower(name)) WHERE ((deleted_at IS NULL) AND (archived_at IS NULL));

CREATE INDEX alert_channels_ws ON alert_channels USING btree (workspace_id, channel_type, enabled);

CREATE INDEX alert_deliveries_event ON alert_deliveries USING btree (event_id, sent_at DESC);

CREATE INDEX alert_event_activities_event ON alert_event_activities USING btree (event_id, created_at);

CREATE UNIQUE INDEX alert_events_active_fingerprint ON alert_events USING btree (workspace_id, fingerprint) WHERE (state = ANY (ARRAY['firing'::text, 'acknowledged'::text]));

CREATE INDEX alert_events_ws_scope ON alert_events USING btree (workspace_id, scope_kind, scope_id, started_at DESC);

CREATE INDEX alert_events_ws_state_started ON alert_events USING btree (workspace_id, state, started_at DESC);

CREATE INDEX alert_rule_states_ws ON alert_rule_states USING btree (workspace_id, rule_id);

CREATE UNIQUE INDEX alert_rules_builtin_unique ON alert_rules USING btree (workspace_id, scope_kind, COALESCE(scope_id, '00000000-0000-0000-0000-000000000000'::uuid), builtin_key) WHERE (is_builtin = true);

CREATE INDEX alert_rules_ws_enabled_eval ON alert_rules USING btree (workspace_id, enabled, last_eval_at NULLS FIRST);

CREATE INDEX alert_rules_ws_scope ON alert_rules USING btree (workspace_id, scope_kind, scope_id, enabled);

CREATE INDEX alert_silences_ws_window ON alert_silences USING btree (workspace_id, ends_at DESC) WHERE (expired_early_at IS NULL);

CREATE UNIQUE INDEX alert_subscriptions_unique ON alert_subscriptions USING btree (workspace_id, user_id, target_type, scope_kind, COALESCE(scope_id, '00000000-0000-0000-0000-000000000000'::uuid), COALESCE(rule_id, '00000000-0000-0000-0000-000000000000'::uuid));

CREATE INDEX alert_subscriptions_ws_user ON alert_subscriptions USING btree (workspace_id, user_id, enabled);

CREATE UNIQUE INDEX app_builds_machine_running ON app_builds USING btree (machine_id) WHERE (state = 'running'::text);

CREATE INDEX app_builds_origin_run ON app_builds USING btree (origin_run_id) WHERE (origin_run_id IS NOT NULL);

CREATE INDEX app_builds_queue ON app_builds USING btree (machine_id, state) WHERE (state = ANY (ARRAY['queued'::text, 'running'::text]));

CREATE INDEX app_builds_unbound_queue ON app_builds USING btree (workspace_id, created_at) WHERE ((state = 'queued'::text) AND (machine_id IS NULL));

CREATE INDEX app_builds_workspace ON app_builds USING btree (workspace_id, app_id, created_at DESC);

CREATE INDEX app_deploys_app_env ON app_deploys USING btree (workspace_id, app_id, environment_id, created_at DESC);

CREATE INDEX app_deploys_build ON app_deploys USING btree (build_id) WHERE (build_id IS NOT NULL);

CREATE INDEX app_env_changes_history ON app_env_changes USING btree (workspace_id, app_id, environment_id, started_at DESC);

CREATE UNIQUE INDEX app_env_changes_running ON app_env_changes USING btree (workspace_id, app_id, environment_id) WHERE (state = 'running'::text);

CREATE INDEX app_env_configs_head ON app_env_configs USING btree (workspace_id, app_id, environment_id, config_version DESC);

CREATE INDEX app_versions_app ON app_versions USING btree (workspace_id, app_id, created_at DESC);

CREATE UNIQUE INDEX app_versions_content ON app_versions USING btree (workspace_id, app_id, image_digest, COALESCE(commit_sha, ''::text));

CREATE INDEX apps_workspace ON apps USING btree (workspace_id, created_at DESC);

CREATE UNIQUE INDEX apps_workspace_name ON apps USING btree (workspace_id, lower(name)) WHERE (deleted_at IS NULL);

CREATE INDEX audit_log_workspace ON audit_log USING btree (workspace_id, created_at DESC);

CREATE INDEX automation_run_nodes_agent_run ON automation_run_nodes USING btree (agent_run_id) WHERE (agent_run_id IS NOT NULL);

CREATE UNIQUE INDEX automation_run_nodes_exec ON automation_run_nodes USING btree (automation_run_id, node_path, iteration_index, exec_index);

CREATE INDEX automation_run_nodes_run ON automation_run_nodes USING btree (automation_run_id, node_path, iteration_index);

CREATE UNIQUE INDEX automation_runs_active ON automation_runs USING btree (workspace_id, automation_id) WHERE (state = ANY (ARRAY['queued'::text, 'running'::text, 'waiting'::text, 'paused'::text]));

CREATE INDEX automation_runs_automation ON automation_runs USING btree (workspace_id, automation_id, created_at DESC);

CREATE INDEX automation_runs_paused_expiry ON automation_runs USING btree (paused_expires_at) WHERE (state = 'paused'::text);

CREATE INDEX automation_schedules_due ON automation_schedules USING btree (next_fire_at) WHERE (enabled AND (next_fire_at IS NOT NULL));

CREATE INDEX automation_tokens_user ON automation_tokens USING btree (user_id, created_at DESC);

CREATE INDEX automation_tokens_workspace_active ON automation_tokens USING btree (workspace_id) WHERE (revoked_at IS NULL);

CREATE INDEX automation_trigger_fires_automation ON automation_trigger_fires USING btree (workspace_id, automation_id, scheduled_for DESC);

CREATE UNIQUE INDEX automation_trigger_fires_pending ON automation_trigger_fires USING btree (schedule_id) WHERE (automation_run_id IS NULL);

CREATE UNIQUE INDEX automation_trigger_fires_run ON automation_trigger_fires USING btree (automation_run_id) WHERE (automation_run_id IS NOT NULL);

CREATE INDEX automations_workspace ON automations USING btree (workspace_id, created_at DESC) WHERE (deleted_at IS NULL);

CREATE UNIQUE INDEX automations_workspace_name ON automations USING btree (workspace_id, lower(name)) WHERE (deleted_at IS NULL);

CREATE INDEX certificates_workspace ON certificates USING btree (workspace_id, created_at DESC);

CREATE UNIQUE INDEX certificates_workspace_name ON certificates USING btree (workspace_id, name) WHERE (deleted_at IS NULL);

CREATE INDEX cli_login_codes_expiry ON cli_login_codes USING btree (expires_at);

CREATE UNIQUE INDEX cluster_nodes_machine ON cluster_nodes USING btree (cluster_id, machine_id) WHERE (machine_id IS NOT NULL);

CREATE INDEX cluster_nodes_workspace ON cluster_nodes USING btree (workspace_id, cluster_id, created_at);

CREATE INDEX clusters_workspace ON clusters USING btree (workspace_id, created_at DESC);

CREATE UNIQUE INDEX clusters_workspace_active_name ON clusters USING btree (workspace_id, name) WHERE ((detached_at IS NULL) AND (destroyed_at IS NULL));

CREATE UNIQUE INDEX connections_name ON connections USING btree (workspace_id, lower(name)) WHERE (deleted_at IS NULL);

CREATE INDEX deployment_targets_cluster ON deployment_targets USING btree (workspace_id, cluster_id) WHERE (state <> 'exited'::text);

CREATE INDEX deployment_targets_environment ON deployment_targets USING btree (workspace_id, environment_id) WHERE (state <> 'exited'::text);

CREATE INDEX deployment_targets_release ON deployment_targets USING btree (workspace_id, last_release_id);

CREATE INDEX email_login_codes_email ON email_login_codes USING btree (lower(email), created_at DESC);

CREATE INDEX environment_clusters_workspace ON environment_clusters USING btree (workspace_id, cluster_id);

CREATE INDEX event_journal_correlation ON event_journal USING btree (workspace_id, correlation_id) WHERE (correlation_id IS NOT NULL);

CREATE INDEX event_journal_type_occurred ON event_journal USING btree (workspace_id, type, occurred_at DESC);

CREATE UNIQUE INDEX field_definitions_key ON field_definitions USING btree (workspace_id, resource_kind, lower(field_key)) WHERE (deleted_at IS NULL);

CREATE UNIQUE INDEX files_workspace_checksum ON files USING btree (workspace_id, checksum, name) WHERE (deleted_at IS NULL);

CREATE INDEX idempotency_keys_expires ON idempotency_keys USING btree (expires_at);

CREATE INDEX infra_operation_steps_machine ON infra_operation_steps USING btree (machine_id, state) WHERE (state = ANY (ARRAY['queued'::text, 'running'::text]));

CREATE INDEX infra_operations_inflight ON infra_operations USING btree (workspace_id, cluster_id) WHERE (state = ANY (ARRAY['queued'::text, 'running'::text]));

CREATE INDEX infra_operations_ingress ON infra_operations USING btree (workspace_id, ingress_id) WHERE (ingress_id IS NOT NULL);

CREATE INDEX infra_operations_workspace ON infra_operations USING btree (workspace_id, created_at DESC);

CREATE INDEX ingress_routes_app ON ingress_routes USING btree (workspace_id, app_id, environment_id);

CREATE INDEX ingress_routes_environment ON ingress_routes USING btree (environment_id);

CREATE INDEX ingress_routes_workspace ON ingress_routes USING btree (workspace_id, created_at DESC);

CREATE INDEX log_entries_message_trgm ON ONLY log_entries USING gin (message gin_trgm_ops);

CREATE INDEX log_entries_ts_brin ON ONLY log_entries USING brin (ts);

CREATE INDEX log_entries_ws_env_ts ON ONLY log_entries USING btree (workspace_id, source, resource_id, environment_id, ts DESC) WHERE (environment_id IS NOT NULL);

CREATE INDEX log_entries_ws_res_ts ON ONLY log_entries USING btree (workspace_id, source, resource_id, ts DESC, id DESC);

CREATE INDEX machine_connect_tokens_workspace ON machine_connect_tokens USING btree (workspace_id, created_at DESC);

CREATE UNIQUE INDEX machine_credentials_machine_active ON machine_credentials USING btree (machine_id) WHERE (revoked_at IS NULL);

CREATE INDEX machine_credentials_workspace ON machine_credentials USING btree (workspace_id);

CREATE INDEX machine_tool_quotas_workspace ON machine_tool_quotas USING btree (workspace_id, status, updated_at DESC);

CREATE INDEX machine_update_operations_workspace ON machine_update_operations USING btree (workspace_id, created_at DESC);

CREATE UNIQUE INDEX machines_active_desktop_device ON machines USING btree (workspace_id, owner_user_id, device_id) WHERE ((kind = 'desktop'::text) AND (device_id IS NOT NULL) AND (revoked_at IS NULL));

CREATE INDEX machines_desktop_per_owner ON machines USING btree (workspace_id, owner_user_id) WHERE ((kind = 'desktop'::text) AND (revoked_at IS NULL));

CREATE INDEX machines_device_id ON machines USING btree (workspace_id, device_id) WHERE (device_id IS NOT NULL);

CREATE UNIQUE INDEX machines_official_per_workspace ON machines USING btree (workspace_id) WHERE (kind = 'official'::text);

CREATE INDEX machines_workspace ON machines USING btree (workspace_id, created_at DESC);

CREATE INDEX machines_workspace_active ON machines USING btree (workspace_id) WHERE (revoked_at IS NULL);

CREATE INDEX machines_workspace_active_online ON machines USING btree (workspace_id, last_seen_at DESC) WHERE (revoked_at IS NULL);

CREATE INDEX machines_workspace_host ON machines USING btree (workspace_id, host_id) WHERE (host_id IS NOT NULL);

CREATE INDEX metric_samples_ts_brin ON ONLY metric_samples USING brin (ts);

CREATE INDEX metric_samples_ws_series_ts ON ONLY metric_samples USING btree (workspace_id, series_id, ts DESC);

CREATE INDEX metric_series_labels_gin ON metric_series USING gin (labels);

CREATE INDEX metric_series_ws_name_seen ON metric_series USING btree (workspace_id, metric_name, last_seen_at DESC);

CREATE INDEX metric_series_ws_target_seen ON metric_series USING btree (workspace_id, target_kind, target_id, last_seen_at DESC);

CREATE INDEX monitoring_configs_ws_enabled ON monitoring_configs USING btree (workspace_id, enabled);

CREATE INDEX monitoring_configs_ws_scope ON monitoring_configs USING btree (workspace_id, scope_kind, scope_id, updated_at DESC);

CREATE INDEX monitoring_dashboards_ws_updated ON monitoring_dashboards USING btree (workspace_id, is_default DESC, updated_at DESC, created_at);

CREATE INDEX notifications_created ON notifications USING btree (created_at);

CREATE INDEX notifications_recipient_seq ON notifications USING btree (workspace_id, recipient_user_id, seq DESC);

CREATE INDEX notifications_unread ON notifications USING btree (workspace_id, recipient_user_id, seq DESC) WHERE (read_at IS NULL);

CREATE INDEX object_agent_assignments_ws_agent ON object_agent_assignments USING btree (workspace_id, agent_id, object_kind);

CREATE INDEX object_agent_assignments_ws_kind ON object_agent_assignments USING btree (workspace_id, object_kind, updated_at DESC);

CREATE UNIQUE INDEX operation_journal_active_binding ON operation_journal USING btree (workspace_id, run_id, permission_point, target_resource, params_digest) WHERE (state = ANY (ARRAY['requested'::text, 'approved'::text, 'unknown'::text, 'rejected'::text, 'applied'::text]));

CREATE INDEX operation_journal_pending ON operation_journal USING btree (workspace_id, state, expires_at) WHERE (state = ANY (ARRAY['requested'::text, 'approved'::text, 'unknown'::text]));

CREATE INDEX operation_journal_run ON operation_journal USING btree (workspace_id, run_id, requested_at DESC);

CREATE INDEX password_resets_user ON password_resets USING btree (user_id, expires_at DESC);

CREATE INDEX project_apps_workspace_app ON project_apps USING btree (workspace_id, app_id);

CREATE INDEX projects_workspace ON projects USING btree (workspace_id, created_at DESC) WHERE (deleted_at IS NULL);

CREATE INDEX projects_workspace_archived ON projects USING btree (workspace_id, archived_at) WHERE ((archived_at IS NOT NULL) AND (deleted_at IS NULL));

CREATE UNIQUE INDEX projects_workspace_name ON projects USING btree (workspace_id, lower(name)) WHERE (deleted_at IS NULL);

CREATE INDEX release_targets_cluster ON release_targets USING btree (workspace_id, cluster_id);

CREATE INDEX release_targets_latest ON release_targets USING btree (workspace_id, app_id, environment_id, cluster_id, updated_at DESC);

CREATE INDEX release_targets_release ON release_targets USING btree (release_id, state);

CREATE INDEX releases_app_env ON releases USING btree (workspace_id, app_id, environment_id, created_at DESC);

CREATE INDEX releases_app_state ON releases USING btree (workspace_id, app_id, state);

CREATE INDEX releases_workspace_created ON releases USING btree (workspace_id, created_at DESC, id DESC);

CREATE INDEX resource_samples_latest ON resource_samples USING btree (workspace_id, app_id, environment_id, cluster_id, observed_at DESC);

CREATE INDEX resource_samples_observed ON resource_samples USING btree (observed_at);

CREATE INDEX run_attempts_active_lease ON run_attempts USING btree (workspace_id, lease_expires_at) WHERE (state = ANY (ARRAY['leased'::text, 'running'::text]));

CREATE INDEX run_attempts_workspace ON run_attempts USING btree (workspace_id, created_at);

CREATE INDEX run_inputs_pending ON run_inputs USING btree (workspace_id, run_id) WHERE (state = 'delivered'::text);

CREATE INDEX run_inputs_run ON run_inputs USING btree (run_id, created_at);

CREATE INDEX run_log_chunks_run ON run_log_chunks USING btree (workspace_id, run_id, id);

CREATE UNIQUE INDEX runs_active_topic_agent ON runs USING btree (workspace_id, topic_id, agent_id) WHERE (state = ANY (ARRAY['queued'::text, 'leased'::text, 'running'::text, 'waiting'::text]));

CREATE INDEX runs_machine_active ON runs USING btree (workspace_id, machine_id) WHERE (state = ANY (ARRAY['leased'::text, 'running'::text]));

CREATE INDEX runs_topic ON runs USING btree (workspace_id, topic_id, created_at);

CREATE UNIQUE INDEX runs_work_item ON runs USING btree (workspace_id, work_item_id);

CREATE INDEX runs_workspace_created ON runs USING btree (workspace_id, created_at DESC, id DESC);

CREATE INDEX runs_workspace_state ON runs USING btree (workspace_id, state, created_at);

CREATE INDEX secrets_workspace ON secrets USING btree (workspace_id, purpose);

CREATE INDEX sessions_user_active ON sessions USING btree (user_id) WHERE (revoked_at IS NULL);

CREATE INDEX shell_frames_pending ON shell_frames USING btree (session_id, direction, seq);

CREATE INDEX shell_sessions_machine_queue ON shell_sessions USING btree (machine_id, created_at) WHERE (state = 'queued'::text);

CREATE INDEX shell_sessions_open ON shell_sessions USING btree (expires_at) WHERE (state = ANY (ARRAY['queued'::text, 'claimed'::text]));

CREATE INDEX shell_sessions_workspace ON shell_sessions USING btree (workspace_id, created_at DESC);

CREATE UNIQUE INDEX skills_builtin_unique ON skills USING btree (workspace_id, builtin_key) WHERE ((is_builtin = true) AND (deleted_at IS NULL));

CREATE INDEX skills_workspace ON skills USING btree (workspace_id, created_at DESC) WHERE (deleted_at IS NULL);

CREATE UNIQUE INDEX skills_workspace_name ON skills USING btree (workspace_id, lower(name)) WHERE (deleted_at IS NULL);

CREATE INDEX topic_conclusions_child ON topic_conclusions USING btree (workspace_id, child_topic_id, created_at DESC);

CREATE INDEX topic_conclusions_parent ON topic_conclusions USING btree (workspace_id, parent_topic_id, created_at DESC);

CREATE INDEX topic_handoffs_decision ON topic_handoffs USING btree (decision_id) WHERE (decision_id IS NOT NULL);

CREATE INDEX topic_handoffs_topic ON topic_handoffs USING btree (workspace_id, topic_id, created_at DESC);

CREATE INDEX topic_message_attachments_file ON topic_message_attachments USING btree (workspace_id, file_id);

CREATE UNIQUE INDEX topic_messages_dedupe ON topic_messages USING btree (workspace_id, topic_id, dedupe_key) WHERE (dedupe_key IS NOT NULL);

CREATE INDEX topic_messages_topic ON topic_messages USING btree (workspace_id, topic_id, sequence);

CREATE INDEX topic_participants_member ON topic_participants USING btree (workspace_id, participant_kind, participant_id) WHERE (removed_at IS NULL);

CREATE INDEX topic_participants_topic ON topic_participants USING btree (workspace_id, topic_id) WHERE (removed_at IS NULL);

CREATE UNIQUE INDEX topic_rounds_open ON topic_rounds USING btree (workspace_id, topic_id) WHERE (state = 'open'::text);

CREATE INDEX topic_rounds_topic ON topic_rounds USING btree (workspace_id, topic_id, opened_at DESC);

CREATE UNIQUE INDEX topic_routing_decisions_dedupe ON topic_routing_decisions USING btree (workspace_id, topic_id, dedupe_key);

CREATE INDEX topic_routing_decisions_run ON topic_routing_decisions USING btree (workspace_id, source_run_id) WHERE (source_run_id IS NOT NULL);

CREATE INDEX topic_routing_decisions_topic ON topic_routing_decisions USING btree (workspace_id, topic_id, created_at DESC);

CREATE INDEX topic_work_items_agent ON topic_work_items USING btree (workspace_id, agent_id, state);

CREATE UNIQUE INDEX topic_work_items_claimed ON topic_work_items USING btree (workspace_id, topic_id, agent_id) WHERE (state = 'claimed'::text);

CREATE INDEX topic_work_items_pending ON topic_work_items USING btree (workspace_id, topic_id, state, created_at);

CREATE INDEX topic_work_items_round ON topic_work_items USING btree (workspace_id, round_id, state);

CREATE UNIQUE INDEX topics_automation ON topics USING btree (workspace_id, automation_id) WHERE (automation_id IS NOT NULL);

CREATE INDEX topics_owner ON topics USING btree (workspace_id, owner_kind, owner_id) WHERE (deleted_at IS NULL);

CREATE INDEX topics_parent ON topics USING btree (workspace_id, parent_topic_id) WHERE ((parent_topic_id IS NOT NULL) AND (deleted_at IS NULL));

CREATE INDEX topics_project ON topics USING btree (workspace_id, project_id) WHERE ((project_id IS NOT NULL) AND (deleted_at IS NULL));

CREATE INDEX topics_started ON topics USING btree (workspace_id, parent_topic_id) WHERE ((parent_topic_id IS NOT NULL) AND (started_at IS NULL));

CREATE INDEX topics_workspace_created ON topics USING btree (workspace_id, created_at DESC) WHERE (deleted_at IS NULL);

CREATE INDEX topics_workspace_pinned ON topics USING btree (workspace_id, pinned_at DESC) WHERE ((pinned_at IS NOT NULL) AND (deleted_at IS NULL));

CREATE INDEX topics_workspace_status ON topics USING btree (workspace_id, status) WHERE (deleted_at IS NULL);

CREATE INDEX user_identities_user ON user_identities USING btree (user_id);

CREATE UNIQUE INDEX users_email_lower_key ON users USING btree (lower(email));

CREATE INDEX work_group_members_agent ON work_group_members USING btree (workspace_id, agent_id);

CREATE INDEX work_groups_workspace ON work_groups USING btree (workspace_id, created_at DESC) WHERE (deleted_at IS NULL);

CREATE INDEX work_groups_workspace_archived ON work_groups USING btree (workspace_id, archived_at) WHERE ((archived_at IS NOT NULL) AND (deleted_at IS NULL));

CREATE UNIQUE INDEX work_groups_workspace_name ON work_groups USING btree (workspace_id, lower(name)) WHERE (deleted_at IS NULL);

CREATE INDEX workflow_event_fires_workflow ON workflow_event_fires USING btree (workspace_id, workflow_id, created_at DESC);

CREATE INDEX workflow_run_steps_open ON workflow_run_steps USING btree (workspace_id, run_id) WHERE (status = 'running'::text);

CREATE INDEX workflow_run_steps_run ON workflow_run_steps USING btree (workspace_id, run_id, created_at);

CREATE UNIQUE INDEX workflow_runs_active ON workflow_runs USING btree (workflow_id) WHERE (status = ANY (ARRAY['queued'::text, 'running'::text]));

CREATE INDEX workflow_runs_topic ON workflow_runs USING btree (workspace_id, topic_id) WHERE (topic_id IS NOT NULL);

CREATE INDEX workflow_runs_workflow ON workflow_runs USING btree (workspace_id, workflow_id, created_at DESC);

CREATE INDEX workflows_due ON workflows USING btree (next_run_at) WHERE (enabled AND (deleted_at IS NULL) AND (next_run_at IS NOT NULL));

CREATE INDEX workflows_group ON workflows USING btree (workspace_id, work_group_id) WHERE (deleted_at IS NULL);

CREATE INDEX workflows_workspace ON workflows USING btree (workspace_id, created_at DESC) WHERE (deleted_at IS NULL);

CREATE INDEX workflows_workspace_archived ON workflows USING btree (workspace_id, archived_at) WHERE ((archived_at IS NOT NULL) AND (deleted_at IS NULL));

CREATE UNIQUE INDEX workflows_workspace_name ON workflows USING btree (workspace_id, lower(name)) WHERE (deleted_at IS NULL);

CREATE UNIQUE INDEX workspace_deletions_active ON workspace_deletions USING btree (workspace_id) WHERE (state = ANY (ARRAY['pending'::text, 'running'::text]));

CREATE INDEX workspace_invitations_email ON workspace_invitations USING btree (lower(email)) WHERE ((accepted_at IS NULL) AND (revoked_at IS NULL));

CREATE INDEX workspace_invitations_link ON workspace_invitations USING btree (workspace_id, created_at DESC) WHERE (email IS NULL);

CREATE UNIQUE INDEX workspace_invitations_pending ON workspace_invitations USING btree (workspace_id, lower(email)) WHERE ((accepted_at IS NULL) AND (revoked_at IS NULL));

CREATE INDEX workspace_members_role_id ON workspace_members USING btree (workspace_id, role_id) WHERE ((removed_at IS NULL) AND (role_id IS NOT NULL));

CREATE UNIQUE INDEX workspace_members_single_superadmin ON workspace_members USING btree (workspace_id) WHERE ((role = 'superadmin'::text) AND (removed_at IS NULL));

CREATE INDEX workspace_members_user ON workspace_members USING btree (user_id) WHERE (removed_at IS NULL);

CREATE INDEX workspace_repo_caches_machine ON workspace_repo_caches USING btree (workspace_id, machine_id);

CREATE INDEX workspace_repos_workspace ON workspace_repos USING btree (workspace_id, created_at DESC);

CREATE UNIQUE INDEX workspace_roles_name_key ON workspace_roles USING btree (workspace_id, lower(name));
-- Foreign keys

ALTER TABLE ONLY agent_action_records
    ADD CONSTRAINT agent_action_records_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES agents(id) ON DELETE CASCADE;

ALTER TABLE ONLY agent_action_records
    ADD CONSTRAINT agent_action_records_delegated_by_fkey FOREIGN KEY (delegated_by) REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE ONLY agent_action_records
    ADD CONSTRAINT agent_action_records_incident_id_fkey FOREIGN KEY (incident_id) REFERENCES agent_ops_incidents(id) ON DELETE SET NULL;

ALTER TABLE ONLY agent_action_records
    ADD CONSTRAINT agent_action_records_run_id_fkey FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE SET NULL;

ALTER TABLE ONLY agent_action_records
    ADD CONSTRAINT agent_action_records_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id) ON DELETE SET NULL;

ALTER TABLE ONLY agent_action_records
    ADD CONSTRAINT agent_action_records_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY agent_config_versions
    ADD CONSTRAINT agent_config_versions_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES agents(id);

ALTER TABLE ONLY agent_config_versions
    ADD CONSTRAINT agent_config_versions_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY agent_config_versions
    ADD CONSTRAINT agent_config_versions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY agent_ops_incidents
    ADD CONSTRAINT agent_ops_incidents_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES agents(id) ON DELETE CASCADE;

ALTER TABLE ONLY agent_ops_incidents
    ADD CONSTRAINT agent_ops_incidents_alert_event_id_fkey FOREIGN KEY (alert_event_id) REFERENCES alert_events(id) ON DELETE SET NULL;

ALTER TABLE ONLY agent_ops_incidents
    ADD CONSTRAINT agent_ops_incidents_assignment_id_fkey FOREIGN KEY (assignment_id) REFERENCES object_agent_assignments(id) ON DELETE SET NULL;

ALTER TABLE ONLY agent_ops_incidents
    ADD CONSTRAINT agent_ops_incidents_delegated_by_fkey FOREIGN KEY (delegated_by) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY agent_ops_incidents
    ADD CONSTRAINT agent_ops_incidents_run_id_fkey FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE SET NULL;

ALTER TABLE ONLY agent_ops_incidents
    ADD CONSTRAINT agent_ops_incidents_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id) ON DELETE SET NULL;

ALTER TABLE ONLY agent_ops_incidents
    ADD CONSTRAINT agent_ops_incidents_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY agent_permission_grants
    ADD CONSTRAINT agent_permission_grants_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES agents(id);

ALTER TABLE ONLY agent_permission_grants
    ADD CONSTRAINT agent_permission_grants_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id);

ALTER TABLE ONLY agent_permission_grants
    ADD CONSTRAINT agent_permission_grants_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY agent_runtime_slot_states
    ADD CONSTRAINT agent_runtime_slot_states_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES agents(id);

ALTER TABLE ONLY agent_runtime_slot_states
    ADD CONSTRAINT agent_runtime_slot_states_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY agents
    ADD CONSTRAINT agents_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY agents
    ADD CONSTRAINT agents_machine_id_fkey FOREIGN KEY (machine_id) REFERENCES machines(id);

ALTER TABLE ONLY agents
    ADD CONSTRAINT agents_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY alert_channels
    ADD CONSTRAINT alert_channels_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY alert_deliveries
    ADD CONSTRAINT alert_deliveries_channel_id_fkey FOREIGN KEY (channel_id) REFERENCES alert_channels(id) ON DELETE SET NULL;

ALTER TABLE ONLY alert_deliveries
    ADD CONSTRAINT alert_deliveries_event_id_fkey FOREIGN KEY (event_id) REFERENCES alert_events(id) ON DELETE CASCADE;

ALTER TABLE ONLY alert_deliveries
    ADD CONSTRAINT alert_deliveries_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY alert_event_activities
    ADD CONSTRAINT alert_event_activities_event_id_fkey FOREIGN KEY (event_id) REFERENCES alert_events(id) ON DELETE CASCADE;

ALTER TABLE ONLY alert_event_activities
    ADD CONSTRAINT alert_event_activities_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY alert_events
    ADD CONSTRAINT alert_events_rule_id_fkey FOREIGN KEY (rule_id) REFERENCES alert_rules(id) ON DELETE SET NULL;

ALTER TABLE ONLY alert_events
    ADD CONSTRAINT alert_events_silenced_by_id_fkey FOREIGN KEY (silenced_by_id) REFERENCES alert_silences(id) ON DELETE SET NULL;

ALTER TABLE ONLY alert_events
    ADD CONSTRAINT alert_events_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY alert_rule_states
    ADD CONSTRAINT alert_rule_states_rule_id_fkey FOREIGN KEY (rule_id) REFERENCES alert_rules(id) ON DELETE CASCADE;

ALTER TABLE ONLY alert_rule_states
    ADD CONSTRAINT alert_rule_states_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY alert_rules
    ADD CONSTRAINT alert_rules_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY alert_silences
    ADD CONSTRAINT alert_silences_rule_id_fkey FOREIGN KEY (rule_id) REFERENCES alert_rules(id) ON DELETE CASCADE;

ALTER TABLE ONLY alert_silences
    ADD CONSTRAINT alert_silences_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY alert_subscriptions
    ADD CONSTRAINT alert_subscriptions_rule_id_fkey FOREIGN KEY (rule_id) REFERENCES alert_rules(id) ON DELETE CASCADE;

ALTER TABLE ONLY alert_subscriptions
    ADD CONSTRAINT alert_subscriptions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY alert_subscriptions
    ADD CONSTRAINT alert_subscriptions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY app_build_logs
    ADD CONSTRAINT app_build_logs_build_id_fkey FOREIGN KEY (build_id) REFERENCES app_builds(id) ON DELETE CASCADE;

ALTER TABLE ONLY app_builds
    ADD CONSTRAINT app_builds_app_id_fkey FOREIGN KEY (app_id) REFERENCES apps(id);

ALTER TABLE ONLY app_builds
    ADD CONSTRAINT app_builds_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY app_builds
    ADD CONSTRAINT app_builds_machine_id_fkey FOREIGN KEY (machine_id) REFERENCES machines(id);

ALTER TABLE ONLY app_builds
    ADD CONSTRAINT app_builds_origin_run_id_fkey FOREIGN KEY (origin_run_id) REFERENCES runs(id) ON DELETE SET NULL;

ALTER TABLE ONLY app_builds
    ADD CONSTRAINT app_builds_retry_of_build_id_fkey FOREIGN KEY (retry_of_build_id) REFERENCES app_builds(id);

ALTER TABLE ONLY app_builds
    ADD CONSTRAINT app_builds_version_fk FOREIGN KEY (app_version_id) REFERENCES app_versions(id);

ALTER TABLE ONLY app_builds
    ADD CONSTRAINT app_builds_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY app_deploys
    ADD CONSTRAINT app_deploys_app_id_fkey FOREIGN KEY (app_id) REFERENCES apps(id);

ALTER TABLE ONLY app_deploys
    ADD CONSTRAINT app_deploys_app_version_id_fkey FOREIGN KEY (app_version_id) REFERENCES app_versions(id);

ALTER TABLE ONLY app_deploys
    ADD CONSTRAINT app_deploys_build_id_fkey FOREIGN KEY (build_id) REFERENCES app_builds(id);

ALTER TABLE ONLY app_deploys
    ADD CONSTRAINT app_deploys_environment_id_fkey FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE ONLY app_deploys
    ADD CONSTRAINT app_deploys_release_id_fkey FOREIGN KEY (release_id) REFERENCES releases(id);

ALTER TABLE ONLY app_deploys
    ADD CONSTRAINT app_deploys_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY app_env_changes
    ADD CONSTRAINT app_env_changes_environment_id_fkey FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE ONLY app_env_changes
    ADD CONSTRAINT app_env_changes_release_id_fkey FOREIGN KEY (release_id) REFERENCES releases(id);

ALTER TABLE ONLY app_env_changes
    ADD CONSTRAINT app_env_changes_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY app_env_configs
    ADD CONSTRAINT app_env_configs_app_id_fkey FOREIGN KEY (app_id) REFERENCES apps(id);

ALTER TABLE ONLY app_env_configs
    ADD CONSTRAINT app_env_configs_app_version_id_fkey FOREIGN KEY (app_version_id) REFERENCES app_versions(id);

ALTER TABLE ONLY app_env_configs
    ADD CONSTRAINT app_env_configs_environment_id_fkey FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE ONLY app_env_configs
    ADD CONSTRAINT app_env_configs_saved_by_fkey FOREIGN KEY (saved_by) REFERENCES users(id);

ALTER TABLE ONLY app_env_configs
    ADD CONSTRAINT app_env_configs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY app_env_replica_baselines
    ADD CONSTRAINT app_env_replica_baselines_cluster_id_fkey FOREIGN KEY (cluster_id) REFERENCES clusters(id);

ALTER TABLE ONLY app_env_replica_baselines
    ADD CONSTRAINT app_env_replica_baselines_environment_id_fkey FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE ONLY app_env_replica_baselines
    ADD CONSTRAINT app_env_replica_baselines_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY app_environment_scopes
    ADD CONSTRAINT app_environment_scopes_environment_id_fkey FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE ONLY app_environment_scopes
    ADD CONSTRAINT app_environment_scopes_updated_by_fkey FOREIGN KEY (updated_by) REFERENCES users(id);

ALTER TABLE ONLY app_environment_scopes
    ADD CONSTRAINT app_environment_scopes_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY app_versions
    ADD CONSTRAINT app_versions_app_id_fkey FOREIGN KEY (app_id) REFERENCES apps(id);

ALTER TABLE ONLY app_versions
    ADD CONSTRAINT app_versions_build_id_fkey FOREIGN KEY (build_id) REFERENCES app_builds(id);

ALTER TABLE ONLY app_versions
    ADD CONSTRAINT app_versions_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY app_versions
    ADD CONSTRAINT app_versions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY apps
    ADD CONSTRAINT apps_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY apps
    ADD CONSTRAINT apps_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users(id);

ALTER TABLE ONLY apps
    ADD CONSTRAINT apps_source_connection_id_fkey FOREIGN KEY (source_connection_id) REFERENCES connections(id);

ALTER TABLE ONLY apps
    ADD CONSTRAINT apps_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY automation_run_nodes
    ADD CONSTRAINT automation_run_nodes_agent_run_id_fkey FOREIGN KEY (agent_run_id) REFERENCES runs(id);

ALTER TABLE ONLY automation_run_nodes
    ADD CONSTRAINT automation_run_nodes_automation_run_id_fkey FOREIGN KEY (automation_run_id) REFERENCES automation_runs(id);

ALTER TABLE ONLY automation_run_nodes
    ADD CONSTRAINT automation_run_nodes_output_message_id_fkey FOREIGN KEY (output_message_id) REFERENCES topic_messages(id);

ALTER TABLE ONLY automation_run_nodes
    ADD CONSTRAINT automation_run_nodes_work_item_id_fkey FOREIGN KEY (work_item_id) REFERENCES topic_work_items(id);

ALTER TABLE ONLY automation_run_nodes
    ADD CONSTRAINT automation_run_nodes_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY automation_runs
    ADD CONSTRAINT automation_runs_automation_id_fkey FOREIGN KEY (automation_id) REFERENCES automations(id);

ALTER TABLE ONLY automation_runs
    ADD CONSTRAINT automation_runs_cancel_requested_by_fkey FOREIGN KEY (cancel_requested_by) REFERENCES users(id);

ALTER TABLE ONLY automation_runs
    ADD CONSTRAINT automation_runs_round_id_fkey FOREIGN KEY (round_id) REFERENCES topic_rounds(id);

ALTER TABLE ONLY automation_runs
    ADD CONSTRAINT automation_runs_run_as_user_id_fkey FOREIGN KEY (run_as_user_id) REFERENCES users(id);

ALTER TABLE ONLY automation_runs
    ADD CONSTRAINT automation_runs_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id);

ALTER TABLE ONLY automation_runs
    ADD CONSTRAINT automation_runs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY automation_schedules
    ADD CONSTRAINT automation_schedules_automation_id_fkey FOREIGN KEY (automation_id) REFERENCES automations(id);

ALTER TABLE ONLY automation_schedules
    ADD CONSTRAINT automation_schedules_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY automation_tokens
    ADD CONSTRAINT automation_tokens_revoked_by_fkey FOREIGN KEY (revoked_by) REFERENCES users(id);

ALTER TABLE ONLY automation_tokens
    ADD CONSTRAINT automation_tokens_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY automation_tokens
    ADD CONSTRAINT automation_tokens_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY automation_trigger_fires
    ADD CONSTRAINT automation_trigger_fires_automation_id_fkey FOREIGN KEY (automation_id) REFERENCES automations(id);

ALTER TABLE ONLY automation_trigger_fires
    ADD CONSTRAINT automation_trigger_fires_schedule_id_fkey FOREIGN KEY (schedule_id) REFERENCES automation_schedules(automation_id);

ALTER TABLE ONLY automation_trigger_fires
    ADD CONSTRAINT automation_trigger_fires_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY automation_versions
    ADD CONSTRAINT automation_versions_automation_id_fkey FOREIGN KEY (automation_id) REFERENCES automations(id);

ALTER TABLE ONLY automation_versions
    ADD CONSTRAINT automation_versions_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY automation_versions
    ADD CONSTRAINT automation_versions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY automations
    ADD CONSTRAINT automations_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY automations
    ADD CONSTRAINT automations_owner_user_id_fkey FOREIGN KEY (owner_user_id) REFERENCES users(id);

ALTER TABLE ONLY automations
    ADD CONSTRAINT automations_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY certificates
    ADD CONSTRAINT certificates_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY certificates
    ADD CONSTRAINT certificates_key_secret_id_fkey FOREIGN KEY (key_secret_id) REFERENCES secrets(id);

ALTER TABLE ONLY certificates
    ADD CONSTRAINT certificates_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY cli_login_codes
    ADD CONSTRAINT cli_login_codes_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY cluster_nodes
    ADD CONSTRAINT cluster_nodes_cluster_id_fkey FOREIGN KEY (cluster_id) REFERENCES clusters(id);

ALTER TABLE ONLY cluster_nodes
    ADD CONSTRAINT cluster_nodes_machine_id_fkey FOREIGN KEY (machine_id) REFERENCES machines(id);

ALTER TABLE ONLY cluster_nodes
    ADD CONSTRAINT cluster_nodes_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY clusters
    ADD CONSTRAINT clusters_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY clusters
    ADD CONSTRAINT clusters_credential_secret_id_fkey FOREIGN KEY (credential_secret_id) REFERENCES secrets(id);

ALTER TABLE ONLY clusters
    ADD CONSTRAINT clusters_join_token_secret_id_fkey FOREIGN KEY (join_token_secret_id) REFERENCES secrets(id);

ALTER TABLE ONLY clusters
    ADD CONSTRAINT clusters_precheck_operation_fk FOREIGN KEY (precheck_operation_id) REFERENCES infra_operations(id);

ALTER TABLE ONLY clusters
    ADD CONSTRAINT clusters_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY connections
    ADD CONSTRAINT connections_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY connections
    ADD CONSTRAINT connections_secret_id_fkey FOREIGN KEY (secret_id) REFERENCES secrets(id);

ALTER TABLE ONLY connections
    ADD CONSTRAINT connections_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY deployment_targets
    ADD CONSTRAINT deployment_targets_cluster_id_fkey FOREIGN KEY (cluster_id) REFERENCES clusters(id);

ALTER TABLE ONLY deployment_targets
    ADD CONSTRAINT deployment_targets_environment_id_fkey FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE ONLY deployment_targets
    ADD CONSTRAINT deployment_targets_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY environment_clusters
    ADD CONSTRAINT environment_clusters_cluster_id_fkey FOREIGN KEY (cluster_id) REFERENCES clusters(id);

ALTER TABLE ONLY environment_clusters
    ADD CONSTRAINT environment_clusters_environment_id_fkey FOREIGN KEY (environment_id) REFERENCES environments(id) ON DELETE CASCADE;

ALTER TABLE ONLY environment_clusters
    ADD CONSTRAINT environment_clusters_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY environments
    ADD CONSTRAINT environments_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY environments
    ADD CONSTRAINT environments_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY field_definitions
    ADD CONSTRAINT field_definitions_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY field_definitions
    ADD CONSTRAINT field_definitions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY field_values
    ADD CONSTRAINT field_values_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY files
    ADD CONSTRAINT files_uploader_id_fkey FOREIGN KEY (uploader_id) REFERENCES users(id);

ALTER TABLE ONLY files
    ADD CONSTRAINT files_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY infra_operation_logs
    ADD CONSTRAINT infra_operation_logs_operation_id_fkey FOREIGN KEY (operation_id) REFERENCES infra_operations(id) ON DELETE CASCADE;

ALTER TABLE ONLY infra_operation_steps
    ADD CONSTRAINT infra_operation_steps_machine_id_fkey FOREIGN KEY (machine_id) REFERENCES machines(id);

ALTER TABLE ONLY infra_operation_steps
    ADD CONSTRAINT infra_operation_steps_operation_id_fkey FOREIGN KEY (operation_id) REFERENCES infra_operations(id) ON DELETE CASCADE;

ALTER TABLE ONLY infra_operation_steps
    ADD CONSTRAINT infra_operation_steps_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY infra_operations
    ADD CONSTRAINT infra_operations_cluster_id_fkey FOREIGN KEY (cluster_id) REFERENCES clusters(id);

ALTER TABLE ONLY infra_operations
    ADD CONSTRAINT infra_operations_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY infra_operations
    ADD CONSTRAINT infra_operations_environment_id_fkey FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE ONLY infra_operations
    ADD CONSTRAINT infra_operations_ingress_id_fkey FOREIGN KEY (ingress_id) REFERENCES ingress_routes(id) ON DELETE SET NULL;

ALTER TABLE ONLY infra_operations
    ADD CONSTRAINT infra_operations_node_id_fkey FOREIGN KEY (node_id) REFERENCES cluster_nodes(id);

ALTER TABLE ONLY infra_operations
    ADD CONSTRAINT infra_operations_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY ingress_routes
    ADD CONSTRAINT ingress_routes_certificate_id_fkey FOREIGN KEY (certificate_id) REFERENCES certificates(id);

ALTER TABLE ONLY ingress_routes
    ADD CONSTRAINT ingress_routes_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY ingress_routes
    ADD CONSTRAINT ingress_routes_environment_id_fkey FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE ONLY ingress_routes
    ADD CONSTRAINT ingress_routes_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY machine_connect_tokens
    ADD CONSTRAINT machine_connect_tokens_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY machine_connect_tokens
    ADD CONSTRAINT machine_connect_tokens_machine_id_fkey FOREIGN KEY (machine_id) REFERENCES machines(id);

ALTER TABLE ONLY machine_connect_tokens
    ADD CONSTRAINT machine_connect_tokens_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY machine_credentials
    ADD CONSTRAINT machine_credentials_machine_id_fkey FOREIGN KEY (machine_id) REFERENCES machines(id);

ALTER TABLE ONLY machine_credentials
    ADD CONSTRAINT machine_credentials_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY machine_tool_quotas
    ADD CONSTRAINT machine_tool_quotas_machine_id_fkey FOREIGN KEY (machine_id) REFERENCES machines(id);

ALTER TABLE ONLY machine_tool_quotas
    ADD CONSTRAINT machine_tool_quotas_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY machine_update_operations
    ADD CONSTRAINT machine_update_operations_actor_id_fkey FOREIGN KEY (actor_id) REFERENCES users(id);

ALTER TABLE ONLY machine_update_operations
    ADD CONSTRAINT machine_update_operations_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY machines
    ADD CONSTRAINT machines_owner_user_id_fkey FOREIGN KEY (owner_user_id) REFERENCES users(id);

ALTER TABLE ONLY machines
    ADD CONSTRAINT machines_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY monitoring_configs
    ADD CONSTRAINT monitoring_configs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY monitoring_dashboards
    ADD CONSTRAINT monitoring_dashboards_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY monitoring_settings
    ADD CONSTRAINT monitoring_settings_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY notification_preferences
    ADD CONSTRAINT notification_preferences_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY notification_preferences
    ADD CONSTRAINT notification_preferences_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY notifications
    ADD CONSTRAINT notifications_recipient_user_id_fkey FOREIGN KEY (recipient_user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY notifications
    ADD CONSTRAINT notifications_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY object_agent_assignments
    ADD CONSTRAINT object_agent_assignments_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES agents(id) ON DELETE CASCADE;

ALTER TABLE ONLY object_agent_assignments
    ADD CONSTRAINT object_agent_assignments_assigned_by_fkey FOREIGN KEY (assigned_by) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY object_agent_assignments
    ADD CONSTRAINT object_agent_assignments_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY operation_journal
    ADD CONSTRAINT operation_journal_requested_by_fkey FOREIGN KEY (requested_by) REFERENCES users(id);

ALTER TABLE ONLY password_resets
    ADD CONSTRAINT password_resets_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id);

ALTER TABLE ONLY project_apps
    ADD CONSTRAINT project_apps_linked_by_fkey FOREIGN KEY (linked_by) REFERENCES users(id);

ALTER TABLE ONLY project_apps
    ADD CONSTRAINT project_apps_project_id_fkey FOREIGN KEY (project_id) REFERENCES projects(id);

ALTER TABLE ONLY project_apps
    ADD CONSTRAINT project_apps_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY projects
    ADD CONSTRAINT projects_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY projects
    ADD CONSTRAINT projects_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY release_targets
    ADD CONSTRAINT release_targets_cluster_id_fkey FOREIGN KEY (cluster_id) REFERENCES clusters(id);

ALTER TABLE ONLY release_targets
    ADD CONSTRAINT release_targets_environment_id_fkey FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE ONLY release_targets
    ADD CONSTRAINT release_targets_release_id_fkey FOREIGN KEY (release_id) REFERENCES releases(id) ON DELETE CASCADE;

ALTER TABLE ONLY release_targets
    ADD CONSTRAINT release_targets_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY releases
    ADD CONSTRAINT releases_app_version_id_fkey FOREIGN KEY (app_version_id) REFERENCES app_versions(id);

ALTER TABLE ONLY releases
    ADD CONSTRAINT releases_environment_id_fkey FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE ONLY releases
    ADD CONSTRAINT releases_retry_of_release_id_fkey FOREIGN KEY (retry_of_release_id) REFERENCES releases(id);

ALTER TABLE ONLY releases
    ADD CONSTRAINT releases_rollback_of_release_id_fkey FOREIGN KEY (rollback_of_release_id) REFERENCES releases(id);

ALTER TABLE ONLY releases
    ADD CONSTRAINT releases_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY resource_samples
    ADD CONSTRAINT resource_samples_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY run_attempts
    ADD CONSTRAINT run_attempts_machine_id_fkey FOREIGN KEY (machine_id) REFERENCES machines(id);

ALTER TABLE ONLY run_attempts
    ADD CONSTRAINT run_attempts_run_id_fkey FOREIGN KEY (run_id) REFERENCES runs(id);

ALTER TABLE ONLY run_attempts
    ADD CONSTRAINT run_attempts_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY run_contexts
    ADD CONSTRAINT run_contexts_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES agents(id);

ALTER TABLE ONLY run_contexts
    ADD CONSTRAINT run_contexts_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id);

ALTER TABLE ONLY run_contexts
    ADD CONSTRAINT run_contexts_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY run_inputs
    ADD CONSTRAINT run_inputs_message_id_fkey FOREIGN KEY (message_id) REFERENCES topic_messages(id);

ALTER TABLE ONLY run_inputs
    ADD CONSTRAINT run_inputs_run_id_fkey FOREIGN KEY (run_id) REFERENCES runs(id);

ALTER TABLE ONLY run_inputs
    ADD CONSTRAINT run_inputs_work_item_id_fkey FOREIGN KEY (work_item_id) REFERENCES topic_work_items(id);

ALTER TABLE ONLY run_inputs
    ADD CONSTRAINT run_inputs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY run_log_chunks
    ADD CONSTRAINT run_log_chunks_attempt_id_fkey FOREIGN KEY (attempt_id) REFERENCES run_attempts(id);

ALTER TABLE ONLY run_log_chunks
    ADD CONSTRAINT run_log_chunks_run_id_fkey FOREIGN KEY (run_id) REFERENCES runs(id);

ALTER TABLE ONLY run_log_chunks
    ADD CONSTRAINT run_log_chunks_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES agents(id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_machine_id_fkey FOREIGN KEY (machine_id) REFERENCES machines(id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_origin_user_id_fkey FOREIGN KEY (origin_user_id) REFERENCES users(id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_result_message_id_fkey FOREIGN KEY (result_message_id) REFERENCES topic_messages(id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_round_id_fkey FOREIGN KEY (round_id) REFERENCES topic_rounds(id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_work_item_id_fkey FOREIGN KEY (work_item_id) REFERENCES topic_work_items(id);

ALTER TABLE ONLY runs
    ADD CONSTRAINT runs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY secrets
    ADD CONSTRAINT secrets_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY sessions
    ADD CONSTRAINT sessions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id);

ALTER TABLE ONLY shell_frames
    ADD CONSTRAINT shell_frames_session_id_fkey FOREIGN KEY (session_id) REFERENCES shell_sessions(id) ON DELETE CASCADE;

ALTER TABLE ONLY shell_sessions
    ADD CONSTRAINT shell_sessions_cluster_id_fkey FOREIGN KEY (cluster_id) REFERENCES clusters(id);

ALTER TABLE ONLY shell_sessions
    ADD CONSTRAINT shell_sessions_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY shell_sessions
    ADD CONSTRAINT shell_sessions_machine_id_fkey FOREIGN KEY (machine_id) REFERENCES machines(id);

ALTER TABLE ONLY shell_sessions
    ADD CONSTRAINT shell_sessions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY skill_versions
    ADD CONSTRAINT skill_versions_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY skill_versions
    ADD CONSTRAINT skill_versions_skill_id_fkey FOREIGN KEY (skill_id) REFERENCES skills(id);

ALTER TABLE ONLY skill_versions
    ADD CONSTRAINT skill_versions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY skills
    ADD CONSTRAINT skills_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY skills
    ADD CONSTRAINT skills_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY topic_agent_state
    ADD CONSTRAINT topic_agent_state_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES agents(id);

ALTER TABLE ONLY topic_agent_state
    ADD CONSTRAINT topic_agent_state_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id);

ALTER TABLE ONLY topic_agent_state
    ADD CONSTRAINT topic_agent_state_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY topic_conclusions
    ADD CONSTRAINT topic_conclusions_child_topic_id_fkey FOREIGN KEY (child_topic_id) REFERENCES topics(id);

ALTER TABLE ONLY topic_conclusions
    ADD CONSTRAINT topic_conclusions_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY topic_conclusions
    ADD CONSTRAINT topic_conclusions_message_id_fkey FOREIGN KEY (message_id) REFERENCES topic_messages(id);

ALTER TABLE ONLY topic_conclusions
    ADD CONSTRAINT topic_conclusions_parent_topic_id_fkey FOREIGN KEY (parent_topic_id) REFERENCES topics(id);

ALTER TABLE ONLY topic_conclusions
    ADD CONSTRAINT topic_conclusions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY topic_handoffs
    ADD CONSTRAINT topic_handoffs_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY topic_handoffs
    ADD CONSTRAINT topic_handoffs_decision_id_fkey FOREIGN KEY (decision_id) REFERENCES topic_routing_decisions(id);

ALTER TABLE ONLY topic_handoffs
    ADD CONSTRAINT topic_handoffs_from_agent_id_fkey FOREIGN KEY (from_agent_id) REFERENCES agents(id);

ALTER TABLE ONLY topic_handoffs
    ADD CONSTRAINT topic_handoffs_message_id_fkey FOREIGN KEY (message_id) REFERENCES topic_messages(id);

ALTER TABLE ONLY topic_handoffs
    ADD CONSTRAINT topic_handoffs_to_agent_id_fkey FOREIGN KEY (to_agent_id) REFERENCES agents(id);

ALTER TABLE ONLY topic_handoffs
    ADD CONSTRAINT topic_handoffs_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id);

ALTER TABLE ONLY topic_handoffs
    ADD CONSTRAINT topic_handoffs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY topic_message_attachments
    ADD CONSTRAINT topic_message_attachments_file_id_fkey FOREIGN KEY (file_id) REFERENCES files(id);

ALTER TABLE ONLY topic_message_attachments
    ADD CONSTRAINT topic_message_attachments_message_id_fkey FOREIGN KEY (message_id) REFERENCES topic_messages(id);

ALTER TABLE ONLY topic_message_attachments
    ADD CONSTRAINT topic_message_attachments_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY topic_messages
    ADD CONSTRAINT topic_messages_caused_by_fkey FOREIGN KEY (caused_by) REFERENCES users(id);

ALTER TABLE ONLY topic_messages
    ADD CONSTRAINT topic_messages_round_id_fkey FOREIGN KEY (round_id) REFERENCES topic_rounds(id);

ALTER TABLE ONLY topic_messages
    ADD CONSTRAINT topic_messages_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id);

ALTER TABLE ONLY topic_messages
    ADD CONSTRAINT topic_messages_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY topic_participants
    ADD CONSTRAINT topic_participants_added_by_fkey FOREIGN KEY (added_by) REFERENCES users(id);

ALTER TABLE ONLY topic_participants
    ADD CONSTRAINT topic_participants_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id);

ALTER TABLE ONLY topic_participants
    ADD CONSTRAINT topic_participants_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY topic_rounds
    ADD CONSTRAINT topic_rounds_ended_by_fkey FOREIGN KEY (ended_by) REFERENCES users(id);

ALTER TABLE ONLY topic_rounds
    ADD CONSTRAINT topic_rounds_opened_by_fkey FOREIGN KEY (opened_by) REFERENCES users(id);

ALTER TABLE ONLY topic_rounds
    ADD CONSTRAINT topic_rounds_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id);

ALTER TABLE ONLY topic_rounds
    ADD CONSTRAINT topic_rounds_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY topic_routing_decisions
    ADD CONSTRAINT topic_routing_decisions_automation_id_fkey FOREIGN KEY (automation_id) REFERENCES workflows(id);

ALTER TABLE ONLY topic_routing_decisions
    ADD CONSTRAINT topic_routing_decisions_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY topic_routing_decisions
    ADD CONSTRAINT topic_routing_decisions_from_agent_id_fkey FOREIGN KEY (from_agent_id) REFERENCES agents(id);

ALTER TABLE ONLY topic_routing_decisions
    ADD CONSTRAINT topic_routing_decisions_round_id_fkey FOREIGN KEY (round_id) REFERENCES topic_rounds(id);

ALTER TABLE ONLY topic_routing_decisions
    ADD CONSTRAINT topic_routing_decisions_source_run_id_fkey FOREIGN KEY (source_run_id) REFERENCES runs(id);

ALTER TABLE ONLY topic_routing_decisions
    ADD CONSTRAINT topic_routing_decisions_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id);

ALTER TABLE ONLY topic_routing_decisions
    ADD CONSTRAINT topic_routing_decisions_workflow_run_id_fkey FOREIGN KEY (workflow_run_id) REFERENCES workflow_runs(id);

ALTER TABLE ONLY topic_routing_decisions
    ADD CONSTRAINT topic_routing_decisions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY topic_work_items
    ADD CONSTRAINT topic_work_items_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES agents(id);

ALTER TABLE ONLY topic_work_items
    ADD CONSTRAINT topic_work_items_origin_user_id_fkey FOREIGN KEY (origin_user_id) REFERENCES users(id);

ALTER TABLE ONLY topic_work_items
    ADD CONSTRAINT topic_work_items_round_id_fkey FOREIGN KEY (round_id) REFERENCES topic_rounds(id);

ALTER TABLE ONLY topic_work_items
    ADD CONSTRAINT topic_work_items_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id);

ALTER TABLE ONLY topic_work_items
    ADD CONSTRAINT topic_work_items_trigger_message_id_fkey FOREIGN KEY (trigger_message_id) REFERENCES topic_messages(id);

ALTER TABLE ONLY topic_work_items
    ADD CONSTRAINT topic_work_items_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY topics
    ADD CONSTRAINT topics_automation_id_fkey FOREIGN KEY (automation_id) REFERENCES automations(id);

ALTER TABLE ONLY topics
    ADD CONSTRAINT topics_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY topics
    ADD CONSTRAINT topics_group_first_handler_id_fkey FOREIGN KEY (group_first_handler_id) REFERENCES agents(id);

ALTER TABLE ONLY topics
    ADD CONSTRAINT topics_group_id_fkey FOREIGN KEY (group_id) REFERENCES work_groups(id);

ALTER TABLE ONLY topics
    ADD CONSTRAINT topics_parent_topic_id_fkey FOREIGN KEY (parent_topic_id) REFERENCES topics(id);

ALTER TABLE ONLY topics
    ADD CONSTRAINT topics_project_id_fkey FOREIGN KEY (project_id) REFERENCES projects(id);

ALTER TABLE ONLY topics
    ADD CONSTRAINT topics_started_by_fkey FOREIGN KEY (started_by) REFERENCES users(id);

ALTER TABLE ONLY topics
    ADD CONSTRAINT topics_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY user_identities
    ADD CONSTRAINT user_identities_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id);

ALTER TABLE ONLY work_group_members
    ADD CONSTRAINT work_group_members_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES agents(id);

ALTER TABLE ONLY work_group_members
    ADD CONSTRAINT work_group_members_group_id_fkey FOREIGN KEY (group_id) REFERENCES work_groups(id);

ALTER TABLE ONLY work_group_members
    ADD CONSTRAINT work_group_members_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY work_groups
    ADD CONSTRAINT work_groups_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY work_groups
    ADD CONSTRAINT work_groups_first_handler_agent_id_fkey FOREIGN KEY (first_handler_agent_id) REFERENCES agents(id);

ALTER TABLE ONLY work_groups
    ADD CONSTRAINT work_groups_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY workflow_event_fires
    ADD CONSTRAINT workflow_event_fires_run_id_fkey FOREIGN KEY (run_id) REFERENCES workflow_runs(id);

ALTER TABLE ONLY workflow_event_fires
    ADD CONSTRAINT workflow_event_fires_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id);

ALTER TABLE ONLY workflow_event_fires
    ADD CONSTRAINT workflow_event_fires_workflow_id_fkey FOREIGN KEY (workflow_id) REFERENCES workflows(id);

ALTER TABLE ONLY workflow_event_fires
    ADD CONSTRAINT workflow_event_fires_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY workflow_run_steps
    ADD CONSTRAINT workflow_run_steps_decision_id_fkey FOREIGN KEY (decision_id) REFERENCES topic_routing_decisions(id);

ALTER TABLE ONLY workflow_run_steps
    ADD CONSTRAINT workflow_run_steps_run_id_fkey FOREIGN KEY (run_id) REFERENCES workflow_runs(id) ON DELETE CASCADE;

ALTER TABLE ONLY workflow_run_steps
    ADD CONSTRAINT workflow_run_steps_work_item_id_fkey FOREIGN KEY (work_item_id) REFERENCES topic_work_items(id) ON DELETE SET NULL;

ALTER TABLE ONLY workflow_run_steps
    ADD CONSTRAINT workflow_run_steps_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY workflow_runs
    ADD CONSTRAINT workflow_runs_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY workflow_runs
    ADD CONSTRAINT workflow_runs_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id);

ALTER TABLE ONLY workflow_runs
    ADD CONSTRAINT workflow_runs_workflow_id_fkey FOREIGN KEY (workflow_id) REFERENCES workflows(id);

ALTER TABLE ONLY workflow_runs
    ADD CONSTRAINT workflow_runs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY workflows
    ADD CONSTRAINT workflows_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY workflows
    ADD CONSTRAINT workflows_work_group_id_fkey FOREIGN KEY (work_group_id) REFERENCES work_groups(id);

ALTER TABLE ONLY workflows
    ADD CONSTRAINT workflows_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY workspace_build_machines
    ADD CONSTRAINT workspace_build_machines_machine_id_fkey FOREIGN KEY (machine_id) REFERENCES machines(id) ON DELETE CASCADE;

ALTER TABLE ONLY workspace_build_machines
    ADD CONSTRAINT workspace_build_machines_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY workspace_build_targets
    ADD CONSTRAINT workspace_build_targets_updated_by_fkey FOREIGN KEY (updated_by) REFERENCES users(id);

ALTER TABLE ONLY workspace_build_targets
    ADD CONSTRAINT workspace_build_targets_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY workspace_deletions
    ADD CONSTRAINT workspace_deletions_requested_by_fkey FOREIGN KEY (requested_by) REFERENCES users(id);

ALTER TABLE ONLY workspace_deletions
    ADD CONSTRAINT workspace_deletions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY workspace_invitations
    ADD CONSTRAINT workspace_invitations_accepted_user_id_fkey FOREIGN KEY (accepted_user_id) REFERENCES users(id);

ALTER TABLE ONLY workspace_invitations
    ADD CONSTRAINT workspace_invitations_invited_by_fkey FOREIGN KEY (invited_by) REFERENCES users(id);

ALTER TABLE ONLY workspace_invitations
    ADD CONSTRAINT workspace_invitations_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY workspace_links
    ADD CONSTRAINT workspace_links_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY workspace_links
    ADD CONSTRAINT workspace_links_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY workspace_members
    ADD CONSTRAINT workspace_members_role_fk FOREIGN KEY (role_id, workspace_id) REFERENCES workspace_roles(id, workspace_id) ON DELETE SET NULL (role_id);

ALTER TABLE ONLY workspace_members
    ADD CONSTRAINT workspace_members_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id);

ALTER TABLE ONLY workspace_members
    ADD CONSTRAINT workspace_members_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY workspace_model_quota_members
    ADD CONSTRAINT workspace_model_quota_members_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id);

ALTER TABLE ONLY workspace_model_quota_members
    ADD CONSTRAINT workspace_model_quota_members_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY workspace_model_quotas
    ADD CONSTRAINT workspace_model_quotas_updated_by_fkey FOREIGN KEY (updated_by) REFERENCES users(id);

ALTER TABLE ONLY workspace_model_quotas
    ADD CONSTRAINT workspace_model_quotas_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY workspace_model_services
    ADD CONSTRAINT workspace_model_services_secret_id_fkey FOREIGN KEY (secret_id) REFERENCES secrets(id);

ALTER TABLE ONLY workspace_model_services
    ADD CONSTRAINT workspace_model_services_updated_by_fkey FOREIGN KEY (updated_by) REFERENCES users(id);

ALTER TABLE ONLY workspace_model_services
    ADD CONSTRAINT workspace_model_services_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);

ALTER TABLE ONLY workspace_repo_caches
    ADD CONSTRAINT workspace_repo_caches_machine_id_fkey FOREIGN KEY (machine_id) REFERENCES machines(id) ON DELETE CASCADE;

ALTER TABLE ONLY workspace_repo_caches
    ADD CONSTRAINT workspace_repo_caches_repo_id_fkey FOREIGN KEY (repo_id) REFERENCES workspace_repos(id) ON DELETE CASCADE;

ALTER TABLE ONLY workspace_repo_caches
    ADD CONSTRAINT workspace_repo_caches_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY workspace_repos
    ADD CONSTRAINT workspace_repos_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY workspace_roles
    ADD CONSTRAINT workspace_roles_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id);
-- Comments

COMMENT ON COLUMN agent_config_versions.launch_args IS 'Per-agent launch arguments appended to the tool command line as separate array items, never through a shell';

COMMENT ON COLUMN agent_config_versions.restored_from_version IS 'Source version recorded when restored from history; NULL for a normal save';

COMMENT ON COLUMN agents.runtime_kind IS 'Runtime origin: machine for a selected host and tool, official for the bundled Pi, local for the desktop-bundled Pi';

COMMENT ON COLUMN agents.archived_at IS 'Set when the agent is archived; archived agents are hidden from the default list and can be restored';

COMMENT ON COLUMN app_env_configs.change_summary IS 'Change summary against the previous config version: runtime fields, image, variable keys, secret keys and scope deltas.';

COMMENT ON COLUMN app_env_configs.origin IS 'Version origin: save, restore or sync, including the source environment/version for sync/restore.';

COMMENT ON COLUMN machine_connect_tokens.kind IS 'Registration purpose: user for a regular host, desktop for the desktop local runtime';

COMMENT ON COLUMN machines.runtime_skills IS 'Runtime skills snapshot from the latest on-demand probe (cache; no longer written by heartbeats)';

COMMENT ON COLUMN machines.runtime_skills_probed_at IS 'Completion time of the latest runtime skill probe';

COMMENT ON COLUMN machines.skill_probe_requested_at IS 'Timestamp of a pending probe request; cleared once the Daemon claims it';

COMMENT ON COLUMN machines.skill_probe_paths IS 'Skill paths whose content this probe must return; cleared after the report';

COMMENT ON COLUMN machines.runtime_mcp_servers IS 'Runtime MCP servers found by the latest probe (name, transport and source only)';

COMMENT ON COLUMN machines.kind IS 'Machine purpose: user for a connected host, official for the bundled runtime, desktop for the desktop local runtime';

COMMENT ON COLUMN machines.owner_user_id IS 'Owner of a desktop local runtime; empty for other machine kinds';

COMMENT ON COLUMN machines.revocation_reason IS 'Revocation reason: admin_revoked by an administrator, user_disconnected by the user in the desktop app, replaced by a newer device of the same user, restored when re-registration is allowed again';

COMMENT ON COLUMN machines.device_id IS 'Hash of the physical host identity; the same machine record survives reinstalls and Daemon upgrades';

COMMENT ON COLUMN machines.bundled_tools IS 'Tools shipped with the host for the local runtime; not offered as machine clients';

COMMENT ON TABLE notification_preferences IS 'Per-user notification preferences; only explicit choices that differ from the defaults are stored';

COMMENT ON TABLE notifications IS 'In-app notifications; each row belongs to one recipient, so read state never affects other recipients';

COMMENT ON COLUMN notifications.event_id IS 'Source event; empty when the notification comes from a non-event fact such as connection state';

COMMENT ON COLUMN projects.links IS 'Public links (absolute http/https URLs) kept in the order they were entered';

COMMENT ON COLUMN projects.archived_at IS 'Set when the project is archived; linked apps and topics stay untouched';

COMMENT ON COLUMN run_attempts.model_service IS 'Workspace model service used by this attempt (official runtime and desktop-bundled Pi); counted against model quotas';

COMMENT ON TABLE run_log_chunks IS 'Run log chunks: every chunk of an attempt is kept until the run is deleted; there is no cross-run archive.';

COMMENT ON COLUMN topics.pinned_at IS 'Pinned timestamp; non-null means pinned and sorted first in lists';

COMMENT ON COLUMN topics.archived_at IS 'Archived timestamp; non-null means archived and hidden from the default topic list';

COMMENT ON COLUMN work_groups.archived_at IS 'Set when the work group is archived; roster, rules and existing topics stay untouched';

COMMENT ON COLUMN workflows.archived_at IS 'Set when the automation is archived; archived recipes do not schedule and are hidden from the default list';

COMMENT ON TABLE workspace_links IS 'Workspace-level public link suggestions (absolute http/https URLs)';

COMMENT ON COLUMN workspace_links.url IS 'Normalized public link URL, unique within the workspace';

COMMENT ON TABLE workspace_model_quota_members IS 'Per-member quota override; its presence replaces the policy limit and 0 means unlimited';

COMMENT ON TABLE workspace_model_quotas IS 'Official model usage limit; per_member applies per member, shared covers the whole workspace, and token_limit=0 means unlimited';

COMMENT ON COLUMN workspace_model_quotas.period IS 'Rolling window: day is 24 hours, week 7 days and month 30 days';

COMMENT ON TABLE workspace_model_services IS 'Model endpoints and model list for the official runtime; secrets are stored only as references';
-- Daily partitions

-- Pre-create daily log partitions around the current date so initial writes succeed immediately.
DO $$
DECLARE
    day_offset integer;
    day_start  timestamptz;
    day_end    timestamptz;
    part_name  text;
BEGIN
    FOR day_offset IN -1..3 LOOP
        day_start := date_trunc('day', now() AT TIME ZONE 'UTC') + make_interval(days => day_offset);
        day_end := day_start + interval '1 day';
        part_name := 'log_entries_' || to_char(day_start, 'YYYYMMDD');
        EXECUTE format(
            'CREATE TABLE IF NOT EXISTS %I PARTITION OF log_entries FOR VALUES FROM (%L) TO (%L)',
            part_name,
            day_start AT TIME ZONE 'UTC',
            day_end AT TIME ZONE 'UTC'
        );
    END LOOP;
END $$;

-- Pre-create daily metric partitions around the current date so initial writes succeed immediately.
DO $$
DECLARE
    day_offset integer;
    day_start  timestamptz;
    day_end    timestamptz;
    part_name  text;
BEGIN
    FOR day_offset IN -1..3 LOOP
        day_start := date_trunc('day', now() AT TIME ZONE 'UTC') + make_interval(days => day_offset);
        day_end := day_start + interval '1 day';
        part_name := 'metric_samples_' || to_char(day_start, 'YYYYMMDD');
        EXECUTE format(
            'CREATE TABLE IF NOT EXISTS %I PARTITION OF metric_samples FOR VALUES FROM (%L) TO (%L)',
            part_name,
            day_start AT TIME ZONE 'UTC',
            day_end AT TIME ZONE 'UTC'
        );
    END LOOP;
END $$;
