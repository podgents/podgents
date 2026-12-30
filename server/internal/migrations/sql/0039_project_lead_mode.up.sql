-- Lead Agent project development mode: project lifecycle, lead command room, team roster,
-- structured project tasks, and DAG task dependencies.

ALTER TABLE topics
    DROP CONSTRAINT IF EXISTS topics_kind_check,
    ADD CONSTRAINT topics_kind_check
        CHECK (kind = ANY (ARRAY['standard'::text, 'bot_home'::text, 'project_lead'::text, 'project_task'::text]));

ALTER TABLE projects
    ADD COLUMN key text NOT NULL DEFAULT '',
    ADD COLUMN task_seq integer NOT NULL DEFAULT 0,
    ADD COLUMN status text NOT NULL DEFAULT 'active',
    ADD COLUMN lead_agent_id uuid REFERENCES agents(id) ON DELETE SET NULL,
    ADD COLUMN lead_topic_id uuid REFERENCES topics(id) ON DELETE SET NULL,
    ADD COLUMN lead_delegated_by uuid REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN dispatch_mode text NOT NULL DEFAULT 'review_before_dispatch',
    ADD COLUMN brief text NOT NULL DEFAULT '',
    ADD COLUMN repositories jsonb NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN max_parallel_tasks integer NOT NULL DEFAULT 3,
    ADD CONSTRAINT projects_key_shape
        CHECK (key = ''::text OR key ~ '^[A-Z][A-Z0-9]{1,11}$'::text),
    ADD CONSTRAINT projects_task_seq_nonnegative
        CHECK (task_seq >= 0),
    ADD CONSTRAINT projects_status_check
        CHECK (status = ANY (ARRAY['planned'::text, 'active'::text, 'paused'::text, 'completed'::text, 'cancelled'::text])),
    ADD CONSTRAINT projects_dispatch_mode_check
        CHECK (dispatch_mode = ANY (ARRAY['review_before_dispatch'::text, 'autonomous'::text])),
    ADD CONSTRAINT projects_repositories_is_array
        CHECK (jsonb_typeof(repositories) = 'array'::text),
    ADD CONSTRAINT projects_max_parallel_tasks_check
        CHECK (max_parallel_tasks >= 1 AND max_parallel_tasks <= 16);

CREATE UNIQUE INDEX projects_workspace_key_uniq
    ON projects (workspace_id, upper(key))
    WHERE deleted_at IS NULL AND key <> ''::text;

CREATE INDEX projects_workspace_lead_idx
    ON projects (workspace_id, lead_agent_id)
    WHERE deleted_at IS NULL AND lead_agent_id IS NOT NULL;

CREATE TABLE project_members (
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    role text NOT NULL DEFAULT 'worker',
    created_at timestamp with time zone NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, agent_id),
    CONSTRAINT project_members_role_check
        CHECK (role = ANY (ARRAY['worker'::text, 'reviewer'::text]))
);

CREATE INDEX project_members_workspace_project_idx
    ON project_members (workspace_id, project_id);

CREATE TABLE project_tasks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    seq integer NOT NULL,
    parent_task_id uuid REFERENCES project_tasks(id) ON DELETE SET NULL,
    title text NOT NULL,
    spec text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'todo',
    priority text NOT NULL DEFAULT 'medium',
    assignee_kind text NOT NULL DEFAULT '',
    assignee_id uuid,
    reviewer_kind text NOT NULL DEFAULT '',
    reviewer_id uuid,
    topic_id uuid REFERENCES topics(id) ON DELETE SET NULL,
    branch text NOT NULL DEFAULT '',
    pr_url text NOT NULL DEFAULT '',
    result_summary text NOT NULL DEFAULT '',
    blocked_reason text NOT NULL DEFAULT '',
    position integer NOT NULL DEFAULT 0,
    created_by_kind text NOT NULL DEFAULT 'user',
    created_by_id uuid NOT NULL,
    version integer NOT NULL DEFAULT 1,
    started_at timestamp with time zone,
    completed_at timestamp with time zone,
    created_at timestamp with time zone NOT NULL DEFAULT now(),
    updated_at timestamp with time zone NOT NULL DEFAULT now(),
    deleted_at timestamp with time zone,
    CONSTRAINT project_tasks_seq_positive CHECK (seq > 0),
    CONSTRAINT project_tasks_status_check
        CHECK (status = ANY (ARRAY['backlog'::text, 'todo'::text, 'in_progress'::text, 'in_review'::text, 'blocked'::text, 'done'::text, 'cancelled'::text])),
    CONSTRAINT project_tasks_priority_check
        CHECK (priority = ANY (ARRAY['urgent'::text, 'high'::text, 'medium'::text, 'low'::text])),
    CONSTRAINT project_tasks_assignee_pair_check
        CHECK ((assignee_kind = ''::text AND assignee_id IS NULL) OR (assignee_kind = ANY (ARRAY['agent'::text, 'user'::text]) AND assignee_id IS NOT NULL)),
    CONSTRAINT project_tasks_reviewer_pair_check
        CHECK ((reviewer_kind = ''::text AND reviewer_id IS NULL) OR (reviewer_kind = ANY (ARRAY['agent'::text, 'user'::text]) AND reviewer_id IS NOT NULL)),
    CONSTRAINT project_tasks_created_by_kind_check
        CHECK (created_by_kind = ANY (ARRAY['user'::text, 'agent'::text]))
);

CREATE UNIQUE INDEX project_tasks_project_seq_uniq
    ON project_tasks (project_id, seq);

CREATE INDEX project_tasks_workspace_project_status_idx
    ON project_tasks (workspace_id, project_id, status, position, seq)
    WHERE deleted_at IS NULL;

CREATE INDEX project_tasks_topic_idx
    ON project_tasks (workspace_id, topic_id)
    WHERE topic_id IS NOT NULL AND deleted_at IS NULL;

CREATE TABLE project_task_dependencies (
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    task_id uuid NOT NULL REFERENCES project_tasks(id) ON DELETE CASCADE,
    depends_on_task_id uuid NOT NULL REFERENCES project_tasks(id) ON DELETE CASCADE,
    created_at timestamp with time zone NOT NULL DEFAULT now(),
    PRIMARY KEY (task_id, depends_on_task_id),
    CONSTRAINT project_task_dependencies_no_self CHECK (task_id <> depends_on_task_id)
);

CREATE INDEX project_task_dependencies_dep_idx
    ON project_task_dependencies (workspace_id, project_id, depends_on_task_id);
