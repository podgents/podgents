ALTER TABLE apps
    ADD COLUMN service_name text DEFAULT ''::text NOT NULL,
    ADD COLUMN workload_kind text DEFAULT 'deployment'::text NOT NULL,
    ADD CONSTRAINT apps_workload_kind_check CHECK (workload_kind = ANY (ARRAY['deployment'::text, 'statefulset'::text])),
    ADD CONSTRAINT apps_service_name_shape CHECK (service_name = ''::text OR (char_length(service_name) <= 63 AND service_name ~ '^[a-z0-9]([-a-z0-9]*[a-z0-9])?$'));

CREATE UNIQUE INDEX apps_workspace_service_name
    ON apps USING btree (workspace_id, service_name)
    WHERE (deleted_at IS NULL AND service_name <> ''::text);

ALTER TABLE app_env_configs
    ADD COLUMN workload_kind text DEFAULT 'deployment'::text NOT NULL,
    ADD COLUMN topology jsonb DEFAULT '{}'::jsonb NOT NULL,
    ADD CONSTRAINT app_env_configs_workload_kind_check CHECK (workload_kind = ANY (ARRAY['deployment'::text, 'statefulset'::text]));
