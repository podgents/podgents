-- Add workspace DNS provider credentials, ACME account registrations, and
-- ACME issuance, auto-renewal, and gateway TLS sync metadata on certificates.

CREATE TABLE IF NOT EXISTS dns_credentials (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces(id),
    name         text NOT NULL,
    provider     text NOT NULL CHECK (provider IN ('cloudflare', 'alidns', 'dnspod')),
    secret_id    uuid NOT NULL REFERENCES secrets(id),
    created_by   uuid NOT NULL REFERENCES users(id),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    deleted_at   timestamptz
);

CREATE INDEX IF NOT EXISTS dns_credentials_workspace
    ON dns_credentials (workspace_id, created_at DESC);

CREATE UNIQUE INDEX IF NOT EXISTS dns_credentials_workspace_name
    ON dns_credentials (workspace_id, name)
    WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS acme_accounts (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id),
    directory_url text NOT NULL,
    email         text NOT NULL DEFAULT '',
    account_uri   text NOT NULL DEFAULT '',
    key_secret_id uuid NOT NULL REFERENCES secrets(id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS acme_accounts_workspace_dir_email
    ON acme_accounts (workspace_id, directory_url, email);

ALTER TABLE certificates
    ALTER COLUMN certificate_pem SET DEFAULT '',
    ALTER COLUMN fingerprint_sha256 SET DEFAULT '',
    ALTER COLUMN key_secret_id DROP NOT NULL,
    ALTER COLUMN not_before DROP NOT NULL,
    ALTER COLUMN not_after DROP NOT NULL,
    ADD COLUMN IF NOT EXISTS source text NOT NULL DEFAULT 'imported'
        CHECK (source IN ('imported', 'acme')),
    ADD COLUMN IF NOT EXISTS challenge_type text NOT NULL DEFAULT ''
        CHECK (challenge_type IN ('', 'dns01')),
    ADD COLUMN IF NOT EXISTS acme_directory text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS acme_email text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS dns_credential_id uuid REFERENCES dns_credentials(id),
    ADD COLUMN IF NOT EXISTS auto_renew boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS renew_before_days integer NOT NULL DEFAULT 30
        CHECK (renew_before_days >= 1 AND renew_before_days <= 60),
    ADD COLUMN IF NOT EXISTS renewal_status text NOT NULL DEFAULT 'idle'
        CHECK (renewal_status IN ('idle', 'issuing', 'renewing', 'succeeded', 'failed')),
    ADD COLUMN IF NOT EXISTS renewal_error text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS renewal_attempts integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS last_renewed_at timestamptz,
    ADD COLUMN IF NOT EXISTS last_renewal_attempt_at timestamptz,
    ADD COLUMN IF NOT EXISTS next_renewal_at timestamptz,
    ADD COLUMN IF NOT EXISTS rate_limited_until timestamptz,
    ADD COLUMN IF NOT EXISTS renewal_lease_until timestamptz,
    ADD COLUMN IF NOT EXISTS renewal_lease_token text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_sync_status text NOT NULL DEFAULT ''
        CHECK (last_sync_status IN ('', 'pending', 'synced', 'partial', 'failed')),
    ADD COLUMN IF NOT EXISTS last_sync_error text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_synced_at timestamptz;

CREATE INDEX IF NOT EXISTS certificates_acme_renewal_idx
    ON certificates (not_after, next_renewal_at)
    WHERE deleted_at IS NULL AND source = 'acme' AND auto_renew = true;

CREATE INDEX IF NOT EXISTS certificates_dns_credential_idx
    ON certificates (dns_credential_id)
    WHERE deleted_at IS NULL AND dns_credential_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS certificates_sync_retry_idx
    ON certificates (last_sync_status)
    WHERE deleted_at IS NULL AND last_sync_status IN ('pending', 'partial', 'failed');
