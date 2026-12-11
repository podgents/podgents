-- Track pending inbound Feishu THINKING reactions per bound thread so they can be removed
-- once the agent replies or finishes running.

ALTER TABLE agent_integration_threads
    ADD COLUMN IF NOT EXISTS pending_reactions jsonb DEFAULT '[]'::jsonb NOT NULL;
