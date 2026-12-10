ALTER TABLE app_deploys
    DROP COLUMN IF EXISTS platform;

DROP INDEX IF EXISTS secrets_app_env_scope;

ALTER TABLE secrets
    DROP COLUMN IF EXISTS environment_id,
    DROP COLUMN IF EXISTS app_id;
