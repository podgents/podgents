-- Track topic metadata digest per run context and attempt so standard topics can resume with delta prompts.

ALTER TABLE run_contexts
    ADD COLUMN IF NOT EXISTS topic_state_hash text NOT NULL DEFAULT '';

ALTER TABLE run_attempts
    ADD COLUMN IF NOT EXISTS topic_state_hash text NOT NULL DEFAULT '';
