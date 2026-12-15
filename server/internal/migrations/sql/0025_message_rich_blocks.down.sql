DROP TABLE IF EXISTS topic_message_interactions;

ALTER TABLE topic_messages
    DROP COLUMN IF EXISTS blocks;
