CREATE TABLE topic_decisions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    topic_id uuid NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
    title text NOT NULL,
    rationale text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'superseded', 'reverted')),
    decided_by_kind text NOT NULL CHECK (decided_by_kind IN ('user', 'agent')),
    decided_by_id uuid NOT NULL,
    decided_at timestamp with time zone NOT NULL DEFAULT now(),
    source_topic_id uuid REFERENCES topics(id) ON DELETE SET NULL,
    source_message_id uuid REFERENCES topic_messages(id) ON DELETE SET NULL,
    source_sequence bigint CHECK (source_sequence IS NULL OR source_sequence > 0),
    source_excerpt text NOT NULL DEFAULT '',
    references_json jsonb NOT NULL DEFAULT '[]'::jsonb,
    created_by_kind text NOT NULL CHECK (created_by_kind IN ('user', 'agent')),
    created_by_id uuid NOT NULL,
    created_at timestamp with time zone NOT NULL DEFAULT now(),
    updated_at timestamp with time zone NOT NULL DEFAULT now()
);

CREATE INDEX idx_topic_decisions_topic_order
    ON topic_decisions (workspace_id, topic_id, decided_at DESC, created_at DESC, id DESC);

CREATE INDEX idx_topic_decisions_source_message
    ON topic_decisions (workspace_id, source_message_id)
    WHERE source_message_id IS NOT NULL;
