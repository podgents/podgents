-- Revert skill update detection columns.

ALTER TABLE skills
    DROP COLUMN IF EXISTS last_check_error,
    DROP COLUMN IF EXISTS upstream_hash,
    DROP COLUMN IF EXISTS upstream_version,
    DROP COLUMN IF EXISTS update_available,
    DROP COLUMN IF EXISTS last_checked_at;
