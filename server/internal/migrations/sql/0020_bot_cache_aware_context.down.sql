DROP TABLE IF EXISTS agent_bot_session_archives;
DROP TABLE IF EXISTS agent_cache_ttl_profiles;

ALTER TABLE run_attempts
    DROP COLUMN IF EXISTS delta_tokens,
    DROP COLUMN IF EXISTS bootstrap_tokens;

ALTER TABLE run_contexts
    DROP COLUMN IF EXISTS last_bootstrap_tokens,
    DROP COLUMN IF EXISTS observed_cache_ttl_seconds,
    DROP COLUMN IF EXISTS estimated_tokens,
    DROP COLUMN IF EXISTS context_window,
    DROP COLUMN IF EXISTS context_tokens,
    DROP COLUMN IF EXISTS turn_count,
    DROP COLUMN IF EXISTS session_start_sequence,
    DROP COLUMN IF EXISTS last_activity_at,
    DROP COLUMN IF EXISTS session_started_at;
