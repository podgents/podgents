DROP INDEX IF EXISTS workflow_runs_running_lease;

ALTER TABLE workflow_runs
    DROP COLUMN IF EXISTS lease_expires_at,
    DROP COLUMN IF EXISTS lease_owner;
