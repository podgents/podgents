ALTER TABLE run_attempts
    DROP COLUMN IF EXISTS topic_state_hash;

ALTER TABLE run_contexts
    DROP COLUMN IF EXISTS topic_state_hash;
