CREATE TABLE "fork_sync_states" (
  "github_repo_id" bigint PRIMARY KEY NOT NULL,
  "installation_id" bigint NOT NULL,
  "parent_repo_id" bigint NOT NULL DEFAULT 0,
  "source_repo_id" bigint NOT NULL DEFAULT 0,
  "full_name" character varying NOT NULL DEFAULT '',
  "default_branch" character varying NOT NULL DEFAULT '',
  "parent_full_name" character varying NOT NULL DEFAULT '',
  "parent_default_branch" character varying NOT NULL DEFAULT '',
  "source_full_name" character varying NOT NULL DEFAULT '',
  "source_default_branch" character varying NOT NULL DEFAULT '',
  "visibility" character varying NOT NULL DEFAULT '',
  "status" character varying NOT NULL DEFAULT '',
  "error_code" character varying NOT NULL DEFAULT '',
  "error_message" character varying NOT NULL DEFAULT '',
  "fork_sha" character varying NOT NULL DEFAULT '',
  "upstream_sha" character varying NOT NULL DEFAULT '',
  "archived" boolean NOT NULL DEFAULT false,
  "disabled" boolean NOT NULL DEFAULT false,
  "authorized" boolean NOT NULL DEFAULT false,
  "pr_number" bigint NOT NULL DEFAULT 0,
  "pr_url" character varying NOT NULL DEFAULT '',
  "ahead" bigint NOT NULL DEFAULT 0,
  "behind" bigint NOT NULL DEFAULT 0,
  "last_checked_at" timestamptz NULL,
  "last_synced_at" timestamptz NULL,
  "updated_at" timestamptz NOT NULL
);
CREATE INDEX "fork_sync_states_installation_id" ON "fork_sync_states" ("installation_id");
CREATE INDEX "fork_sync_states_status_id" ON "fork_sync_states" ("status", "github_repo_id");

CREATE TABLE "fork_sync_runs" (
  "id" character varying PRIMARY KEY NOT NULL,
  "config" jsonb NOT NULL,
  "trigger" character varying NOT NULL DEFAULT '',
  "mode" character varying NOT NULL DEFAULT '',
  "status" character varying NOT NULL DEFAULT '',
  "requested_by" character varying NOT NULL DEFAULT '',
  "claim_token" character varying NOT NULL DEFAULT '',
  "started_at" timestamptz NULL,
  "finished_at" timestamptz NULL,
  "cancel_requested_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL
);
CREATE INDEX "fork_sync_runs_status_created_at" ON "fork_sync_runs" ("status", "created_at");
CREATE INDEX "fork_sync_runs_finished_at" ON "fork_sync_runs" ("finished_at");
CREATE UNIQUE INDEX "fork_sync_runs_single_running" ON "fork_sync_runs" ("status") WHERE status = 'running';

CREATE TABLE "fork_sync_run_items" (
  "id" character varying PRIMARY KEY NOT NULL,
  "run_id" character varying NOT NULL,
  "github_repo_id" bigint NOT NULL,
  "repository" character varying NOT NULL DEFAULT '',
  "parent_full_name" character varying NOT NULL DEFAULT '',
  "strategy" character varying NOT NULL DEFAULT '',
  "status" character varying NOT NULL DEFAULT '',
  "error_code" character varying NOT NULL DEFAULT '',
  "error_message" character varying NOT NULL DEFAULT '',
  "fork_sha" character varying NOT NULL DEFAULT '',
  "upstream_sha" character varying NOT NULL DEFAULT '',
  "after_sha" character varying NOT NULL DEFAULT '',
  "pr_url" character varying NOT NULL DEFAULT '',
  "attempt_history" jsonb NULL,
  "attempts" bigint NOT NULL DEFAULT 0,
  "ahead" bigint NOT NULL DEFAULT 0,
  "behind" bigint NOT NULL DEFAULT 0,
  "pr_number" bigint NOT NULL DEFAULT 0,
  "started_at" timestamptz NULL,
  "finished_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  FOREIGN KEY ("run_id") REFERENCES "fork_sync_runs" ("id") ON DELETE CASCADE
);
CREATE UNIQUE INDEX "fork_sync_run_items_run_id_github_repo_id" ON "fork_sync_run_items" ("run_id", "github_repo_id");
CREATE INDEX "fork_sync_run_items_run_id_status" ON "fork_sync_run_items" ("run_id", "status");
