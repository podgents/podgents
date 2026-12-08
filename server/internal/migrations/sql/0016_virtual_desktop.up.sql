-- Store read-only machine virtual desktop status mirror and per-bot default desktop routing preference.

ALTER TABLE machines
    ADD COLUMN IF NOT EXISTS virtual_desktop_status jsonb;

ALTER TABLE agent_bots
    ADD COLUMN IF NOT EXISTS desktop_preference text NOT NULL DEFAULT 'host_first'
        CHECK (desktop_preference IN ('host_first', 'virtual_first', 'virtual_only'));
