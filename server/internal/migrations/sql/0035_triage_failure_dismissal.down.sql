ALTER TABLE runs
    DROP COLUMN IF EXISTS triage_dismissed_by,
    DROP COLUMN IF EXISTS triage_dismissed_at;

ALTER TABLE workflow_runs
    DROP COLUMN IF EXISTS triage_dismissed_by,
    DROP COLUMN IF EXISTS triage_dismissed_at;
