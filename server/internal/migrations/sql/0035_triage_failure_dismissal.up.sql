ALTER TABLE workflow_runs
    ADD COLUMN IF NOT EXISTS triage_dismissed_at timestamp with time zone,
    ADD COLUMN IF NOT EXISTS triage_dismissed_by uuid;

ALTER TABLE runs
    ADD COLUMN IF NOT EXISTS triage_dismissed_at timestamp with time zone,
    ADD COLUMN IF NOT EXISTS triage_dismissed_by uuid;
