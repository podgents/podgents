-- Bot seamless context management, session continuity state, and rolling summaries.

ALTER TABLE run_contexts
    ADD COLUMN session_epoch integer NOT NULL DEFAULT 1 CHECK (session_epoch >= 1),
    ADD COLUMN config_version integer NOT NULL DEFAULT 0,
    ADD COLUMN model text NOT NULL DEFAULT '',
    ADD COLUMN prefix_hash text NOT NULL DEFAULT '',
    ADD COLUMN last_synced_sequence bigint NOT NULL DEFAULT 0,
    ADD COLUMN memory_hash text NOT NULL DEFAULT '',
    ADD COLUMN todos_hash text NOT NULL DEFAULT '',
    ADD COLUMN context_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN context_window bigint NOT NULL DEFAULT 0,
    ADD COLUMN turn_count integer NOT NULL DEFAULT 0,
    ADD COLUMN last_input_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN last_cache_read_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN session_started_at timestamptz,
    ADD COLUMN last_activity_at timestamptz,
    ADD COLUMN pending_rotation_reason text NOT NULL DEFAULT '';

ALTER TABLE run_attempts
    ADD COLUMN session_epoch integer NOT NULL DEFAULT 1 CHECK (session_epoch >= 1);

ALTER TABLE agent_bots
    ADD COLUMN context_auto_compact boolean NOT NULL DEFAULT true,
    ADD COLUMN context_soft_limit_tokens integer NOT NULL DEFAULT 0
        CHECK (context_soft_limit_tokens >= 0 AND context_soft_limit_tokens <= 2000000),
    ADD COLUMN context_idle_refresh_minutes integer NOT NULL DEFAULT 45
        CHECK (context_idle_refresh_minutes >= 0 AND context_idle_refresh_minutes <= 1440);

CREATE TABLE agent_bot_context_summaries (
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    topic_id uuid NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
    summary text NOT NULL DEFAULT '',
    covered_through_sequence bigint NOT NULL DEFAULT 0,
    history_floor_sequence bigint NOT NULL DEFAULT 0,
    compaction_count integer NOT NULL DEFAULT 0,
    compactor_kind text NOT NULL DEFAULT '' CHECK (compactor_kind IN ('', 'llm', 'extractive')),
    last_compacted_at timestamptz,
    last_rotation_reason text NOT NULL DEFAULT '',
    last_rotated_at timestamptz,
    total_rotations integer NOT NULL DEFAULT 0,
    version integer NOT NULL DEFAULT 1,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, agent_id)
);

CREATE INDEX agent_bot_context_summaries_topic_idx
    ON agent_bot_context_summaries (workspace_id, topic_id);
