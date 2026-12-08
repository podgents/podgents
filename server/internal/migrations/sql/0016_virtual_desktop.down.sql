ALTER TABLE agent_bots
    DROP COLUMN IF EXISTS desktop_preference;

ALTER TABLE machines
    DROP COLUMN IF EXISTS virtual_desktop_status;
