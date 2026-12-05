ALTER TABLE github_installations ADD COLUMN account_id bigint NOT NULL DEFAULT 0;
ALTER TABLE github_installations ADD COLUMN monitor_enabled bool NOT NULL DEFAULT true;
ALTER TABLE github_installations ADD COLUMN fork_sync_enabled bool NOT NULL DEFAULT true;
ALTER TABLE github_installations ADD COLUMN revoked bool NOT NULL DEFAULT false;
