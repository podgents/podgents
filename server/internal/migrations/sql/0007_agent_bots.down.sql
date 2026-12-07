DROP INDEX IF EXISTS workflows_bot_agent_idx;

ALTER TABLE workflows
    DROP COLUMN IF EXISTS slot_id,
    DROP COLUMN IF EXISTS silent_on_no_reply,
    DROP COLUMN IF EXISTS target_topic_id,
    DROP COLUMN IF EXISTS bot_agent_id;

DROP TABLE IF EXISTS agent_bot_wakeups;
DROP TABLE IF EXISTS agent_bot_todos;
DROP TABLE IF EXISTS agent_bot_memories;
DROP TABLE IF EXISTS agent_bots;

DROP INDEX IF EXISTS topics_workspace_kind_idx;

ALTER TABLE topics
    DROP CONSTRAINT IF EXISTS topics_kind_check,
    DROP COLUMN IF EXISTS kind;
