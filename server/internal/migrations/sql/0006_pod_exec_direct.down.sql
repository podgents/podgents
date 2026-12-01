-- Revert nullable machine_id on shell_sessions; control-plane pod sessions without a machine cannot satisfy NOT NULL.
DELETE FROM shell_sessions WHERE machine_id IS NULL;

ALTER TABLE shell_sessions
    ALTER COLUMN machine_id SET NOT NULL;
