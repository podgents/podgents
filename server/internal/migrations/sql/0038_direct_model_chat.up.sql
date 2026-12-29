-- Direct model chat configuration per workspace and topic-scoped managed direct-model entities.

CREATE TABLE workspace_direct_models (
    workspace_id uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    default_runtime_kind text NOT NULL DEFAULT 'machine',
    default_machine_id uuid REFERENCES machines(id) ON DELETE SET NULL,
    default_tool text NOT NULL DEFAULT '',
    default_thinking_level text NOT NULL DEFAULT '',
    default_fast_mode boolean NOT NULL DEFAULT false,
    default_model_id text NOT NULL DEFAULT '',
    models jsonb NOT NULL DEFAULT '[]'::jsonb,
    updated_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamp with time zone NOT NULL DEFAULT now(),
    updated_at timestamp with time zone NOT NULL DEFAULT now(),
    CONSTRAINT workspace_direct_models_runtime_kind_check
        CHECK ((default_runtime_kind = ANY (ARRAY['machine'::text, 'official'::text, 'local'::text])))
);

ALTER TABLE agents
    ADD COLUMN kind text NOT NULL DEFAULT 'standard',
    ADD CONSTRAINT agents_kind_check
        CHECK ((kind = ANY (ARRAY['standard'::text, 'direct_model'::text])));

DROP INDEX IF EXISTS agents_workspace_name;
CREATE UNIQUE INDEX agents_workspace_name
    ON agents USING btree (workspace_id, lower(name))
    WHERE ((deleted_at IS NULL) AND (archived_at IS NULL) AND (kind = 'standard'::text));

CREATE INDEX agents_workspace_kind_idx
    ON agents (workspace_id, kind)
    WHERE (deleted_at IS NULL);

ALTER TABLE topics
    ADD COLUMN direct_model_agent_id uuid REFERENCES agents(id) ON DELETE SET NULL,
    ADD COLUMN direct_model_preset_id text NOT NULL DEFAULT '';

CREATE INDEX topics_workspace_direct_model_idx
    ON topics (workspace_id, direct_model_agent_id)
    WHERE ((direct_model_agent_id IS NOT NULL) AND (deleted_at IS NULL));
