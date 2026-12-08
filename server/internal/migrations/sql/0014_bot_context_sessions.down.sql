DROP TABLE IF EXISTS agent_bot_context_summaries;

ALTER TABLE agent_bots
    DROP COLUMN IF EXISTS context_idle_refresh_minutes,
    DROP COLUMN IF EXISTS context_soft_limit_tokens,
    DROP COLUMN IF EXISTS context_auto_compact;

ALTER TABLE run_attempts
    DROP COLUMN IF EXISTS session_epoch;

ALTER TABLE run_contexts
    DROP COLUMN IF EXISTS pending_rotation_reason,
    DROP COLUMN IF EXISTS last_activity_at,
    DROP COLUMN IF EXISTS session_started_at,
    DROP COLUMN IF EXISTS last_cache_read_tokens,
    DROP COLUMN IF EXISTS last_input_tokens,
    DROP COLUMN IF EXISTS turn_count,
    DROP COLUMN IF EXISTS context_window,
    DROP COLUMN IF EXISTS context_tokens,
    DROP COLUMN IF EXISTS todos_hash,
    DROP COLUMN IF EXISTS memory_hash,
    DROP COLUMN IF EXISTS last_synced_sequence,
    DROP COLUMN IF EXISTS prefix_hash,
    DROP COLUMN IF EXISTS model,
    DROP COLUMN IF EXISTS config_version,
    DROP COLUMN IF EXISTS session_epoch;
