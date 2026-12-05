ALTER TABLE github_installations ADD COLUMN account_id bigint NOT NULL DEFAULT 0;
ALTER TABLE github_installations ADD COLUMN monitor_enabled boolean NOT NULL DEFAULT true;
ALTER TABLE github_installations ADD COLUMN fork_sync_enabled boolean NOT NULL DEFAULT true;
ALTER TABLE github_installations ADD COLUMN revoked boolean NOT NULL DEFAULT false;
