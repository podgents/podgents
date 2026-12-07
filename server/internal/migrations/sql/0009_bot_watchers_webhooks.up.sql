CREATE TABLE agent_bot_watchers (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    name text NOT NULL,
    kind text NOT NULL,
    target text NOT NULL,
    config jsonb DEFAULT '{}'::jsonb NOT NULL,
    filter jsonb DEFAULT '{}'::jsonb NOT NULL,
    prompt text DEFAULT ''::text NOT NULL,
    slot_id text DEFAULT ''::text NOT NULL,
    interval_minutes integer DEFAULT 15 NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    last_digest text DEFAULT ''::text NOT NULL,
    last_snapshot text DEFAULT ''::text NOT NULL,
    last_checked_at timestamp with time zone,
    last_changed_at timestamp with time zone,
    last_error text DEFAULT ''::text NOT NULL,
    next_check_at timestamp with time zone,
    claimed_at timestamp with time zone,
    claimed_by_machine_id uuid REFERENCES machines(id) ON DELETE SET NULL,
    force_run_requested_at timestamp with time zone,
    skip_unchanged_count bigint DEFAULT 0 NOT NULL,
    skip_filtered_count bigint DEFAULT 0 NOT NULL,
    trigger_count bigint DEFAULT 0 NOT NULL,
    created_by_kind text DEFAULT 'user'::text NOT NULL,
    created_by_id text DEFAULT ''::text NOT NULL,
    origin_user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    version integer DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT agent_bot_watchers_kind_check CHECK (kind = ANY (ARRAY['http'::text, 'command'::text, 'file'::text])),
    CONSTRAINT agent_bot_watchers_interval_check CHECK (interval_minutes >= 5 AND interval_minutes <= 1440),
    CONSTRAINT agent_bot_watchers_created_by_kind_check CHECK (created_by_kind = ANY (ARRAY['user'::text, 'agent'::text, 'system'::text])),
    CONSTRAINT agent_bot_watchers_counts_check CHECK (skip_unchanged_count >= 0 AND skip_filtered_count >= 0 AND trigger_count >= 0)
);

CREATE INDEX agent_bot_watchers_agent_idx
    ON agent_bot_watchers (workspace_id, agent_id, created_at ASC, id ASC);

CREATE INDEX agent_bot_watchers_http_due_idx
    ON agent_bot_watchers (next_check_at ASC, id ASC)
    WHERE enabled AND kind = 'http' AND next_check_at IS NOT NULL;

CREATE INDEX agent_bot_watchers_daemon_due_idx
    ON agent_bot_watchers (workspace_id, next_check_at ASC, id ASC)
    WHERE kind = ANY (ARRAY['command'::text, 'file'::text])
      AND ((enabled AND next_check_at IS NOT NULL) OR force_run_requested_at IS NOT NULL);

CREATE TABLE agent_bot_webhooks (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    name text NOT NULL,
    path_token text NOT NULL,
    secret_id uuid NOT NULL REFERENCES secrets(id),
    secret_version integer DEFAULT 1 NOT NULL,
    event_types text[] DEFAULT '{}'::text[] NOT NULL,
    keywords text[] DEFAULT '{}'::text[] NOT NULL,
    field_filters jsonb DEFAULT '[]'::jsonb NOT NULL,
    prompt text DEFAULT ''::text NOT NULL,
    slot_id text DEFAULT ''::text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    last_received_at timestamp with time zone,
    last_triggered_at timestamp with time zone,
    skip_filtered_count bigint DEFAULT 0 NOT NULL,
    trigger_count bigint DEFAULT 0 NOT NULL,
    created_by_kind text DEFAULT 'user'::text NOT NULL,
    created_by_id text DEFAULT ''::text NOT NULL,
    origin_user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    version integer DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT agent_bot_webhooks_secret_version_check CHECK (secret_version >= 1),
    CONSTRAINT agent_bot_webhooks_created_by_kind_check CHECK (created_by_kind = ANY (ARRAY['user'::text, 'agent'::text, 'system'::text])),
    CONSTRAINT agent_bot_webhooks_counts_check CHECK (skip_filtered_count >= 0 AND trigger_count >= 0)
);

CREATE UNIQUE INDEX agent_bot_webhooks_path_token_idx
    ON agent_bot_webhooks (path_token);

CREATE INDEX agent_bot_webhooks_agent_idx
    ON agent_bot_webhooks (workspace_id, agent_id, created_at ASC, id ASC);

CREATE INDEX agent_bot_webhooks_secret_idx
    ON agent_bot_webhooks (secret_id);

CREATE TABLE agent_bot_webhook_deliveries (
    webhook_id uuid NOT NULL REFERENCES agent_bot_webhooks(id) ON DELETE CASCADE,
    delivery_id text NOT NULL,
    received_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    PRIMARY KEY (webhook_id, delivery_id)
);

CREATE INDEX agent_bot_webhook_deliveries_expires_idx
    ON agent_bot_webhook_deliveries (expires_at);

ALTER TABLE agent_bot_wakeups
    DROP CONSTRAINT agent_bot_wakeups_source_check,
    ADD CONSTRAINT agent_bot_wakeups_source_check
        CHECK (source = ANY (ARRAY['followup'::text, 'routine'::text, 'heartbeat'::text, 'alert'::text, 'manual_wake'::text, 'watcher'::text, 'webhook'::text])),
    DROP CONSTRAINT agent_bot_wakeups_status_check,
    ADD CONSTRAINT agent_bot_wakeups_status_check
        CHECK (status = ANY (ARRAY['scheduled'::text, 'queued'::text, 'running'::text, 'completed'::text, 'silent'::text, 'skipped_quiet_hours'::text, 'skipped_budget'::text, 'skipped_done'::text, 'skipped_unchanged'::text, 'skipped_filtered'::text, 'failed'::text, 'cancelled'::text])),
    ADD COLUMN provenance text DEFAULT ''::text NOT NULL,
    ADD CONSTRAINT agent_bot_wakeups_provenance_check
        CHECK (provenance = ANY (ARRAY[''::text, 'human'::text, 'automation'::text, 'followup'::text, 'routine'::text, 'heartbeat'::text, 'alert'::text, 'manual_wake'::text, 'watcher'::text, 'webhook'::text]));

ALTER TABLE runs
    ADD COLUMN provenance text DEFAULT 'human'::text NOT NULL,
    ADD CONSTRAINT runs_provenance_check
        CHECK (provenance = ANY (ARRAY['human'::text, 'automation'::text, 'followup'::text, 'routine'::text, 'heartbeat'::text, 'alert'::text, 'manual_wake'::text, 'watcher'::text, 'webhook'::text]));

UPDATE runs r
SET provenance = bw.source
FROM agent_bot_wakeups bw
WHERE bw.workspace_id = r.workspace_id
  AND bw.work_item_id = r.work_item_id
  AND bw.source IN ('followup', 'routine', 'heartbeat', 'alert', 'manual_wake', 'watcher', 'webhook');

UPDATE runs
SET provenance = 'automation'
WHERE provenance = 'human'
  AND trigger = 'automation';
