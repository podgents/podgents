ALTER TABLE workflow_runs
    ADD COLUMN IF NOT EXISTS lease_owner text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS lease_expires_at timestamp with time zone;

CREATE INDEX IF NOT EXISTS workflow_runs_running_lease
    ON workflow_runs (lease_expires_at)
    WHERE status = 'running'::text;
