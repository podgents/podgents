ALTER TABLE ingress_routes
    DROP COLUMN IF EXISTS deployed_targets;

ALTER TABLE releases
    DROP CONSTRAINT IF EXISTS releases_rollback_of_release_id_fkey,
    ADD CONSTRAINT releases_rollback_of_release_id_fkey
        FOREIGN KEY (rollback_of_release_id) REFERENCES releases(id),
    DROP CONSTRAINT IF EXISTS releases_retry_of_release_id_fkey,
    ADD CONSTRAINT releases_retry_of_release_id_fkey
        FOREIGN KEY (retry_of_release_id) REFERENCES releases(id),
    DROP CONSTRAINT IF EXISTS releases_environment_id_fkey,
    ADD CONSTRAINT releases_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE release_targets
    DROP CONSTRAINT IF EXISTS release_targets_environment_id_fkey,
    ADD CONSTRAINT release_targets_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE deployment_targets
    DROP CONSTRAINT IF EXISTS deployment_targets_environment_id_fkey,
    ADD CONSTRAINT deployment_targets_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE app_env_replica_baselines
    DROP CONSTRAINT IF EXISTS app_env_replica_baselines_environment_id_fkey,
    ADD CONSTRAINT app_env_replica_baselines_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE app_env_configs
    DROP CONSTRAINT IF EXISTS app_env_configs_environment_id_fkey,
    ADD CONSTRAINT app_env_configs_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE app_env_changes
    DROP CONSTRAINT IF EXISTS app_env_changes_release_id_fkey,
    ADD CONSTRAINT app_env_changes_release_id_fkey
        FOREIGN KEY (release_id) REFERENCES releases(id),
    DROP CONSTRAINT IF EXISTS app_env_changes_environment_id_fkey,
    ADD CONSTRAINT app_env_changes_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE app_deploys
    DROP CONSTRAINT IF EXISTS app_deploys_release_id_fkey,
    ADD CONSTRAINT app_deploys_release_id_fkey
        FOREIGN KEY (release_id) REFERENCES releases(id),
    DROP CONSTRAINT IF EXISTS app_deploys_environment_id_fkey,
    ADD CONSTRAINT app_deploys_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id);

ALTER TABLE infra_operations
    DROP CONSTRAINT IF EXISTS infra_operations_environment_id_fkey,
    ADD CONSTRAINT infra_operations_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id);
