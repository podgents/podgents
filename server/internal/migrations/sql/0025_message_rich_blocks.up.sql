ALTER TABLE topic_messages
    ADD COLUMN IF NOT EXISTS blocks jsonb DEFAULT '[]'::jsonb NOT NULL;

CREATE TABLE IF NOT EXISTS topic_message_interactions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    workspace_id uuid NOT NULL,
    topic_id uuid NOT NULL,
    message_id uuid NOT NULL,
    block_id text NOT NULL,
    kind text NOT NULL,
    actor_id uuid NOT NULL,
    payload jsonb DEFAULT '{}'::jsonb NOT NULL,
    reply_message_id uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT topic_message_interactions_pkey PRIMARY KEY (id),
    CONSTRAINT topic_message_interactions_kind_check CHECK (kind = ANY (ARRAY['form'::text, 'confirm'::text, 'checklist'::text])),
    CONSTRAINT topic_message_interactions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT topic_message_interactions_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES topics(id),
    CONSTRAINT topic_message_interactions_message_id_fkey FOREIGN KEY (message_id) REFERENCES topic_messages(id) ON DELETE CASCADE,
    CONSTRAINT topic_message_interactions_actor_id_fkey FOREIGN KEY (actor_id) REFERENCES users(id),
    CONSTRAINT topic_message_interactions_reply_message_id_fkey FOREIGN KEY (reply_message_id) REFERENCES topic_messages(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS topic_message_interactions_message_idx
    ON topic_message_interactions (workspace_id, topic_id, message_id, created_at);

CREATE UNIQUE INDEX IF NOT EXISTS topic_message_interactions_block_actor_uniq
    ON topic_message_interactions (workspace_id, message_id, block_id, actor_id);
