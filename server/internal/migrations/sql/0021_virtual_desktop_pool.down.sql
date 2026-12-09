DROP TABLE IF EXISTS virtual_desktop_instances;

ALTER TABLE agent_bots
    DROP COLUMN IF EXISTS desktop_source;

ALTER TABLE machines
    DROP COLUMN IF EXISTS virtual_desktop_pool_status,
    DROP COLUMN IF EXISTS virtual_desktop_pool_config;
