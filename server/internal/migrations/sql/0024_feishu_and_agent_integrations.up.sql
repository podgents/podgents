-- Agent integrations hub, external thread/identity bindings, and personal push notification channels.

CREATE TABLE agent_integrations (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    provider text NOT NULL,
    name text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    connection_mode text DEFAULT 'websocket'::text NOT NULL,
    path_token text NOT NULL,
    config jsonb DEFAULT '{}'::jsonb NOT NULL,
    secret_id uuid REFERENCES secrets(id),
    secret_version integer DEFAULT 0 NOT NULL,
    delegated_by uuid REFERENCES users(id) ON DELETE SET NULL,
    external_id text DEFAULT ''::text NOT NULL,
    external_name text DEFAULT ''::text NOT NULL,
    external_avatar text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'disconnected'::text NOT NULL,
    status_message text DEFAULT ''::text NOT NULL,
    last_connected_at timestamp with time zone,
    last_event_at timestamp with time zone,
    last_error_at timestamp with time zone,
    inbound_count bigint DEFAULT 0 NOT NULL,
    outbound_count bigint DEFAULT 0 NOT NULL,
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    version integer DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT agent_integrations_provider_check CHECK (provider ~ '^[a-z][a-z0-9_-]{1,31}$'),
    CONSTRAINT agent_integrations_connection_mode_check CHECK (connection_mode = ANY (ARRAY['websocket'::text, 'webhook'::text, 'polling'::text])),
    CONSTRAINT agent_integrations_status_check CHECK (status = ANY (ARRAY['disconnected'::text, 'connecting'::text, 'connected'::text, 'error'::text])),
    CONSTRAINT agent_integrations_secret_version_check CHECK (secret_version >= 0),
    CONSTRAINT agent_integrations_counts_check CHECK (inbound_count >= 0 AND outbound_count >= 0)
);

CREATE UNIQUE INDEX agent_integrations_path_token_idx
    ON agent_integrations (path_token);

CREATE INDEX agent_integrations_agent_idx
    ON agent_integrations (workspace_id, agent_id, created_at ASC, id ASC);

CREATE INDEX agent_integrations_provider_active_idx
    ON agent_integrations (provider, enabled, connection_mode);

CREATE INDEX agent_integrations_secret_idx
    ON agent_integrations (secret_id)
    WHERE secret_id IS NOT NULL;

CREATE TABLE agent_integration_threads (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    integration_id uuid NOT NULL REFERENCES agent_integrations(id) ON DELETE CASCADE,
    agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    external_chat_id text NOT NULL,
    external_thread_key text DEFAULT ''::text NOT NULL,
    chat_type text DEFAULT 'p2p'::text NOT NULL,
    chat_name text DEFAULT ''::text NOT NULL,
    topic_id uuid NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
    last_external_message_id text DEFAULT ''::text NOT NULL,
    last_sender_external_id text DEFAULT ''::text NOT NULL,
    last_activity_at timestamp with time zone DEFAULT now() NOT NULL,
    active boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT agent_integration_threads_chat_type_check CHECK (chat_type = ANY (ARRAY['p2p'::text, 'group'::text, 'channel'::text]))
);

CREATE UNIQUE INDEX agent_integration_threads_active_chat_idx
    ON agent_integration_threads (integration_id, external_chat_id, external_thread_key)
    WHERE active = true;

CREATE INDEX agent_integration_threads_topic_idx
    ON agent_integration_threads (workspace_id, topic_id, active);

CREATE INDEX agent_integration_threads_integration_idx
    ON agent_integration_threads (integration_id, last_activity_at DESC);

CREATE TABLE agent_integration_deliveries (
    integration_id uuid NOT NULL REFERENCES agent_integrations(id) ON DELETE CASCADE,
    direction text NOT NULL,
    dedupe_key text NOT NULL,
    external_message_id text DEFAULT ''::text NOT NULL,
    topic_message_id uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    PRIMARY KEY (integration_id, direction, dedupe_key),
    CONSTRAINT agent_integration_deliveries_direction_check CHECK (direction = ANY (ARRAY['inbound'::text, 'outbound'::text]))
);

CREATE INDEX agent_integration_deliveries_expires_idx
    ON agent_integration_deliveries (expires_at);

CREATE TABLE workspace_external_identities (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider text NOT NULL,
    external_user_id text NOT NULL,
    external_union_id text DEFAULT ''::text NOT NULL,
    external_tenant_key text DEFAULT ''::text NOT NULL,
    display_name text DEFAULT ''::text NOT NULL,
    avatar_url text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT workspace_external_identities_provider_check CHECK (provider ~ '^[a-z][a-z0-9_-]{1,31}$')
);

CREATE UNIQUE INDEX workspace_external_identities_provider_ext_idx
    ON workspace_external_identities (workspace_id, provider, external_user_id);

CREATE INDEX workspace_external_identities_user_idx
    ON workspace_external_identities (workspace_id, user_id, provider);

CREATE INDEX workspace_external_identities_union_idx
    ON workspace_external_identities (workspace_id, provider, external_union_id)
    WHERE external_union_id <> ''::text;

CREATE TABLE external_identity_bind_tokens (
    token_hash bytea PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    integration_id uuid REFERENCES agent_integrations(id) ON DELETE CASCADE,
    provider text NOT NULL,
    external_user_id text NOT NULL,
    external_union_id text DEFAULT ''::text NOT NULL,
    external_tenant_key text DEFAULT ''::text NOT NULL,
    external_chat_id text DEFAULT ''::text NOT NULL,
    display_name text DEFAULT ''::text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    consumed_at timestamp with time zone,
    consumed_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT external_identity_bind_tokens_provider_check CHECK (provider ~ '^[a-z][a-z0-9_-]{1,31}$')
);

CREATE INDEX external_identity_bind_tokens_expires_idx
    ON external_identity_bind_tokens (expires_at);

CREATE TABLE user_notification_channels (
    id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider text NOT NULL,
    name text DEFAULT ''::text NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    mode text DEFAULT 'webhook'::text NOT NULL,
    config jsonb DEFAULT '{}'::jsonb NOT NULL,
    secret_id uuid REFERENCES secrets(id),
    secret_version integer DEFAULT 0 NOT NULL,
    last_delivered_at timestamp with time zone,
    last_error text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT user_notification_channels_provider_check CHECK (provider ~ '^[a-z][a-z0-9_-]{1,31}$'),
    CONSTRAINT user_notification_channels_mode_check CHECK (mode = ANY (ARRAY['webhook'::text, 'dm'::text])),
    CONSTRAINT user_notification_channels_secret_version_check CHECK (secret_version >= 0)
);

CREATE UNIQUE INDEX user_notification_channels_user_provider_idx
    ON user_notification_channels (workspace_id, user_id, provider);

CREATE INDEX user_notification_channels_secret_idx
    ON user_notification_channels (secret_id)
    WHERE secret_id IS NOT NULL;
