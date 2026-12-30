DROP TABLE IF EXISTS project_task_dependencies;
DROP TABLE IF EXISTS project_tasks;
DROP TABLE IF EXISTS project_members;

DROP INDEX IF EXISTS projects_workspace_lead_idx;
DROP INDEX IF EXISTS projects_workspace_key_uniq;

ALTER TABLE projects
    DROP CONSTRAINT IF EXISTS projects_max_parallel_tasks_check,
    DROP CONSTRAINT IF EXISTS projects_repositories_is_array,
    DROP CONSTRAINT IF EXISTS projects_dispatch_mode_check,
    DROP CONSTRAINT IF EXISTS projects_status_check,
    DROP CONSTRAINT IF EXISTS projects_task_seq_nonnegative,
    DROP CONSTRAINT IF EXISTS projects_key_shape,
    DROP COLUMN IF EXISTS max_parallel_tasks,
    DROP COLUMN IF EXISTS repositories,
    DROP COLUMN IF EXISTS brief,
    DROP COLUMN IF EXISTS dispatch_mode,
    DROP COLUMN IF EXISTS lead_delegated_by,
    DROP COLUMN IF EXISTS lead_topic_id,
    DROP COLUMN IF EXISTS lead_agent_id,
    DROP COLUMN IF EXISTS status,
    DROP COLUMN IF EXISTS task_seq,
    DROP COLUMN IF EXISTS key;

UPDATE topics SET kind = 'standard', hidden = true
WHERE kind IN ('project_lead', 'project_task');

ALTER TABLE topics
    DROP CONSTRAINT IF EXISTS topics_kind_check,
    ADD CONSTRAINT topics_kind_check
        CHECK (kind = ANY (ARRAY['standard'::text, 'bot_home'::text]));
