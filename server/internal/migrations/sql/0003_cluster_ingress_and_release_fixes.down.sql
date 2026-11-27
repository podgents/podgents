-- Revert cluster ingress modes, credential expiry and pre-deploy tasks.
-- Releases created without a pinned app version cannot satisfy NOT NULL again, so their rows are
-- deleted together with their targets; the rollback loses those release records permanently.

DELETE FROM releases WHERE app_version_id IS NULL;

ALTER TABLE releases
    ALTER COLUMN app_version_id SET NOT NULL;

ALTER TABLE app_env_configs
    DROP COLUMN IF EXISTS pre_deploy_command;

ALTER TABLE clusters
    DROP CONSTRAINT IF EXISTS clusters_ingress_mode_check,
    DROP COLUMN IF EXISTS credential_expires_at,
    DROP COLUMN IF EXISTS ingress_upstreams,
    DROP COLUMN IF EXISTS ingress_https_port,
    DROP COLUMN IF EXISTS ingress_http_port,
    DROP COLUMN IF EXISTS ingress_mode;
