ALTER TABLE app_env_configs
    DROP CONSTRAINT IF EXISTS app_env_configs_workload_kind_check,
    DROP COLUMN IF EXISTS topology,
    DROP COLUMN IF EXISTS workload_kind;

DROP INDEX IF EXISTS apps_workspace_service_name;

ALTER TABLE apps
    DROP CONSTRAINT IF EXISTS apps_service_name_shape,
    DROP CONSTRAINT IF EXISTS apps_workload_kind_check,
    DROP COLUMN IF EXISTS workload_kind,
    DROP COLUMN IF EXISTS service_name;
