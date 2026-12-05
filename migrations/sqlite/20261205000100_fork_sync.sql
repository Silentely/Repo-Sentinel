CREATE TABLE `fork_sync_states` (
  `github_repo_id` integer PRIMARY KEY NOT NULL,
  `installation_id` integer NOT NULL,
  `parent_repo_id` integer NOT NULL DEFAULT 0,
  `source_repo_id` integer NOT NULL DEFAULT 0,
  `full_name` text NOT NULL DEFAULT '',
  `default_branch` text NOT NULL DEFAULT '',
  `parent_full_name` text NOT NULL DEFAULT '',
  `parent_default_branch` text NOT NULL DEFAULT '',
  `source_full_name` text NOT NULL DEFAULT '',
  `source_default_branch` text NOT NULL DEFAULT '',
  `visibility` text NOT NULL DEFAULT '',
  `status` text NOT NULL DEFAULT '',
  `error_code` text NOT NULL DEFAULT '',
  `error_message` text NOT NULL DEFAULT '',
  `fork_sha` text NOT NULL DEFAULT '',
  `upstream_sha` text NOT NULL DEFAULT '',
  `archived` boolean NOT NULL DEFAULT false,
  `disabled` boolean NOT NULL DEFAULT false,
  `authorized` boolean NOT NULL DEFAULT false,
  `pr_number` integer NOT NULL DEFAULT 0,
  `pr_url` text NOT NULL DEFAULT '',
  `ahead` integer NOT NULL DEFAULT 0,
  `behind` integer NOT NULL DEFAULT 0,
  `last_checked_at` datetime NULL,
  `last_synced_at` datetime NULL,
  `updated_at` datetime NOT NULL
);
CREATE INDEX `fork_sync_states_installation_id` ON `fork_sync_states` (`installation_id`);
CREATE INDEX `fork_sync_states_status_id` ON `fork_sync_states` (`status`, `github_repo_id`);

CREATE TABLE `fork_sync_runs` (
  `id` text PRIMARY KEY NOT NULL,
  `config` json NOT NULL,
  `trigger` text NOT NULL DEFAULT '',
  `mode` text NOT NULL DEFAULT '',
  `status` text NOT NULL DEFAULT '',
  `requested_by` text NOT NULL DEFAULT '',
  `claim_token` text NOT NULL DEFAULT '',
  `started_at` datetime NULL,
  `finished_at` datetime NULL,
  `cancel_requested_at` datetime NULL,
  `created_at` datetime NOT NULL,
  `updated_at` datetime NOT NULL
);
CREATE INDEX `fork_sync_runs_status_created_at` ON `fork_sync_runs` (`status`, `created_at`);
CREATE INDEX `fork_sync_runs_finished_at` ON `fork_sync_runs` (`finished_at`);
CREATE UNIQUE INDEX `fork_sync_runs_single_running` ON `fork_sync_runs` (`status`) WHERE status = 'running';

CREATE TABLE `fork_sync_run_items` (
  `id` text PRIMARY KEY NOT NULL,
  `run_id` text NOT NULL,
  `github_repo_id` integer NOT NULL,
  `repository` text NOT NULL DEFAULT '',
  `parent_full_name` text NOT NULL DEFAULT '',
  `strategy` text NOT NULL DEFAULT '',
  `status` text NOT NULL DEFAULT '',
  `error_code` text NOT NULL DEFAULT '',
  `error_message` text NOT NULL DEFAULT '',
  `fork_sha` text NOT NULL DEFAULT '',
  `upstream_sha` text NOT NULL DEFAULT '',
  `after_sha` text NOT NULL DEFAULT '',
  `pr_url` text NOT NULL DEFAULT '',
  `attempt_history` json NULL,
  `attempts` integer NOT NULL DEFAULT 0,
  `ahead` integer NOT NULL DEFAULT 0,
  `behind` integer NOT NULL DEFAULT 0,
  `pr_number` integer NOT NULL DEFAULT 0,
  `started_at` datetime NULL,
  `finished_at` datetime NULL,
  `created_at` datetime NOT NULL,
  `updated_at` datetime NOT NULL,
  FOREIGN KEY (`run_id`) REFERENCES `fork_sync_runs` (`id`) ON DELETE CASCADE
);
CREATE UNIQUE INDEX `fork_sync_run_items_run_id_github_repo_id` ON `fork_sync_run_items` (`run_id`, `github_repo_id`);
CREATE INDEX `fork_sync_run_items_run_id_status` ON `fork_sync_run_items` (`run_id`, `status`);
