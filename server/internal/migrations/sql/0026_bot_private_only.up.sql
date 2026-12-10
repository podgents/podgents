-- Enforce private-only visibility for enabled Bots by normalizing any existing public enabled Bots,
-- their current config snapshots, delegators, and home topic subtrees.

WITH RECURSIVE bot_tree AS (
    SELECT b.workspace_id, b.home_topic_id AS topic_id, a.created_by
    FROM agent_bots b
    JOIN agents a ON a.id = b.agent_id AND a.workspace_id = b.workspace_id
    WHERE b.enabled = true
      AND b.home_topic_id IS NOT NULL
      AND a.deleted_at IS NULL
    UNION ALL
    SELECT child.workspace_id, child.id AS topic_id, bt.created_by
    FROM topics child
    JOIN bot_tree bt ON child.parent_topic_id = bt.topic_id AND child.workspace_id = bt.workspace_id
    WHERE child.deleted_at IS NULL
)
UPDATE topics t
SET visibility = 'private',
    version = t.version + 1,
    updated_at = now()
FROM bot_tree bt
WHERE t.workspace_id = bt.workspace_id
  AND t.id = bt.topic_id
  AND t.visibility <> 'private';

WITH RECURSIVE bot_tree AS (
    SELECT b.workspace_id, b.home_topic_id AS topic_id, a.created_by
    FROM agent_bots b
    JOIN agents a ON a.id = b.agent_id AND a.workspace_id = b.workspace_id
    WHERE b.enabled = true
      AND b.home_topic_id IS NOT NULL
      AND a.deleted_at IS NULL
    UNION ALL
    SELECT child.workspace_id, child.id AS topic_id, bt.created_by
    FROM topics child
    JOIN bot_tree bt ON child.parent_topic_id = bt.topic_id AND child.workspace_id = bt.workspace_id
    WHERE child.deleted_at IS NULL
)
UPDATE topic_participants tp
SET removed_at = now()
FROM bot_tree bt
WHERE tp.workspace_id = bt.workspace_id
  AND tp.topic_id = bt.topic_id
  AND tp.participant_kind = 'user'
  AND tp.participant_id <> bt.created_by
  AND tp.removed_at IS NULL;

INSERT INTO topic_participants (
    workspace_id, topic_id, participant_kind, participant_id, role, added_by, added_at, removed_at
)
SELECT b.workspace_id, b.home_topic_id, 'user', a.created_by, 'member', a.created_by, now(), NULL
FROM agent_bots b
JOIN agents a ON a.id = b.agent_id AND a.workspace_id = b.workspace_id
JOIN workspace_members wm
  ON wm.workspace_id = b.workspace_id AND wm.user_id = a.created_by AND wm.removed_at IS NULL
WHERE b.enabled = true
  AND b.home_topic_id IS NOT NULL
  AND a.deleted_at IS NULL
ON CONFLICT (workspace_id, topic_id, participant_kind, participant_id) DO UPDATE
SET removed_at = NULL;

UPDATE agent_bots b
SET delegated_by = a.created_by,
    version = b.version + 1,
    updated_at = now()
FROM agents a
WHERE a.id = b.agent_id
  AND a.workspace_id = b.workspace_id
  AND b.enabled = true
  AND a.deleted_at IS NULL
  AND b.delegated_by <> a.created_by;

UPDATE agent_config_versions c
SET visibility = 'private'
FROM agents a
JOIN agent_bots b ON b.agent_id = a.id AND b.workspace_id = a.workspace_id
WHERE c.agent_id = a.id
  AND c.version = a.config_version
  AND b.enabled = true
  AND a.deleted_at IS NULL
  AND c.visibility <> 'private';

UPDATE agents a
SET visibility = 'private',
    updated_at = now()
FROM agent_bots b
WHERE b.agent_id = a.id
  AND b.workspace_id = a.workspace_id
  AND b.enabled = true
  AND a.deleted_at IS NULL
  AND a.visibility <> 'private';
