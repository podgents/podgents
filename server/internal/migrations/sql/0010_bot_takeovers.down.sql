DROP TABLE IF EXISTS agent_bot_takeovers;

UPDATE runs
SET provenance = 'human'
WHERE provenance = 'takeover';

DELETE FROM agent_bot_wakeups
WHERE source = 'takeover' OR provenance = 'takeover';

ALTER TABLE runs
    DROP CONSTRAINT IF EXISTS runs_provenance_check,
    ADD CONSTRAINT runs_provenance_check
        CHECK (provenance = ANY (ARRAY['human'::text, 'automation'::text, 'followup'::text, 'routine'::text, 'heartbeat'::text, 'alert'::text, 'manual_wake'::text, 'watcher'::text, 'webhook'::text]));

ALTER TABLE agent_bot_wakeups
    DROP CONSTRAINT IF EXISTS agent_bot_wakeups_provenance_check,
    ADD CONSTRAINT agent_bot_wakeups_provenance_check
        CHECK (provenance = ANY (ARRAY[''::text, 'human'::text, 'automation'::text, 'followup'::text, 'routine'::text, 'heartbeat'::text, 'alert'::text, 'manual_wake'::text, 'watcher'::text, 'webhook'::text])),
    DROP CONSTRAINT IF EXISTS agent_bot_wakeups_source_check,
    ADD CONSTRAINT agent_bot_wakeups_source_check
        CHECK (source = ANY (ARRAY['followup'::text, 'routine'::text, 'heartbeat'::text, 'alert'::text, 'manual_wake'::text, 'watcher'::text, 'webhook'::text]));
