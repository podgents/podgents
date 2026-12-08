-- Reversible down migration: restores the 8192-byte default and lowers rows at 32768 bytes
-- whose current content fits within 8192 bytes so larger memories stay valid without truncation.
ALTER TABLE agent_bot_memories
    ALTER COLUMN max_bytes SET DEFAULT 8192;

UPDATE agent_bot_memories
SET max_bytes = 8192
WHERE max_bytes = 32768 AND octet_length(content) <= 8192;
