-- Records the unified deploy that produced a release at creation time, so a deploy interrupted before
-- the release returned still resolves its release instead of leaving both rows unlinked.
ALTER TABLE releases
    ADD COLUMN deploy_id uuid;

CREATE INDEX releases_deploy_id
    ON releases USING btree (deploy_id)
    WHERE (deploy_id IS NOT NULL);
