DROP INDEX IF EXISTS releases_deploy_id;

ALTER TABLE releases
    DROP COLUMN IF EXISTS deploy_id;
