ALTER TABLE `fork_sync_states` ADD COLUMN `contents_read` boolean NOT NULL DEFAULT false;
ALTER TABLE `fork_sync_states` ADD COLUMN `contents_write` boolean NOT NULL DEFAULT false;
ALTER TABLE `fork_sync_states` ADD COLUMN `pull_requests_read` boolean NOT NULL DEFAULT false;
ALTER TABLE `fork_sync_states` ADD COLUMN `pull_requests_write` boolean NOT NULL DEFAULT false;
ALTER TABLE `fork_sync_states` ADD COLUMN `workflows_read` boolean NOT NULL DEFAULT false;
ALTER TABLE `fork_sync_states` ADD COLUMN `workflows_write` boolean NOT NULL DEFAULT false;
