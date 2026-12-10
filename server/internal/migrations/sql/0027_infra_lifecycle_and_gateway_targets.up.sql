-- Allow deleting environments safely once active dependencies are cleared:
-- preserve infra operation audit history via SET NULL and cascade historical
-- environment-scoped records without tripping release cross-references.

ALTER TABLE infra_operations
    DROP CONSTRAINT IF EXISTS infra_operations_environment_id_fkey,
    ADD CONSTRAINT infra_operations_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id) ON DELETE SET NULL;

ALTER TABLE app_deploys
    DROP CONSTRAINT IF EXISTS app_deploys_environment_id_fkey,
    ADD CONSTRAINT app_deploys_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id) ON DELETE CASCADE,
    DROP CONSTRAINT IF EXISTS app_deploys_release_id_fkey,
    ADD CONSTRAINT app_deploys_release_id_fkey
        FOREIGN KEY (release_id) REFERENCES releases(id) ON DELETE SET NULL;

ALTER TABLE app_env_changes
    DROP CONSTRAINT IF EXISTS app_env_changes_environment_id_fkey,
    ADD CONSTRAINT app_env_changes_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id) ON DELETE CASCADE,
    DROP CONSTRAINT IF EXISTS app_env_changes_release_id_fkey,
    ADD CONSTRAINT app_env_changes_release_id_fkey
        FOREIGN KEY (release_id) REFERENCES releases(id) ON DELETE SET NULL;

ALTER TABLE app_env_configs
    DROP CONSTRAINT IF EXISTS app_env_configs_environment_id_fkey,
    ADD CONSTRAINT app_env_configs_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id) ON DELETE CASCADE;

ALTER TABLE app_env_replica_baselines
    DROP CONSTRAINT IF EXISTS app_env_replica_baselines_environment_id_fkey,
    ADD CONSTRAINT app_env_replica_baselines_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id) ON DELETE CASCADE;

ALTER TABLE deployment_targets
    DROP CONSTRAINT IF EXISTS deployment_targets_environment_id_fkey,
    ADD CONSTRAINT deployment_targets_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id) ON DELETE CASCADE;

ALTER TABLE release_targets
    DROP CONSTRAINT IF EXISTS release_targets_environment_id_fkey,
    ADD CONSTRAINT release_targets_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id) ON DELETE CASCADE;

ALTER TABLE releases
    DROP CONSTRAINT IF EXISTS releases_environment_id_fkey,
    ADD CONSTRAINT releases_environment_id_fkey
        FOREIGN KEY (environment_id) REFERENCES environments(id) ON DELETE CASCADE,
    DROP CONSTRAINT IF EXISTS releases_retry_of_release_id_fkey,
    ADD CONSTRAINT releases_retry_of_release_id_fkey
        FOREIGN KEY (retry_of_release_id) REFERENCES releases(id) ON DELETE SET NULL,
    DROP CONSTRAINT IF EXISTS releases_rollback_of_release_id_fkey,
    ADD CONSTRAINT releases_rollback_of_release_id_fkey
        FOREIGN KEY (rollback_of_release_id) REFERENCES releases(id) ON DELETE SET NULL;

-- Persist deployed Kubernetes gateway targets separately from ephemeral observations
-- so backend/config updates never lose cleanup tracking for Ingress and TLS Secrets.
ALTER TABLE ingress_routes
    ADD COLUMN IF NOT EXISTS deployed_targets jsonb NOT NULL DEFAULT '[]'::jsonb;

UPDATE ingress_routes
SET deployed_targets = observations->'gateway_targets'
WHERE jsonb_typeof(observations->'gateway_targets') = 'array'
  AND jsonb_array_length(observations->'gateway_targets') > 0
  AND deployed_targets = '[]'::jsonb;
