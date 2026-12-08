-- Raise the default Bot MEMORY.md capacity limit to 32 KB (32768 bytes)
-- and upgrade existing rows that still use the previous 8 KB default.
ALTER TABLE agent_bot_memories
    ALTER COLUMN max_bytes SET DEFAULT 32768;

UPDATE agent_bot_memories
SET max_bytes = 32768
WHERE max_bytes = 8192;
