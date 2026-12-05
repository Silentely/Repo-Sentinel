CREATE TABLE fork_sync_branch_mappings (
  id text PRIMARY KEY NOT NULL,
  installation_id integer NOT NULL,
  github_repo_id integer NOT NULL,
  source_branch text NOT NULL,
  target_branch text NOT NULL,
  enabled boolean NOT NULL DEFAULT true,
  strategy text NOT NULL DEFAULT '',
  period_minutes integer NOT NULL DEFAULT 0,
  config_version text NOT NULL,
  last_result json NULL,
  last_synced_at datetime NULL,
  created_at datetime NOT NULL,
  updated_at datetime NOT NULL
);
CREATE UNIQUE INDEX fork_sync_branch_mappings_pair ON fork_sync_branch_mappings (github_repo_id, source_branch, target_branch);
CREATE UNIQUE INDEX fork_sync_branch_mappings_enabled_target ON fork_sync_branch_mappings (github_repo_id, target_branch) WHERE enabled;

ALTER TABLE fork_sync_run_items ADD COLUMN mapping_id text NOT NULL DEFAULT '';
ALTER TABLE fork_sync_run_items ADD COLUMN mapping_version text NOT NULL DEFAULT '';
ALTER TABLE fork_sync_run_items ADD COLUMN source_branch text NOT NULL DEFAULT '';
ALTER TABLE fork_sync_run_items ADD COLUMN target_branch text NOT NULL DEFAULT '';
DROP INDEX fork_sync_run_items_run_id_github_repo_id;
CREATE UNIQUE INDEX fork_sync_run_items_run_repo_mapping ON fork_sync_run_items (run_id, github_repo_id, mapping_id);
CREATE INDEX fork_sync_run_items_mapping_id ON fork_sync_run_items (mapping_id);
