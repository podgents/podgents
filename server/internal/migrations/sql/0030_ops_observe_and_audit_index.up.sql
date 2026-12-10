-- Snapshot autonomy_mode onto ops incidents so observe-mode read-only enforcement
-- survives assignment updates, and index audit_log for keyset pagination per workspace.

ALTER TABLE agent_ops_incidents
    ADD COLUMN IF NOT EXISTS autonomy_mode text NOT NULL DEFAULT 'auto';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'agent_ops_incidents_autonomy_mode_check'
    ) THEN
        ALTER TABLE agent_ops_incidents
            ADD CONSTRAINT agent_ops_incidents_autonomy_mode_check
            CHECK (autonomy_mode IN ('auto', 'observe'));
    END IF;
END $$;

UPDATE agent_ops_incidents i
SET autonomy_mode = oa.autonomy_mode
FROM object_agent_assignments oa
WHERE i.assignment_id = oa.id
  AND oa.autonomy_mode = 'observe'
  AND i.autonomy_mode <> 'observe';

CREATE INDEX IF NOT EXISTS audit_log_workspace_id_desc
    ON audit_log (workspace_id, id DESC)
    WHERE workspace_id IS NOT NULL;
