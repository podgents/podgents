DROP INDEX IF EXISTS audit_log_workspace_id_desc;

ALTER TABLE agent_ops_incidents
    DROP CONSTRAINT IF EXISTS agent_ops_incidents_autonomy_mode_check;

ALTER TABLE agent_ops_incidents
    DROP COLUMN IF EXISTS autonomy_mode;
