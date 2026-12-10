-- Add optional pinned remote virtual desktop host machine per Bot.
-- NULL keeps default automatic least-loaded scheduling across the workspace pool.

ALTER TABLE agent_bots
    ADD COLUMN IF NOT EXISTS desktop_machine_id uuid REFERENCES machines(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS agent_bots_desktop_machine_idx
    ON agent_bots (workspace_id, desktop_machine_id)
    WHERE desktop_machine_id IS NOT NULL;
