-- Destructive rollback: removes ACME certificate metadata, unissued ACME certificate rows,
-- ACME account registrations, and DNS provider credentials.

DROP INDEX IF EXISTS certificates_sync_retry_idx;
DROP INDEX IF EXISTS certificates_dns_credential_idx;
DROP INDEX IF EXISTS certificates_acme_renewal_idx;

DELETE FROM certificates
WHERE key_secret_id IS NULL OR not_before IS NULL OR not_after IS NULL;

ALTER TABLE certificates
    DROP COLUMN IF EXISTS last_synced_at,
    DROP COLUMN IF EXISTS last_sync_error,
    DROP COLUMN IF EXISTS last_sync_status,
    DROP COLUMN IF EXISTS renewal_lease_token,
    DROP COLUMN IF EXISTS renewal_lease_until,
    DROP COLUMN IF EXISTS rate_limited_until,
    DROP COLUMN IF EXISTS next_renewal_at,
    DROP COLUMN IF EXISTS last_renewal_attempt_at,
    DROP COLUMN IF EXISTS last_renewed_at,
    DROP COLUMN IF EXISTS renewal_attempts,
    DROP COLUMN IF EXISTS renewal_error,
    DROP COLUMN IF EXISTS renewal_status,
    DROP COLUMN IF EXISTS renew_before_days,
    DROP COLUMN IF EXISTS auto_renew,
    DROP COLUMN IF EXISTS dns_credential_id,
    DROP COLUMN IF EXISTS acme_email,
    DROP COLUMN IF EXISTS acme_directory,
    DROP COLUMN IF EXISTS challenge_type,
    DROP COLUMN IF EXISTS source,
    ALTER COLUMN certificate_pem DROP DEFAULT,
    ALTER COLUMN fingerprint_sha256 DROP DEFAULT,
    ALTER COLUMN key_secret_id SET NOT NULL,
    ALTER COLUMN not_before SET NOT NULL,
    ALTER COLUMN not_after SET NOT NULL;

DROP TABLE IF EXISTS acme_accounts;
DROP TABLE IF EXISTS dns_credentials;
