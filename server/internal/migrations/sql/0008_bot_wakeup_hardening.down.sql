DROP INDEX IF EXISTS agent_bot_wakeups_active_idx;
DROP INDEX IF EXISTS agent_bot_wakeups_work_item_idx;
CREATE INDEX agent_bot_wakeups_work_item_idx
    ON agent_bot_wakeups (workspace_id, work_item_id)
    WHERE work_item_id IS NOT NULL;

ALTER TABLE agent_bot_wakeups
    DROP CONSTRAINT IF EXISTS agent_bot_wakeups_created_by_kind_check,
    DROP COLUMN IF EXISTS origin_user_id,
    DROP COLUMN IF EXISTS created_by_id,
    DROP COLUMN IF EXISTS created_by_kind;
