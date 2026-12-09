-- Cache-aware bot session continuity, adaptive TTL profiles, and internal session archives.

ALTER TABLE run_contexts
    ADD COLUMN IF NOT EXISTS session_started_at timestamptz,
    ADD COLUMN IF NOT EXISTS last_activity_at timestamptz,
    ADD COLUMN IF NOT EXISTS session_start_sequence bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS turn_count integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS context_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS context_window bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS estimated_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS observed_cache_ttl_seconds integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS last_bootstrap_tokens bigint NOT NULL DEFAULT 0;

ALTER TABLE run_attempts
    ADD COLUMN IF NOT EXISTS bootstrap_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS delta_tokens bigint NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS agent_cache_ttl_profiles (
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    scope_key text NOT NULL DEFAULT '',
    tool text NOT NULL,
    model text NOT NULL DEFAULT '',
    effective_ttl_seconds integer NOT NULL DEFAULT 0 CHECK (effective_ttl_seconds >= 0),
    observed_tier_ttl_seconds integer NOT NULL DEFAULT 0 CHECK (observed_tier_ttl_seconds >= 0),
    max_hit_idle_seconds integer NOT NULL DEFAULT 0 CHECK (max_hit_idle_seconds >= 0),
    min_miss_idle_seconds integer NOT NULL DEFAULT 0 CHECK (min_miss_idle_seconds >= 0),
    hit_samples integer NOT NULL DEFAULT 0 CHECK (hit_samples >= 0),
    miss_samples integer NOT NULL DEFAULT 0 CHECK (miss_samples >= 0),
    consecutive_misses integer NOT NULL DEFAULT 0 CHECK (consecutive_misses >= 0),
    short_idle_zero_cache_streak integer NOT NULL DEFAULT 0 CHECK (short_idle_zero_cache_streak >= 0),
    no_cache_detected boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, scope_key, tool, model)
);

CREATE TABLE IF NOT EXISTS agent_bot_session_archives (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    topic_id uuid NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
    tool text NOT NULL,
    session_epoch integer NOT NULL CHECK (session_epoch >= 1),
    prev_session_ref text NOT NULL DEFAULT '',
    start_sequence bigint NOT NULL DEFAULT 0 CHECK (start_sequence >= 0),
    end_sequence bigint NOT NULL DEFAULT 0 CHECK (end_sequence >= 0),
    message_count integer NOT NULL DEFAULT 0 CHECK (message_count >= 0),
    turn_count integer NOT NULL DEFAULT 0 CHECK (turn_count >= 0),
    last_context_tokens bigint NOT NULL DEFAULT 0 CHECK (last_context_tokens >= 0),
    rotation_reason text NOT NULL DEFAULT '',
    title text NOT NULL DEFAULT '',
    summary text NOT NULL DEFAULT '',
    summary_kind text NOT NULL DEFAULT 'extractive' CHECK (summary_kind IN ('extractive', 'llm')),
    started_at timestamptz,
    ended_at timestamptz NOT NULL DEFAULT now(),
    search_tsv tsvector GENERATED ALWAYS AS (
        setweight(to_tsvector('simple', coalesce(title, '')), 'A') ||
        setweight(to_tsvector('simple', coalesce(summary, '')), 'B')
    ) STORED,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, topic_id, agent_id, tool, session_epoch)
);

CREATE INDEX IF NOT EXISTS agent_bot_session_archives_agent_recent_idx
    ON agent_bot_session_archives (workspace_id, agent_id, ended_at DESC, session_epoch DESC);

CREATE INDEX IF NOT EXISTS agent_bot_session_archives_tsv_gin_idx
    ON agent_bot_session_archives USING gin (search_tsv);

CREATE INDEX IF NOT EXISTS agent_bot_session_archives_title_trgm_idx
    ON agent_bot_session_archives USING gin (title gin_trgm_ops);

CREATE INDEX IF NOT EXISTS agent_bot_session_archives_summary_trgm_idx
    ON agent_bot_session_archives USING gin (summary gin_trgm_ops);
