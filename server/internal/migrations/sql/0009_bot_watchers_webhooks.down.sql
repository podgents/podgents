ALTER TABLE runs
    DROP CONSTRAINT IF EXISTS runs_provenance_check,
    DROP COLUMN IF EXISTS provenance;

DELETE FROM agent_bot_wakeups
WHERE source IN ('watcher', 'webhook')
   OR status IN ('skipped_unchanged', 'skipped_filtered');

ALTER TABLE agent_bot_wakeups
    DROP CONSTRAINT IF EXISTS agent_bot_wakeups_provenance_check,
    DROP COLUMN IF EXISTS provenance,
    DROP CONSTRAINT IF EXISTS agent_bot_wakeups_status_check,
    ADD CONSTRAINT agent_bot_wakeups_status_check
        CHECK (status = ANY (ARRAY['scheduled'::text, 'queued'::text, 'running'::text, 'completed'::text, 'silent'::text, 'skipped_quiet_hours'::text, 'skipped_budget'::text, 'skipped_done'::text, 'failed'::text, 'cancelled'::text])),
    DROP CONSTRAINT IF EXISTS agent_bot_wakeups_source_check,
    ADD CONSTRAINT agent_bot_wakeups_source_check
        CHECK (source = ANY (ARRAY['followup'::text, 'routine'::text, 'heartbeat'::text, 'alert'::text, 'manual_wake'::text]));

DROP TABLE IF EXISTS agent_bot_webhook_deliveries;
DROP TABLE IF EXISTS agent_bot_webhooks;
DROP TABLE IF EXISTS agent_bot_watchers;
