-- Skill update detection columns for tracking upstream availability without enabling auto-update.

ALTER TABLE skills
    ADD COLUMN last_checked_at timestamp with time zone,
    ADD COLUMN update_available boolean DEFAULT false NOT NULL,
    ADD COLUMN upstream_version text DEFAULT ''::text NOT NULL,
    ADD COLUMN upstream_hash text DEFAULT ''::text NOT NULL,
    ADD COLUMN last_check_error text DEFAULT ''::text NOT NULL;
