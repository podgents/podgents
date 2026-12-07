ALTER TABLE agent_bot_wakeups
    ADD COLUMN created_by_kind text DEFAULT 'system'::text NOT NULL,
    ADD COLUMN created_by_id text DEFAULT ''::text NOT NULL,
    ADD COLUMN origin_user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    ADD CONSTRAINT agent_bot_wakeups_created_by_kind_check
        CHECK (created_by_kind = ANY (ARRAY['user'::text, 'agent'::text, 'system'::text]));

-- Backfill user-created followup and manual_wake rows where source_id matches a valid user ID.
UPDATE agent_bot_wakeups w
SET created_by_kind = 'user',
    created_by_id = w.source_id,
    origin_user_id = u.id
FROM users u
WHERE w.source IN ('followup', 'manual_wake')
  AND w.source_id <> ''
  AND u.id::text = w.source_id;

-- Backfill agent-created followup and manual_wake rows where source_id matches an agent ID.
UPDATE agent_bot_wakeups w
SET created_by_kind = 'agent',
    created_by_id = w.source_id
FROM agents a
WHERE w.source IN ('followup', 'manual_wake')
  AND w.created_by_kind = 'system'
  AND w.source_id <> ''
  AND a.id::text = w.source_id;

-- Deduplicate any existing rows sharing a work_item_id before enforcing uniqueness (keep earliest).
DELETE FROM agent_bot_wakeups a
USING agent_bot_wakeups b
WHERE a.workspace_id = b.workspace_id
  AND a.work_item_id IS NOT NULL
  AND a.work_item_id = b.work_item_id
  AND (a.created_at > b.created_at OR (a.created_at = b.created_at AND a.id > b.id));

DROP INDEX IF EXISTS agent_bot_wakeups_work_item_idx;
CREATE UNIQUE INDEX agent_bot_wakeups_work_item_idx
    ON agent_bot_wakeups (workspace_id, work_item_id)
    WHERE work_item_id IS NOT NULL;

CREATE INDEX agent_bot_wakeups_active_idx
    ON agent_bot_wakeups (created_at, id)
    WHERE status IN ('queued', 'running');
