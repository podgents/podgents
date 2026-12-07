CREATE TABLE agent_bot_takeovers (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    topic_id uuid NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
    run_id uuid REFERENCES runs(id) ON DELETE SET NULL,
    message_id uuid REFERENCES topic_messages(id) ON DELETE SET NULL,
    reason text NOT NULL,
    target_url text DEFAULT ''::text NOT NULL,
    session_name text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'pending'::text NOT NULL,
    controller_user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    resolved_by_user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    note text DEFAULT ''::text NOT NULL,
    resume_wakeup_id uuid REFERENCES agent_bot_wakeups(id) ON DELETE SET NULL,
    provenance text DEFAULT ''::text NOT NULL,
    created_by_kind text DEFAULT 'agent'::text NOT NULL,
    created_by_id text DEFAULT ''::text NOT NULL,
    origin_user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    version integer DEFAULT 1 NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    taken_over_at timestamp with time zone,
    resolved_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT agent_bot_takeovers_status_check
        CHECK (status = ANY (ARRAY['pending'::text, 'in_control'::text, 'completed'::text, 'skipped'::text, 'expired'::text, 'cancelled'::text])),
    CONSTRAINT agent_bot_takeovers_created_by_kind_check
        CHECK (created_by_kind = ANY (ARRAY['user'::text, 'agent'::text, 'system'::text])),
    CONSTRAINT agent_bot_takeovers_provenance_check
        CHECK (provenance = ANY (ARRAY[''::text, 'human'::text, 'automation'::text, 'followup'::text, 'routine'::text, 'heartbeat'::text, 'alert'::text, 'manual_wake'::text, 'watcher'::text, 'webhook'::text, 'takeover'::text]))
);

CREATE INDEX agent_bot_takeovers_agent_created_idx
    ON agent_bot_takeovers (workspace_id, agent_id, created_at DESC, id DESC);

CREATE INDEX agent_bot_takeovers_active_idx
    ON agent_bot_takeovers (workspace_id, agent_id, expires_at ASC, created_at DESC)
    WHERE status IN ('pending', 'in_control');

CREATE INDEX agent_bot_takeovers_topic_active_idx
    ON agent_bot_takeovers (workspace_id, topic_id, created_at DESC)
    WHERE status IN ('pending', 'in_control');

CREATE INDEX agent_bot_takeovers_expires_idx
    ON agent_bot_takeovers (expires_at ASC, id ASC)
    WHERE status IN ('pending', 'in_control');

CREATE UNIQUE INDEX agent_bot_takeovers_single_controller_idx
    ON agent_bot_takeovers (workspace_id, agent_id)
    WHERE status = 'in_control';

ALTER TABLE agent_bot_wakeups
    DROP CONSTRAINT agent_bot_wakeups_source_check,
    ADD CONSTRAINT agent_bot_wakeups_source_check
        CHECK (source = ANY (ARRAY['followup'::text, 'routine'::text, 'heartbeat'::text, 'alert'::text, 'manual_wake'::text, 'watcher'::text, 'webhook'::text, 'takeover'::text])),
    DROP CONSTRAINT agent_bot_wakeups_provenance_check,
    ADD CONSTRAINT agent_bot_wakeups_provenance_check
        CHECK (provenance = ANY (ARRAY[''::text, 'human'::text, 'automation'::text, 'followup'::text, 'routine'::text, 'heartbeat'::text, 'alert'::text, 'manual_wake'::text, 'watcher'::text, 'webhook'::text, 'takeover'::text]));

ALTER TABLE runs
    DROP CONSTRAINT runs_provenance_check,
    ADD CONSTRAINT runs_provenance_check
        CHECK (provenance = ANY (ARRAY['human'::text, 'automation'::text, 'followup'::text, 'routine'::text, 'heartbeat'::text, 'alert'::text, 'manual_wake'::text, 'watcher'::text, 'webhook'::text, 'takeover'::text]));
