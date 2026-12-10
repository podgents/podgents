-- Scopes app environment secrets to their owning app and environment, and persists
-- the requested target platform on app_deploys so retries preserve image architecture.
ALTER TABLE secrets
    ADD COLUMN app_id uuid REFERENCES apps(id),
    ADD COLUMN environment_id uuid REFERENCES environments(id);

CREATE INDEX secrets_app_env_scope
    ON secrets USING btree (workspace_id, app_id, environment_id)
    WHERE (purpose = 'app.env_secret' AND app_id IS NOT NULL AND environment_id IS NOT NULL);

WITH referenced AS (
    SELECT DISTINCT ON (ref->>'secret_id')
        (ref->>'secret_id')::uuid AS secret_id,
        c.workspace_id,
        c.app_id,
        c.environment_id
    FROM app_env_configs c
    JOIN apps a ON a.id = c.app_id
    JOIN environments e ON e.id = c.environment_id
    CROSS JOIN LATERAL (
        SELECT elem AS ref
        FROM jsonb_array_elements(
            CASE WHEN jsonb_typeof(c.secret_refs) = 'array' THEN c.secret_refs ELSE '[]'::jsonb END
        ) elem
        UNION ALL
        SELECT comp_ref AS ref
        FROM jsonb_array_elements(
            CASE WHEN jsonb_typeof(c.topology->'components') = 'array' THEN c.topology->'components' ELSE '[]'::jsonb END
        ) comp
        CROSS JOIN LATERAL jsonb_array_elements(
            CASE WHEN jsonb_typeof(comp->'secrets') = 'array' THEN comp->'secrets' ELSE '[]'::jsonb END
        ) comp_ref
    ) refs
    WHERE coalesce(ref->>'secret_id', '') ~ '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
    ORDER BY ref->>'secret_id', c.created_at ASC, c.config_version ASC
)
UPDATE secrets s
SET app_id = r.app_id,
    environment_id = r.environment_id
FROM referenced r
WHERE s.id = r.secret_id
  AND s.workspace_id = r.workspace_id
  AND s.purpose = 'app.env_secret'
  AND s.app_id IS NULL
  AND s.environment_id IS NULL;

ALTER TABLE app_deploys
    ADD COLUMN platform text DEFAULT ''::text NOT NULL;
