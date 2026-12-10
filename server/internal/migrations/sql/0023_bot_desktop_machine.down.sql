DROP INDEX IF EXISTS agent_bots_desktop_machine_idx;

ALTER TABLE agent_bots
    DROP COLUMN IF EXISTS desktop_machine_id;
