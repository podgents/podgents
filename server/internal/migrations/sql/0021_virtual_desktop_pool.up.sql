-- Add machine-level remote Docker virtual desktop pool configuration/status,
-- per-bot virtual desktop source preference, and dynamically pooled desktop instances.

ALTER TABLE machines
    ADD COLUMN IF NOT EXISTS virtual_desktop_pool_config jsonb,
    ADD COLUMN IF NOT EXISTS virtual_desktop_pool_status jsonb;

ALTER TABLE agent_bots
    ADD COLUMN IF NOT EXISTS desktop_source text NOT NULL DEFAULT 'auto'
        CHECK (desktop_source IN ('auto', 'local', 'pool'));

CREATE TABLE IF NOT EXISTS virtual_desktop_instances (
    id                 uuid PRIMARY KEY,
    workspace_id       uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    machine_id         uuid NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    agent_id           uuid REFERENCES agents(id) ON DELETE SET NULL,
    backend            text NOT NULL DEFAULT 'docker'
                           CHECK (backend = 'docker'),
    state              text NOT NULL
                           CHECK (state IN ('starting', 'running', 'sleeping', 'stopping', 'error', 'removing')),
    cpus               integer NOT NULL
                           CHECK (cpus >= 1 AND cpus <= 64),
    memory_mib         integer NOT NULL
                           CHECK (memory_mib >= 512 AND memory_mib <= 131072),
    shm_size_mib       integer NOT NULL DEFAULT 512
                           CHECK (shm_size_mib >= 128 AND shm_size_mib <= 16384),
    pids_limit         integer NOT NULL DEFAULT 512
                           CHECK (pids_limit >= 64 AND pids_limit <= 32768),
    resolution         text NOT NULL,
    image              text NOT NULL,
    idle_sleep_minutes integer NOT NULL DEFAULT 30
                           CHECK (idle_sleep_minutes >= 0 AND idle_sleep_minutes <= 1440),
    error_reason       text NOT NULL DEFAULT '',
    error_detail       text NOT NULL DEFAULT '',
    leased_at          timestamptz,
    last_activity_at   timestamptz NOT NULL DEFAULT now(),
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS virtual_desktop_instances_active_bot_uidx
    ON virtual_desktop_instances (workspace_id, agent_id)
    WHERE agent_id IS NOT NULL AND state <> 'removing';

CREATE INDEX IF NOT EXISTS virtual_desktop_instances_machine_idx
    ON virtual_desktop_instances (workspace_id, machine_id, state);

CREATE INDEX IF NOT EXISTS virtual_desktop_instances_idle_idx
    ON virtual_desktop_instances (state, last_activity_at);
