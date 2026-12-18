-- Hot-path composite and partial indexes for topic listing, message pagination,
-- event journal lookups, run/work-item scheduling, notifications, and memberships.

CREATE INDEX IF NOT EXISTS topics_workspace_list_order_idx
    ON topics (workspace_id, (pinned_at IS NOT NULL) DESC, created_at DESC, id DESC)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS topics_workspace_status_created_idx
    ON topics (workspace_id, status, created_at DESC, id DESC)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS topic_messages_topic_seq_desc_idx
    ON topic_messages (workspace_id, topic_id, sequence DESC)
    WHERE withdrawn_at IS NULL;

CREATE INDEX IF NOT EXISTS event_journal_workspace_occurred_idx
    ON event_journal (workspace_id, occurred_at DESC);

CREATE INDEX IF NOT EXISTS event_journal_workspace_topic_seq_idx
    ON event_journal (workspace_id, (subject->>'topic_id'), sequence DESC)
    WHERE subject ? 'topic_id';

CREATE INDEX IF NOT EXISTS runs_workspace_queued_dispatch_idx
    ON runs (workspace_id, created_at, next_attempt_at)
    WHERE state = 'queued';

CREATE INDEX IF NOT EXISTS runs_workspace_failed_triage_idx
    ON runs (workspace_id, created_at DESC)
    WHERE state = 'failed' AND triage_dismissed_at IS NULL;

CREATE INDEX IF NOT EXISTS topic_work_items_dispatch_pending_idx
    ON topic_work_items (workspace_id, input_watermark, created_at, id)
    WHERE state = 'pending';

CREATE INDEX IF NOT EXISTS notifications_unread_link_idx
    ON notifications (workspace_id, recipient_user_id, link)
    WHERE read_at IS NULL AND link <> '';

CREATE INDEX IF NOT EXISTS workspace_members_user_joined_idx
    ON workspace_members (user_id, joined_at, workspace_id)
    WHERE removed_at IS NULL;

CREATE INDEX IF NOT EXISTS sessions_active_expires_idx
    ON sessions (expires_at)
    WHERE revoked_at IS NULL;
