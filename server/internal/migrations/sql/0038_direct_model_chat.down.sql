DROP INDEX IF EXISTS topics_workspace_direct_model_idx;
ALTER TABLE topics
    DROP COLUMN IF EXISTS direct_model_preset_id,
    DROP COLUMN IF EXISTS direct_model_agent_id;

DROP INDEX IF EXISTS agents_workspace_kind_idx;
DROP INDEX IF EXISTS agents_workspace_name;
CREATE UNIQUE INDEX agents_workspace_name
    ON agents USING btree (workspace_id, lower(name))
    WHERE ((deleted_at IS NULL) AND (archived_at IS NULL));

ALTER TABLE agents
    DROP CONSTRAINT IF EXISTS agents_kind_check,
    DROP COLUMN IF EXISTS kind;

DROP TABLE IF EXISTS workspace_direct_models;
