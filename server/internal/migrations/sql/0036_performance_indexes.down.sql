-- Reverts hot-path composite and partial indexes added in 0036_performance_indexes.up.sql.

DROP INDEX IF EXISTS sessions_active_expires_idx;
DROP INDEX IF EXISTS workspace_members_user_joined_idx;
DROP INDEX IF EXISTS notifications_unread_link_idx;
DROP INDEX IF EXISTS topic_work_items_dispatch_pending_idx;
DROP INDEX IF EXISTS runs_workspace_failed_triage_idx;
DROP INDEX IF EXISTS runs_workspace_queued_dispatch_idx;
DROP INDEX IF EXISTS event_journal_workspace_topic_seq_idx;
DROP INDEX IF EXISTS event_journal_workspace_occurred_idx;
DROP INDEX IF EXISTS topic_messages_topic_seq_desc_idx;
DROP INDEX IF EXISTS topics_workspace_status_created_idx;
DROP INDEX IF EXISTS topics_workspace_list_order_idx;
