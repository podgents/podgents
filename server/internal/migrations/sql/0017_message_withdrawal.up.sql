ALTER TABLE topic_messages
    ADD COLUMN IF NOT EXISTS withdrawn_at timestamp with time zone,
    ADD COLUMN IF NOT EXISTS withdrawn_by uuid;
