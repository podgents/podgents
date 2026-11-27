ALTER TABLE clusters
    ADD COLUMN ingress_mode text NOT NULL DEFAULT 'exclusive',
    ADD COLUMN ingress_http_port integer,
    ADD COLUMN ingress_https_port integer,
    ADD COLUMN ingress_upstreams jsonb NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN credential_expires_at timestamp with time zone,
    ADD CONSTRAINT clusters_ingress_mode_check CHECK ((ingress_mode = ANY (ARRAY['exclusive'::text, 'shared'::text, 'external'::text])));

ALTER TABLE app_env_configs
    ADD COLUMN pre_deploy_command text[] NOT NULL DEFAULT '{}'::text[];

ALTER TABLE releases
    ALTER COLUMN app_version_id DROP NOT NULL;
