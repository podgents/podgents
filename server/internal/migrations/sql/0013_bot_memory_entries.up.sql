CREATE TABLE agent_bot_memory_entries (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    kind text NOT NULL,
    summary text NOT NULL,
    content text NOT NULL,
    tags text[] DEFAULT '{}'::text[] NOT NULL,
    importance smallint DEFAULT 3 NOT NULL,
    pinned boolean DEFAULT false NOT NULL,
    status text DEFAULT 'active'::text NOT NULL,
    superseded_by uuid REFERENCES agent_bot_memory_entries(id) ON DELETE SET NULL,
    recall_count integer DEFAULT 0 NOT NULL,
    last_recalled_at timestamp with time zone,
    source_kind text DEFAULT 'user'::text NOT NULL,
    source_id text DEFAULT ''::text NOT NULL,
    source_topic_id uuid REFERENCES topics(id) ON DELETE SET NULL,
    source_run_id uuid REFERENCES runs(id) ON DELETE SET NULL,
    provenance text DEFAULT ''::text NOT NULL,
    embedding bytea,
    embedding_model text DEFAULT ''::text NOT NULL,
    search_tsv tsvector GENERATED ALWAYS AS (
        setweight(to_tsvector('simple', coalesce(summary, '')), 'A') ||
        setweight(to_tsvector('simple', coalesce(content, '')), 'B')
    ) STORED,
    version integer DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    archived_at timestamp with time zone,
    CONSTRAINT agent_bot_memory_entries_kind_check CHECK (kind = ANY (ARRAY['semantic'::text, 'episodic'::text, 'procedural'::text])),
    CONSTRAINT agent_bot_memory_entries_importance_check CHECK (importance >= 1 AND importance <= 5),
    CONSTRAINT agent_bot_memory_entries_status_check CHECK (status = ANY (ARRAY['active'::text, 'superseded'::text, 'archived'::text])),
    CONSTRAINT agent_bot_memory_entries_source_kind_check CHECK (source_kind = ANY (ARRAY['user'::text, 'agent'::text, 'system'::text])),
    CONSTRAINT agent_bot_memory_entries_recall_count_check CHECK (recall_count >= 0)
);

CREATE INDEX agent_bot_memory_entries_agent_status_idx
    ON agent_bot_memory_entries (workspace_id, agent_id, status, pinned DESC, updated_at DESC);

CREATE INDEX agent_bot_memory_entries_agent_kind_idx
    ON agent_bot_memory_entries (workspace_id, agent_id, kind, status);

CREATE INDEX agent_bot_memory_entries_tags_gin_idx
    ON agent_bot_memory_entries USING gin (tags);

CREATE INDEX agent_bot_memory_entries_tsv_gin_idx
    ON agent_bot_memory_entries USING gin (search_tsv);

CREATE INDEX agent_bot_memory_entries_trgm_summary_idx
    ON agent_bot_memory_entries USING gin (summary gin_trgm_ops);

CREATE INDEX agent_bot_memory_entries_trgm_content_idx
    ON agent_bot_memory_entries USING gin (content gin_trgm_ops);
