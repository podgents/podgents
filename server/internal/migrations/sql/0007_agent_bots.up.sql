ALTER TABLE topics
    ADD COLUMN kind text DEFAULT 'standard'::text NOT NULL,
    ADD CONSTRAINT topics_kind_check CHECK (kind = ANY (ARRAY['standard'::text, 'bot_home'::text]));

CREATE INDEX topics_workspace_kind_idx
    ON topics (workspace_id, kind)
    WHERE deleted_at IS NULL;

CREATE TABLE agent_bots (
    agent_id uuid PRIMARY KEY REFERENCES agents(id) ON DELETE CASCADE,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    enabled boolean DEFAULT false NOT NULL,
    autonomy_paused boolean DEFAULT false NOT NULL,
    delegated_by uuid NOT NULL REFERENCES users(id),
    home_topic_id uuid REFERENCES topics(id) ON DELETE SET NULL,
    wake_slot_id text DEFAULT ''::text NOT NULL,
    quiet_hours jsonb DEFAULT '{"enabled": false, "start": "22:00", "end": "08:00", "timezone": "UTC"}'::jsonb NOT NULL,
    daily_wake_limit integer DEFAULT 48 NOT NULL,
    daily_token_budget bigint DEFAULT 0 NOT NULL,
    min_wake_interval_seconds integer DEFAULT 60 NOT NULL,
    heartbeat_enabled boolean DEFAULT false NOT NULL,
    heartbeat_interval_minutes integer DEFAULT 60 NOT NULL,
    heartbeat_prompt text DEFAULT ''::text NOT NULL,
    next_heartbeat_at timestamp with time zone,
    version integer DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT agent_bots_daily_wake_limit_check CHECK (daily_wake_limit >= 0),
    CONSTRAINT agent_bots_daily_token_budget_check CHECK (daily_token_budget >= 0),
    CONSTRAINT agent_bots_min_wake_interval_check CHECK (min_wake_interval_seconds >= 0),
    CONSTRAINT agent_bots_heartbeat_interval_check CHECK (heartbeat_interval_minutes >= 5)
);

CREATE INDEX agent_bots_workspace_enabled_idx
    ON agent_bots (workspace_id, enabled);

CREATE UNIQUE INDEX agent_bots_home_topic_idx
    ON agent_bots (home_topic_id)
    WHERE home_topic_id IS NOT NULL;

CREATE INDEX agent_bots_next_heartbeat_idx
    ON agent_bots (next_heartbeat_at)
    WHERE enabled AND NOT autonomy_paused AND heartbeat_enabled AND next_heartbeat_at IS NOT NULL;

CREATE TABLE agent_bot_memories (
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    content text DEFAULT ''::text NOT NULL,
    max_bytes integer DEFAULT 8192 NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    updated_by_kind text DEFAULT 'user'::text NOT NULL,
    updated_by_id text DEFAULT ''::text NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    PRIMARY KEY (workspace_id, agent_id),
    CONSTRAINT agent_bot_memories_max_bytes_check CHECK (max_bytes > 0),
    CONSTRAINT agent_bot_memories_content_bytes_check CHECK (octet_length(content) <= max_bytes),
    CONSTRAINT agent_bot_memories_updated_by_kind_check CHECK (updated_by_kind = ANY (ARRAY['user'::text, 'agent'::text, 'system'::text]))
);

CREATE TABLE agent_bot_todos (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    title text NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'open'::text NOT NULL,
    due_at timestamp with time zone,
    follow_up_at timestamp with time zone,
    created_by_kind text DEFAULT 'user'::text NOT NULL,
    created_by_id text DEFAULT ''::text NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT agent_bot_todos_status_check CHECK (status = ANY (ARRAY['open'::text, 'done'::text, 'cancelled'::text])),
    CONSTRAINT agent_bot_todos_created_by_kind_check CHECK (created_by_kind = ANY (ARRAY['user'::text, 'agent'::text, 'system'::text]))
);

CREATE INDEX agent_bot_todos_agent_status_idx
    ON agent_bot_todos (workspace_id, agent_id, status, due_at, follow_up_at, created_at);

CREATE TABLE agent_bot_wakeups (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    source text NOT NULL,
    source_id text DEFAULT ''::text NOT NULL,
    todo_id uuid REFERENCES agent_bot_todos(id) ON DELETE SET NULL,
    prompt text DEFAULT ''::text NOT NULL,
    slot_id text DEFAULT ''::text NOT NULL,
    scheduled_at timestamp with time zone NOT NULL,
    status text DEFAULT 'scheduled'::text NOT NULL,
    run_id uuid REFERENCES runs(id) ON DELETE SET NULL,
    work_item_id uuid REFERENCES topic_work_items(id) ON DELETE SET NULL,
    reason text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT agent_bot_wakeups_source_check CHECK (source = ANY (ARRAY['followup'::text, 'routine'::text, 'heartbeat'::text, 'alert'::text, 'manual_wake'::text])),
    CONSTRAINT agent_bot_wakeups_status_check CHECK (status = ANY (ARRAY['scheduled'::text, 'queued'::text, 'running'::text, 'completed'::text, 'silent'::text, 'skipped_quiet_hours'::text, 'skipped_budget'::text, 'skipped_done'::text, 'failed'::text, 'cancelled'::text]))
);

CREATE INDEX agent_bot_wakeups_due_idx
    ON agent_bot_wakeups (scheduled_at)
    WHERE status = 'scheduled';

CREATE INDEX agent_bot_wakeups_agent_created_idx
    ON agent_bot_wakeups (workspace_id, agent_id, created_at DESC);

CREATE INDEX agent_bot_wakeups_run_idx
    ON agent_bot_wakeups (workspace_id, run_id)
    WHERE run_id IS NOT NULL;

CREATE INDEX agent_bot_wakeups_work_item_idx
    ON agent_bot_wakeups (workspace_id, work_item_id)
    WHERE work_item_id IS NOT NULL;

ALTER TABLE workflows
    ADD COLUMN bot_agent_id uuid REFERENCES agents(id) ON DELETE SET NULL,
    ADD COLUMN target_topic_id uuid REFERENCES topics(id) ON DELETE SET NULL,
    ADD COLUMN silent_on_no_reply boolean DEFAULT false NOT NULL,
    ADD COLUMN slot_id text DEFAULT ''::text NOT NULL;

CREATE INDEX workflows_bot_agent_idx
    ON workflows (workspace_id, bot_agent_id)
    WHERE deleted_at IS NULL AND bot_agent_id IS NOT NULL;
