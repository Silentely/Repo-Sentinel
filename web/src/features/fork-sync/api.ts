import { apiRequest } from "../../lib/api/client";

export type Strategy = "disabled" | "monitor" | "direct" | "pr";
export type RunMode = "check" | "sync" | "dry_run";

export interface ForkSettings {
  enabled: boolean;
  default_strategy: Strategy;
  period_minutes: number;
  workers: number;
  run_timeout_seconds: number;
  repo_timeout_seconds: number;
  max_retries: number;
  retry_base_seconds: number;
  retry_max_seconds: number;
  retention_days: number;
  notify_failure: boolean;
  notify_conflict: boolean;
  notify_summary: boolean;
  notify_pr: boolean;
  next_scheduled_at?: string;
}

export interface ForkRepository {
  github_repo_id: number;
  installation_id: number;
  full_name: string;
  default_branch: string;
  parent_full_name: string;
  parent_default_branch: string;
  visibility: string;
  archived: boolean;
  disabled: boolean;
  user_disabled?: boolean;
  disabled_reason?: string;
  disabled_at?: string;
  disabled_previous_strategy?: Strategy;
  authorized: boolean;
  contents_read: boolean;
  contents_write: boolean;
  pull_requests_read: boolean;
  pull_requests_write: boolean;
  workflows_read: boolean;
  workflows_write: boolean;
  status: string;
  strategy: Strategy;
  ahead: number;
  behind: number;
  last_checked_at?: string;
  last_synced_at?: string;
  pr_url?: string;
  period_minutes?: number;
  contents_permission?: string;
  pull_requests_permission?: string;
  error_code?: string;
  error_message?: string;
  mappings?: BranchMapping[];
  has_pending_pr?: boolean;
}

export interface BranchMappingDraft {
  id?: string;
  config_version?: string;
  source_branch: string;
  target_branch: string;
  enabled: boolean;
  strategy?: Strategy;
  period_minutes?: number;
}

export interface BranchMapping extends BranchMappingDraft {
  id: string;
  config_version: string;
  last_result?: ForkRunItem;
  open_pr?: { number: number; url: string };
  last_synced_at?: string;
}

export interface ForkRun {
  id: string;
  trigger: string;
  mode: RunMode;
  status: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  cancel_requested_at?: string;
  total: number;
  processed: number;
  succeeded: number;
  already_current: number;
  skipped: number;
  disabled?: number;
  cancelled: number;
  failed: number;
  pending_pr: number;
}

export interface ForkRunItem {
  id: string;
  run_id?: string;
  source_branch?: string;
  target_branch?: string;
  github_repo_id: number;
  repository: string;
  parent_full_name: string;
  strategy: Strategy;
  status: string;
  error_code?: string;
  error_message?: string;
  fork_sha?: string;
  upstream_sha?: string;
  after_sha?: string;
  ahead: number;
  behind: number;
  pr_number?: number;
  pr_url?: string;
  attempts: number;
  attempt_history?: { number: number; started_at: string; finished_at?: string; duration_ms?: number; result?: string; error_code?: string }[];
  started_at?: string;
  finished_at?: string;
}

export interface ForkOverview {
  latest_finished_sync?: ForkRun;
  disabled: number;
  total: number;
  current: number;
  behind: number;
  diverged: number;
  pending_pr: number;
  failed: number;
}

export interface Page<T> {
  items: T[];
  total: number;
  page: number;
  page_size: number;
}

const base = "/api/v1/fork-sync";
export const forkQueryKey = ["fork-sync"] as const;

export interface ForkInstallation {
  id: string;
  installation_id: number;
  account_id: number;
  account_login: string;
  account_type: string;
  monitor_enabled: boolean;
  fork_sync_enabled: boolean;
  avatar_url: string;
  authorized: boolean;
  authorization_status: string;
  discovered_forks: number;
  current_authorization: boolean;
}

export function getOverview(signal: AbortSignal) {
  return apiRequest<ForkOverview>(base + "/overview", { signal });
}

export function getSettings(signal: AbortSignal) {
  return apiRequest<ForkSettings>(base + "/settings", { signal });
}

export function getForkInstallations(signal: AbortSignal) {
  return apiRequest<{ items: ForkInstallation[] }>("/api/v1/github/installations", { signal });
}

export function getRepositories(page: number, search: string, status: string, sort: string, signal: AbortSignal, pageSize = 20) {
  const params = new URLSearchParams({ page: String(page), page_size: String(pageSize), q: search, status, sort });
  return apiRequest<Page<ForkRepository>>(base + "/repositories?" + params.toString(), { signal });
}

export async function getAccountRepositories(installationID: number, search: string, status: string, sort: string, signal: AbortSignal) {
  const items: ForkRepository[] = [];
  for (let page = 1; ; page++) {
    const result = await getRepositories(page, search, status, sort, signal, 100);
    items.push(...result.items.filter((row) => row.installation_id === installationID));
    if (!result.items.length || page * result.page_size >= result.total) return items;
  }
}

function repositoryPath(id: number) {
  return base + "/repositories/" + id;
}

interface MappingSnapshot {
  mappings: BranchMapping[];
  revision: string;
}

export function getMappings(id: number, signal: AbortSignal) {
  return apiRequest<MappingSnapshot>(repositoryPath(id) + "/mappings", { signal });
}

export function saveMappings(id: number, mappings: BranchMappingDraft[], revision: string) {
  return apiRequest<MappingSnapshot>(repositoryPath(id) + "/mappings", {
    method: "PUT", body: JSON.stringify({ mappings, revision }),
  });
}

export function getBranches(id: number, side: "source" | "target", q: string, page: number, signal: AbortSignal) {
  const params = new URLSearchParams({ side, q, page: String(page) });
  return apiRequest<{ items: string[]; next_page: number }>(repositoryPath(id) + "/branches?" + params, { signal });
}

export function getMappingHistory(id: number, mappingID: string, page: number, signal: AbortSignal) {
  const params = new URLSearchParams({ page: String(page), page_size: "20" });
  return apiRequest<Page<ForkRunItem>>(repositoryPath(id) + "/mappings/" + encodeURIComponent(mappingID) + "/history?" + params, { signal });
}

export function getRuns(page: number, signal: AbortSignal) {
  return apiRequest<Page<ForkRun>>(base + "/runs?" + new URLSearchParams({ page: String(page), page_size: "20" }), { signal });
}

export function getRun(id: string, signal: AbortSignal) {
  return apiRequest<ForkRun & { items: ForkRunItem[] }>(base + "/runs/" + encodeURIComponent(id), { signal });
}

export function saveSettings(settings: ForkSettings) {
  return apiRequest<ForkSettings>(base + "/settings", { method: "PUT", body: JSON.stringify(settings) });
}

export function savePolicy(repositoryIDs: number[], strategy: Strategy, periodMinutes?: number) {
  return apiRequest<void>(base + "/repositories/policy", {
    method: "PUT",
    body: JSON.stringify({ repository_ids: repositoryIDs, strategy, period_minutes: periodMinutes }),
  });
}

export function setRepositoriesDisabled(repositoryIDs: number[], reason = "") {
  return apiRequest<{ repository_ids: number[]; disabled: boolean }>(base + "/repositories/disable", {
    method: "PUT", body: JSON.stringify({ repository_ids: repositoryIDs, reason }),
  });
}

export function restoreRepositories(repositoryIDs: number[]) {
  return apiRequest<{ repository_ids: number[]; disabled: boolean }>(base + "/repositories/restore", {
    method: "PUT", body: JSON.stringify({ repository_ids: repositoryIDs }),
  });
}

export function startRun(mode: RunMode, repositoryIDs?: number[], mappingID?: string) {
  return apiRequest<{ id: string }>(base + "/runs", {
    method: "POST",
    body: JSON.stringify({ mode, repository_ids: repositoryIDs, mapping_id: mappingID }),
  });
}

export function runAction(id: string, action: "cancel" | "retry", repositoryIDs?: number[]) {
  return apiRequest<{ id?: string } | undefined>(base + "/runs/" + encodeURIComponent(id) + "/" + action, {
    method: "POST",
    body: repositoryIDs ? JSON.stringify({ repository_ids: repositoryIDs }) : undefined,
  });
}
