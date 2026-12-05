CREATE TABLE fork_sync_branch_mappings (
  id character varying PRIMARY KEY NOT NULL,
  installation_id bigint NOT NULL,
  github_repo_id bigint NOT NULL,
  source_branch character varying NOT NULL,
  target_branch character varying NOT NULL,
  enabled boolean NOT NULL DEFAULT true,
  strategy character varying NOT NULL DEFAULT '',
  period_minutes bigint NOT NULL DEFAULT 0,
  config_version character varying NOT NULL,
  last_result jsonb NULL,
  last_synced_at timestamptz NULL,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX fork_sync_branch_mappings_pair ON fork_sync_branch_mappings (github_repo_id, source_branch, target_branch);
CREATE UNIQUE INDEX fork_sync_branch_mappings_enabled_target ON fork_sync_branch_mappings (github_repo_id, target_branch) WHERE enabled;

ALTER TABLE fork_sync_run_items ADD COLUMN mapping_id character varying NOT NULL DEFAULT '';
ALTER TABLE fork_sync_run_items ADD COLUMN mapping_version character varying NOT NULL DEFAULT '';
ALTER TABLE fork_sync_run_items ADD COLUMN source_branch character varying NOT NULL DEFAULT '';
ALTER TABLE fork_sync_run_items ADD COLUMN target_branch character varying NOT NULL DEFAULT '';
DROP INDEX fork_sync_run_items_run_id_github_repo_id;
CREATE UNIQUE INDEX fork_sync_run_items_run_repo_mapping ON fork_sync_run_items (run_id, github_repo_id, mapping_id);
CREATE INDEX fork_sync_run_items_mapping_id ON fork_sync_run_items (mapping_id);
