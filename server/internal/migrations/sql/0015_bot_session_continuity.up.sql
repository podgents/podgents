-- Streamline bot session continuity to rely on native runtime compaction with zero user configuration.

DROP TABLE IF EXISTS agent_bot_context_summaries;

ALTER TABLE agent_bots
    DROP COLUMN IF EXISTS context_idle_refresh_minutes,
    DROP COLUMN IF EXISTS context_soft_limit_tokens,
    DROP COLUMN IF EXISTS context_auto_compact;

ALTER TABLE run_contexts
    DROP COLUMN IF EXISTS last_activity_at,
    DROP COLUMN IF EXISTS session_started_at,
    DROP COLUMN IF EXISTS last_cache_read_tokens,
    DROP COLUMN IF EXISTS last_input_tokens,
    DROP COLUMN IF EXISTS turn_count,
    DROP COLUMN IF EXISTS context_window,
    DROP COLUMN IF EXISTS context_tokens;
