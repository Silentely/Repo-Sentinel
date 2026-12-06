import { queryOptions } from "@tanstack/react-query";

import { apiRequest } from "../../lib/api/client";

export interface SyncFreshnessSummary {
  as_of: string;
  max_lag_seconds: number;
  lagging_repo_count: number;
  most_lagged_repo_name?: string;
  has_sync_error: boolean;
}

export interface DashboardStats {
  open_issues: number;
  open_pulls: number;
  failed_actions: number;
  open_security: number;
  events_24h: number;
  outbox_dead: number;
  repos_active: number;
  repos_baseline: number;
  channels_enabled: number;
  freshness?: SyncFreshnessSummary;
}

export interface Repository {
  id: string;
  type: string;
  sync_status: string;
  github_repo_id?: number;
  installation_id?: string;
  full_name: string;
  owner: string;
  name: string;
  is_private: boolean;
  is_archived: boolean;
  monitor_enabled: boolean;
  issues_enabled: boolean;
  pr_enabled: boolean;
  actions_enabled: boolean;
  alerts_enabled: boolean;
  stars_enabled: boolean;
  watches_enabled: boolean;
  html_url: string;
  updated_at: string;
  default_branch?: string;
  last_synced_at?: string;
  last_sync_error_code?: string;
}

export interface MonitorEvent {
  id: string;
  kind: string;
  action: string;
  title: string;
  severity: string;
  actor: string;
  html_url: string;
  occurred_at: string;
  repository_id?: string;
  /** 事件附加数据：star 追踪的 release 事件无 repository_id，仓库名回退读取 payload_summary.repository。 */
  payload_summary?: Record<string, unknown>;
}

export interface OutboxItem {
  id: string;
  channel_id: string;
  channel_type: string;
  status: string;
  title: string;
  attempt_count: number;
  last_error_code: string;
  html_url: string;
  created_at: string;
  updated_at: string;
  /** 下次重试时刻（pending/sending 条目排障最有用）；无重试计划时为空。 */
  next_attempt_at?: string;
  /** Telegram HTML 格式正文（详情抽屉纯文本化展示）。 */
  body_text?: string;
}

/** 通知渠道类型字面量（后端仅两种，收窄后无需再断言）。 */
export type ChannelType = "telegram" | "http_webhook" | "feishu" | "wecom" | "dingtalk" | "discord" | "bark" | "slack";

export type TestScenario = "default" | "security_alert" | "ci_failure" | "periodic_digest";

export interface WebhookDeliveryItem {
  id: string;
  delivery_id: string;
  event_type: string;
  action: string;
  repository_full_name: string;
  status: string;
  error_code?: string;
  received_at: string;
  processed_at?: string;
}

export interface WebhookDeliveryDetail {
  delivery: WebhookDeliveryItem;
  payload_json: Record<string, unknown> | unknown[];
  payload_raw: string;
}

export interface WorkflowStat {
  name: string;
  total_runs: number;
  failed_runs: number;
  failure_rate: number;
  avg_duration_seconds: number;
}

export interface FailureClusterStat {
  category: string;
  label: string;
  count: number;
  percentage: number;
  can_retry: boolean;
}

export interface ActionsInsights {
  total_runs: number;
  success_runs: number;
  failed_runs: number;
  cancelled_runs: number;
  success_rate: number;
  avg_duration_seconds: number;
  median_duration_seconds: number;
  p95_duration_seconds: number;
  top_failing_workflows: WorkflowStat[];
  failure_clusters?: FailureClusterStat[];
}

export interface StagnantItem {
  id: string;
  number: number;
  title: string;
  kind: string;
  days_stagnant: number;
  html_url: string;
  updated_at: string;
}

export interface HealthReport {
  score: number;
  grade: "A" | "B" | "C" | "D" | string;
  summary: string;
  dimensions: {
    issue_responsiveness: number;
    pr_velocity: number;
    ci_health: number;
    security_posture: number;
  };
  stagnant_items: StagnantItem[];
}

export interface NotificationChannelRow {
  id: string;
  channel_type: ChannelType;
  name: string;
  enabled: boolean;
  target: string;
  secret_configured: boolean;
  // 订阅的实时通知类型；null 表示全部订阅。
  event_kinds: string[] | null;
  digest_enabled: boolean;
  ignore_bots: boolean;
  receive_daily_digest?: boolean;
  receive_weekly_report?: boolean;
  receive_monthly_report?: boolean;
  quiet_hours_enabled?: boolean;
  quiet_hours_start?: string;
  quiet_hours_end?: string;
  quiet_hours_tz?: string;
  repo_pattern?: string;
  branch_filter?: string;
  min_severity?: string;
  incident_tags?: string[] | null;
  updated_at?: string;
}

export const channelsQueryOptions = queryOptions({
  queryKey: ["channels"] as const,
  queryFn: () => apiRequest<{ items: NotificationChannelRow[] }>("/api/v1/notifications/channels"),
  staleTime: 15_000,
});

export interface Page<T> {
  items: T[];
  page: number;
  per_page: number;
  total: number;
}

export const dashboardQueryOptions = queryOptions({
  queryKey: ["dashboard"] as const,
  queryFn: () => apiRequest<DashboardStats>("/api/v1/dashboard"),
  staleTime: 15_000,
  refetchInterval: 90_000,
  refetchOnWindowFocus: true,
});

export const repositoriesQueryOptions = queryOptions({
  queryKey: ["repositories"] as const,
  // 列表筛选下拉、仓库页、仪表盘共用；per_page 对齐后端 normalizePage(100)。
  // 超过一页时循环翻页拉全：此前固定取首页 100 条，尾部仓库在所有消费方静默缺失。
  queryFn: async (): Promise<Page<Repository>> => {
    const first = await apiRequest<Page<Repository>>("/api/v1/repositories?per_page=100");
    if (first.items.length >= first.total) return first;
    const items = [...first.items];
    // 防御上限：total 异常放大（服务端 bug/代理篡改）时不陷入无界串行请求循环。
    const pageCount = Math.min(Math.ceil(first.total / first.per_page), 50);
    if (Math.ceil(first.total / first.per_page) > 50) {
      console.warn(`仓库总数 ${first.total} 超出防御上限（5000），仅拉取前 50 页`);
    }
    const restPages = await Promise.all(
      Array.from({ length: pageCount - 1 }, (_, i) =>
        apiRequest<Page<Repository>>(`/api/v1/repositories?per_page=100&page=${i + 2}`)
      )
    );
    for (const page of restPages) {
      items.push(...page.items);
    }
    // 按 id 去重：分页期间若有并发新增或分页偏移，避免向下游抛出重复 id 导致 React key 冲突
    const deduplicated = Array.from(new Map(items.map((r) => [r.id, r])).values());
    return { ...first, items: deduplicated };
  },
  staleTime: 15_000,
});

/** 仪表盘「通知投递」与「最近事件」面板的展示上限：只取最近 N 条，避免长列表拖垮首屏。 */
export const DASHBOARD_FEED_LIMIT = 15;

/** 事件列表查询（perPage 可调）：仪表盘取最近 15 条，列表页可放大。 */
export const eventsQueryOptions = (perPage = 30) =>
  queryOptions({
    queryKey: ["events", perPage] as const,
    queryFn: () => apiRequest<Page<MonitorEvent>>(`/api/v1/events?per_page=${perPage}`),
    staleTime: 15_000,
    refetchInterval: 90_000,
    refetchOnWindowFocus: true,
  });

/** Outbox 轮询节拍：有待投递/投递中条目时 15s 跟进，空闲（含首次加载前）降为 60s。 */
const OUTBOX_ACTIVE_STATUSES = new Set(["pending", "sending"]);
const OUTBOX_ACTIVE_REFETCH_MS = 15_000;
const OUTBOX_IDLE_REFETCH_MS = 60_000;

/** Outbox 分页查询（参数化：status / channel_type / per_page），仪表盘与发件箱页共用单一实现。 */
export const outboxQueryOptions = (status = "", channelType = "", perPage = 50) =>
  queryOptions({
    queryKey: ["outbox", status, channelType, perPage] as const,
    queryFn: () => {
      const params = new URLSearchParams({ per_page: String(perPage) });
      if (status) params.set("status", status);
      if (channelType) params.set("channel_type", channelType);
      return apiRequest<Page<OutboxItem>>(`/api/v1/notifications/outbox?${params.toString()}`);
    },
    staleTime: 15_000,
    refetchInterval: (query) => {
      const items = query.state.data?.items;
      if (!items?.length) return OUTBOX_IDLE_REFETCH_MS;
      return items.some((it) => OUTBOX_ACTIVE_STATUSES.has(it.status))
        ? OUTBOX_ACTIVE_REFETCH_MS
        : OUTBOX_IDLE_REFETCH_MS;
    },
  });

export async function activateRepository(id: string): Promise<Repository> {
  return apiRequest<Repository>(`/api/v1/repositories/${id}/activate`, {
    method: "POST",
    body: JSON.stringify({}),
  });
}

/** 彻底删除仓库并级联清理全部本地数据（PR/Issue、事件、告警、快照、游标、待投递通知），不可恢复。 */
export async function deleteRepository(id: string): Promise<void> {
  await apiRequest(`/api/v1/repositories/${id}`, { method: "DELETE" });
}

export async function retryOutbox(id: string): Promise<void> {
  await apiRequest(`/api/v1/notifications/outbox/${id}/retry`, {
    method: "POST",
    body: JSON.stringify({}),
  });
}

/** 一键重新排队全部失败投递（可选渠道过滤），后端单次 UPDATE 完成；返回重新排队条数。 */
export async function retryAllDeadOutbox(channelType = ""): Promise<number> {
  const params = channelType ? `?channel_type=${encodeURIComponent(channelType)}` : "";
  const res = await apiRequest<{ retried: number }>(`/api/v1/notifications/outbox/retry-dead${params}`, {
    method: "POST",
    body: JSON.stringify({}),
  });
  return res.retried;
}

export async function upsertChannel(
  type: ChannelType,
  body: {
    name?: string;
    enabled: boolean;
    target: string;
    secret?: string;
    // 订阅的实时通知类型；不传则保留后端现值。
    event_kinds?: string[];
    digest_enabled?: boolean;
    ignore_bots?: boolean;
    receive_daily_digest?: boolean;
    receive_weekly_report?: boolean;
    receive_monthly_report?: boolean;
    quiet_hours_enabled?: boolean;
    quiet_hours_start?: string;
    quiet_hours_end?: string;
    quiet_hours_tz?: string;
    repo_pattern?: string;
    branch_filter?: string;
    min_severity?: string;
    incident_tags?: string[];
  },
): Promise<void> {
  await apiRequest(`/api/v1/notifications/channels/${type}`, {
    method: "PUT",
    body: JSON.stringify(body),
  });
}

export async function testChannel(type: ChannelType, scenario: TestScenario = "default"): Promise<{ status: string }> {
  return apiRequest(`/api/v1/notifications/channels/${type}/test`, {
    method: "POST",
    body: JSON.stringify({ scenario }),
  });
}

export async function deleteChannel(type: ChannelType): Promise<void> {
  await apiRequest(`/api/v1/notifications/channels/${type}`, {
    method: "DELETE",
  });
}

export async function toggleChannel(type: ChannelType, enabled: boolean): Promise<void> {
  await apiRequest(`/api/v1/notifications/channels/${type}/toggle`, {
    method: "PATCH",
    body: JSON.stringify({ enabled }),
  });
}

export async function reconcileRepository(id: string): Promise<void> {
  await apiRequest(`/api/v1/repositories/${id}/reconcile`, {
    method: "POST",
    body: JSON.stringify({}),
  });
}

export interface RepositorySettings {
  monitor_enabled?: boolean;
  issues_enabled?: boolean;
  pr_enabled?: boolean;
  actions_enabled?: boolean;
  alerts_enabled?: boolean;
  stars_enabled?: boolean;
  watches_enabled?: boolean;
  is_archived?: boolean;
}

export async function updateRepositorySettings(id: string, settings: RepositorySettings): Promise<Repository> {
  return apiRequest<Repository>(`/api/v1/repositories/${id}/settings`, {
    method: "PATCH",
    body: JSON.stringify(settings),
  });
}

/** 设置 Issue/PR 本地忽略标记（不回写 GitHub）。 */
export async function setWorkItemIgnored(id: string, ignored: boolean): Promise<void> {
  await apiRequest(`/api/v1/work-items/${id}/ignored`, {
    method: "PATCH",
    body: JSON.stringify({ ignored }),
  });
}

/** 删除本地工作项（用于已在 GitHub 侧硬删除的 Issue/PR）。 */
export async function deleteWorkItem(id: string): Promise<void> {
  await apiRequest(`/api/v1/work-items/${id}`, {
    method: "DELETE",
  });
}

/** 批量设置 Issue/PR 本地忽略标记。 */
export async function batchSetWorkItemIgnored(ids: string[], ignored: boolean): Promise<{ updated_count: number }> {
  return apiRequest<{ updated_count: number }>("/api/v1/work-items/batch-ignore", {
    method: "POST",
    body: JSON.stringify({ ids, ignored }),
  });
}

/** 设置 Workflow Run 本地忽略标记。 */
export async function setWorkflowRunIgnored(id: string, ignored: boolean): Promise<void> {
  await apiRequest(`/api/v1/workflow-runs/${id}/ignored`, {
    method: "PATCH",
    body: JSON.stringify({ ignored }),
  });
}

/** 设置安全告警本地忽略标记（与 GitHub dismissed 独立）。 */
export async function setSecurityAlertIgnored(id: string, ignored: boolean): Promise<void> {
  await apiRequest(`/api/v1/security-alerts/${id}/ignored`, {
    method: "PATCH",
    body: JSON.stringify({ ignored }),
  });
}

export async function reconcileAll(): Promise<void> {
  await apiRequest("/api/v1/sync/reconcile", {
    method: "POST",
    body: JSON.stringify({}),
  });
}

export interface GitHubConfigStatus {
  app_id_configured: boolean;
  client_id_configured: boolean;
  private_key_configured: boolean;
  webhook_secret_configured: boolean;
  webhook_previous_secret_configured?: boolean;
  external_pat_configured: boolean;
  webhook_path: string;
  app_id_source?: string;
  client_id_source?: string;
  private_key_source?: string;
  webhook_secret_source?: string;
  public_base_url_source?: string;
}

export interface GitHubRuntimeConfig {
  app_id: number;
  client_id: string;
  private_key_path: string;
  public_base_url: string;
  webhook_path: string;
  webhook_url: string;
  app_id_configured: boolean;
  client_id_configured: boolean;
  private_key_configured: boolean;
  webhook_secret_configured: boolean;
  external_pat_configured: boolean;
  app_id_source: string;
  client_id_source: string;
  private_key_source: string;
  webhook_secret_source: string;
  public_base_url_source: string;
  app_id_locked: boolean;
  client_id_locked: boolean;
  private_key_locked: boolean;
  webhook_secret_locked: boolean;
  public_base_url_locked: boolean;
  can_edit_in_ui: boolean;
  note: string;
}

export interface GitHubRuntimeConfigInput {
  app_id?: number;
  client_id?: string;
  private_key_path?: string;
  private_key_pem?: string;
  webhook_secret?: string;
  public_base_url?: string;
  clear_private_key?: boolean;
  clear_webhook_secret?: boolean;
}

export interface VersionInfo {
  version?: string;
  git_sha?: string;
  git_branch?: string;
  build_time?: string;
  build_channel?: string;
  go_version?: string;
  database_driver?: string;
  schema_version?: string;
  update_check_enabled?: boolean;
  public_base_url?: string;
  http_addr?: string;
  github?: GitHubConfigStatus;
}

export interface UpdateCheckInfo {
  enabled: boolean;
  latest_version?: string;
  latest_url?: string;
  update_available: boolean;
  checked_at?: string;
  error?: string;
  source?: string;
  cached?: boolean;
}

export interface VersionCheckResponse {
  version: VersionInfo;
  update_check: UpdateCheckInfo;
}

export interface SystemSettings {
  "admin.timezone"?: string;
  "digest.local_time"?: string;
  "digest.send_empty"?: boolean;
  "notify.aggregate_window_sec"?: number;
  "notify.burst_threshold"?: number;
  "display.closed_limit"?: number;
  "notify.burst_window_sec"?: number;
  "retention.events_days"?: number;
  "retention.outbox_days"?: number;
  "retention.webhook_deliveries_days"?: number;
  "ai.auto_label_enabled"?: boolean;
  "feature.issues"?: boolean;
  "feature.pull_requests"?: boolean;
  "feature.actions"?: boolean;
  "feature.security_alerts"?: boolean;
  "feature.stars"?: boolean;
  "feature.watches"?: boolean;
  "feature.starred_releases"?: boolean;
  "report.weekly_enabled"?: boolean;
  "report.weekly_day"?: string;
  "report.monthly_enabled"?: boolean;
  "report.monthly_day"?: number;
  "chatops.telegram.allowed_user_ids"?: string;
  "chatops.feishu.allowed_user_ids"?: string;
  "chatops.slack.allowed_user_ids"?: string;
}

export interface Installation {
  id: string;
  installation_id: number;
  account_id: number;
  account_login: string;
  account_type: string;
  suspended: string;
  monitor_enabled: boolean;
  fork_sync_enabled: boolean;
  avatar_url: string;
  authorized: boolean;
  authorization_status: string;
  discovered_forks: number;
  repository_count?: number;
  current_authorization: boolean;
}

export interface InstallationCapabilityItem {
  module: string;
  account_id: number;
  installation_id?: number;
  repository_id?: string;
  allowed: boolean;
  auto_enabled: boolean;
  manual_read_allowed: boolean;
  write_allowed: boolean;
  authorized: boolean;
  explicit: boolean;
  source: string;
  gate_reason?: string;
  monitor_enabled: boolean;
  fork_sync_enabled: boolean;
}

export interface InstallationCapabilitiesResponse {
  installation_id: number;
  account_id: number;
  account_login: string;
  account_type: string;
  monitor_enabled: boolean;
  fork_sync_enabled: boolean;
  items: InstallationCapabilityItem[];
}

export function getInstallationCapabilities(installationID: number, signal?: AbortSignal) {
  return apiRequest<InstallationCapabilitiesResponse>(
    `/api/v1/github/installations/${installationID}/capabilities`,
    { signal },
  );
}

export const versionQueryOptions = queryOptions({
  queryKey: ["version"] as const,
  queryFn: () => apiRequest<VersionInfo>("/api/v1/system/version"),
  staleTime: 30_000,
});

export const settingsQueryOptions = queryOptions({
  queryKey: ["system-settings"] as const,
  queryFn: () => apiRequest<SystemSettings>("/api/v1/system/settings"),
  staleTime: 30_000,
});

export const installationsQueryOptions = queryOptions({
  queryKey: ["installations"] as const,
  queryFn: () => apiRequest<{ items: Installation[] }>("/api/v1/github/installations"),
  staleTime: 15_000,
});

export function saveInstallationScope(installationID: number, monitorEnabled: boolean, forkSyncEnabled: boolean) {
  return apiRequest<void>(`/api/v1/github/installations/${installationID}/scope`, {
    method: "PUT",
    body: JSON.stringify({ monitor_enabled: monitorEnabled, fork_sync_enabled: forkSyncEnabled }),
  });
}

export async function checkForUpdates(force = true): Promise<VersionCheckResponse> {
  return apiRequest<VersionCheckResponse>(`/api/v1/system/version/check?force=${force ? "true" : "false"}`, {
    method: "POST",
    body: JSON.stringify({}),
  });
}

export async function saveSystemSettings(body: SystemSettings): Promise<SystemSettings> {
  return apiRequest<SystemSettings>("/api/v1/system/settings", {
    method: "PUT",
    body: JSON.stringify(body),
  });
}

export async function addExternalRepository(
  fullName: string,
): Promise<Repository & { already_registered?: boolean }> {
  // 服务端对已登记的外部仓返回 200 + already_registered=true（不重置同步状态），
  // 新建返回 201 且不带该字段；提示语据此区分，避免对未发生的事承诺基线同步。
  return apiRequest<Repository & { already_registered?: boolean }>("/api/v1/repositories/external", {
    method: "POST",
    body: JSON.stringify({ full_name: fullName }),
  });
}

export const githubConfigQueryOptions = queryOptions({
  queryKey: ["github-config"] as const,
  queryFn: () => apiRequest<GitHubRuntimeConfig>("/api/v1/github/config"),
  staleTime: 10_000,
});

export async function saveGitHubConfig(body: GitHubRuntimeConfigInput): Promise<GitHubRuntimeConfig> {
  return apiRequest<GitHubRuntimeConfig>("/api/v1/github/config", {
    method: "PUT",
    body: JSON.stringify(body),
  });
}

// ---- AI 集成配置（管理台可编辑；API Key 加密存储，不回显明文）----

export interface AIConfig {
  enabled: boolean;
  base_url: string;
  model: string;
  timeout_sec: number;
  max_tokens: number;
  retries: number;
  digest_enabled: boolean;
  triage_enabled: boolean;
  release_summary_enabled: boolean;
  code_review_enabled: boolean;
  code_review_comment_on_pr: boolean;
  failure_analysis_enabled: boolean;
  api_key_configured: boolean;
  enabled_source: string;
  base_url_source: string;
  model_source: string;
  timeout_source: string;
  max_tokens_source: string;
  retries_source: string;
  api_key_source: string;
  digest_enabled_source: string;
  triage_enabled_source: string;
  release_summary_enabled_source: string;
  code_review_enabled_source: string;
  code_review_comment_on_pr_source: string;
  failure_analysis_enabled_source: string;
  enabled_locked: boolean;
  base_url_locked: boolean;
  model_locked: boolean;
  timeout_locked: boolean;
  max_tokens_locked: boolean;
  retries_locked: boolean;
  api_key_locked: boolean;
  digest_enabled_locked: boolean;
  triage_enabled_locked: boolean;
  release_summary_enabled_locked: boolean;
  code_review_enabled_locked: boolean;
  code_review_comment_on_pr_locked: boolean;
  failure_analysis_enabled_locked: boolean;
  can_edit_in_ui: boolean;
  note: string;
}

export interface AIConfigInput {
  enabled?: boolean;
  base_url?: string;
  model?: string;
  timeout_sec?: number;
  max_tokens?: number;
  retries?: number;
  digest_enabled?: boolean;
  triage_enabled?: boolean;
  release_summary_enabled?: boolean;
  code_review_enabled?: boolean;
  code_review_comment_on_pr?: boolean;
  failure_analysis_enabled?: boolean;
  api_key?: string;
  clear_api_key?: boolean;
}

export const aiConfigQueryOptions = queryOptions({
  queryKey: ["ai-config"] as const,
  queryFn: () => apiRequest<AIConfig>("/api/v1/ai/config"),
  staleTime: 10_000,
});

export async function saveAIConfig(body: AIConfigInput): Promise<AIConfig> {
  return apiRequest<AIConfig>("/api/v1/ai/config", {
    method: "PUT",
    body: JSON.stringify(body),
  });
}

// ---- Star Release 追踪 ----

export interface StarredReleasesConfig {
  username: string;
  star_sync_interval: string;
  release_poll_interval: string;
  max_trackers: number;
  notify_prerelease: boolean;
  enabled: boolean;
  ai_release_summary_enabled: boolean;
  /** 最近一次完整 star 同步的落定时刻（RFC3339，未同步过为空）。 */
  last_star_sync_at?: string;
  counts: {
    tracking: number;
    inactive: number;
    disabled: number;
    unavailable: number;
  };
}

export interface StarredReleasesConfigInput {
  username?: string;
  star_sync_interval?: string;
  release_poll_interval?: string;
  max_trackers?: number;
  notify_prerelease?: boolean;
  enabled?: boolean;
}

export interface StarredTrackerItem {
  id: string;
  full_name: string;
  state: "tracking" | "inactive" | "disabled" | "unavailable";
  last_release_tag?: string;
  last_release_published_at?: string;
  last_poll_at?: string;
  first_seen_at: string;
}

export interface StarredTrackerList {
  items: StarredTrackerItem[];
  page: number;
  per_page: number;
  total: number;
}

export const starredReleasesConfigQueryOptions = queryOptions({
  queryKey: ["starred-releases-config"] as const,
  queryFn: () => apiRequest<StarredReleasesConfig>("/api/v1/starred-releases/config"),
  staleTime: 10_000,
});

export async function saveStarredReleasesConfig(body: StarredReleasesConfigInput): Promise<StarredReleasesConfig> {
  return apiRequest<StarredReleasesConfig>("/api/v1/starred-releases/config", {
    method: "PUT",
    body: JSON.stringify(body),
  });
}

export async function syncStarredReleases(): Promise<{ started: boolean }> {
  return apiRequest<{ started: boolean }>("/api/v1/starred-releases/sync", {
    method: "POST",
  });
}

export async function listStarredTrackers(params: {
  page?: number;
  per_page?: number;
  state?: string;
} = {}): Promise<StarredTrackerList> {
  const query = new URLSearchParams();
  if (params.page != null) query.set("page", String(params.page));
  if (params.per_page != null) query.set("per_page", String(params.per_page));
  if (params.state) query.set("state", params.state);
  const qs = query.toString();
  return apiRequest<StarredTrackerList>(`/api/v1/starred-releases/trackers${qs ? `?${qs}` : ""}`);
}

export async function setStarredTrackerState(id: string, state: "disabled" | "tracking"): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>(`/api/v1/starred-releases/trackers/${id}/state`, {
    method: "POST",
    body: JSON.stringify({ state }),
  });
}

// deleteStarredTracker 删除单条追踪记录（仅不可用/停用终态）。删除后若仓库仍被 star，
// 下次 star 同步会重新注册——即「删掉，直到下次同步再拉回来」。
export async function deleteStarredTracker(id: string): Promise<{ ok: boolean; cancelled_outbox?: number }> {
  return apiRequest<{ ok: boolean; cancelled_outbox?: number }>(`/api/v1/starred-releases/trackers/${id}`, {
    method: "DELETE",
  });
}

export interface AIConnectivityTestResult {
  ok: boolean;
  message: string;
  model: string;
  base_url: string;
  latency_ms: number;
}

/** 连通性测试：以当前生效配置（未锁定字段可临时覆盖）发送一次最小对话，返回可达性与耗时。
 *  连通性测试允许等待较长时间（默认 60s），避免应用级 20s 请求超时把慢端点的正常响应误判为失败。 */
export async function testAIConnectivity(body: AIConfigInput, timeoutMs = 60_000): Promise<AIConnectivityTestResult> {
  return apiRequest<AIConnectivityTestResult>("/api/v1/ai/test", {
    method: "POST",
    body: JSON.stringify(body),
    signal: AbortSignal.timeout(timeoutMs),
  });
}

export interface SyncInstallationReposResult {
  installations: number;
  imported_or_updated: number;
  last_error?: string;
}

/** 用 Installation Token 从 GitHub 拉取已授权仓库并写入本地（基线）。 */
export async function syncInstallationRepositories(): Promise<SyncInstallationReposResult> {
  return apiRequest<SyncInstallationReposResult>("/api/v1/github/sync-repositories", {
    method: "POST",
    body: JSON.stringify({}),
  });
}

/** Star 增长趋势序列点（后端 /api/v1/stats/star-trend 返回）。 */
export interface StarTrendPoint {
  date: string;
  total: number;
}

/** Star 增长趋势查询：days 为 7/30/90/0（0 表示全部），跟随查询缓存切换数据。
 * 聚合较重，短 TTL 内重复进入仪表盘直接复用缓存，避免每次都重拉。 */
export function starTrendQueryOptions(days: number) {
  return queryOptions({
    queryKey: ["star-trend", days],
    queryFn: async (): Promise<StarTrendPoint[]> => {
      const data = await apiRequest<{ items: StarTrendPoint[] }>(`/api/v1/stats/star-trend?days=${days}`);
      return data.items ?? [];
    },
    staleTime: 30_000,
  });
}


export function webhookDeliveriesQueryOptions(params: {
  page?: number;
  per_page?: number;
  status?: string;
  event_type?: string;
  repository?: string;
}) {
  const search = new URLSearchParams();
  if (params.page) search.set("page", String(params.page));
  if (params.per_page) search.set("per_page", String(params.per_page));
  if (params.status) search.set("status", params.status);
  if (params.event_type) search.set("event_type", params.event_type);
  if (params.repository) search.set("repository", params.repository);
  const q = search.toString() ? `?${search.toString()}` : "";
  return queryOptions({
    // queryKey 必须用标量而非 params 对象：调用方每次传入内联对象字面量，
    // TanStack Query v5 按 Object.is 比较数组元素，对象引用不同即视为不同 key，
    // 父组件重渲染会产生缓存碎片与重复请求。
    queryKey: [
      "webhook-deliveries",
      params.page,
      params.per_page,
      params.status,
      params.event_type,
      params.repository,
    ] as const,
    queryFn: () => apiRequest<Page<WebhookDeliveryItem>>(`/api/v1/webhook-deliveries${q}`),
    staleTime: 10_000,
  });
}

export function webhookDeliveryDetailQueryOptions(id: string) {
  return queryOptions({
    queryKey: ["webhook-delivery", id] as const,
    queryFn: () => apiRequest<WebhookDeliveryDetail>(`/api/v1/webhook-deliveries/${id}`),
    enabled: !!id,
  });
}

export async function replayWebhookDelivery(id: string): Promise<{ status: string; id: string; delivery_id: string }> {
  return apiRequest(`/api/v1/webhook-deliveries/${id}/replay`, {
    method: "POST",
    body: JSON.stringify({}),
  });
}

export function actionsInsightsQueryOptions(repositoryID = "") {
  const q = repositoryID ? `?repository_id=${encodeURIComponent(repositoryID)}` : "";
  return queryOptions({
    queryKey: ["actions-insights", repositoryID] as const,
    queryFn: () => apiRequest<ActionsInsights>(`/api/v1/stats/actions-insights${q}`),
    staleTime: 30_000,
  });
}

export function repositoryHealthQueryOptions(repositoryID = "") {
  const q = repositoryID ? `?repository_id=${encodeURIComponent(repositoryID)}` : "";
  return queryOptions({
    queryKey: ["repository-health", repositoryID] as const,
    queryFn: () => apiRequest<HealthReport>(`/api/v1/stats/health${q}`),
    staleTime: 30_000,
  });
}

export interface ReviewSuggestion {
  title: string;
  file_path?: string;
  description: string;
  suggested_code?: string;
}

export interface CodeReviewResult {
  summary: string;
  score: number;
  confidence?: number;
  category?: string;
  merge_risk?: string;
  maintainer_verdict?: string;
  maintainer_action?: string;
  maintainer_tip?: string;
  effort_estimate?: string;
  quick_command?: string;
  is_self_pr?: boolean;
  sensitive_assets?: string[];
  security_risks: string[];
  breaking_risks: string[];
  code_smells: string[];
  missing_tests?: string[];
  suggestions?: ReviewSuggestion[];
  reviewed_at: string;
  commented_on_pr: boolean;
  diff_truncated: boolean;
  head_sha?: string;
  review_status?: string;
  skip_reason?: string;
  decision_model?: string;
  decision_policy?: string;
}

export async function fetchWorkItemAIReview(workItemId: string): Promise<CodeReviewResult | null> {
  try {
    return await apiRequest<CodeReviewResult>(`/api/v1/work-items/${encodeURIComponent(workItemId)}/ai-review`);
  } catch (err) {
    // 404 = 该 PR 尚无审查报告（正常空态）；其余错误向上抛，由调用方展示失败提示。
    if ((err as { status?: number } | null)?.status === 404) {
      return null;
    }
    throw err;
  }
}

// 手动触发 AI 审查的排队回执：审查管线异步执行，head_sha 供前端轮询比对结果。
export interface TriggerAIReviewReceipt {
  status: string;
  work_item_id: string;
  head_sha: string;
}

export async function triggerWorkItemAIReview(workItemId: string, forceDeepReview = false): Promise<TriggerAIReviewReceipt> {
  return await apiRequest<TriggerAIReviewReceipt>(`/api/v1/work-items/${encodeURIComponent(workItemId)}/ai-review`, {
    method: "POST",
    body: JSON.stringify(forceDeepReview ? { force_deep_review: true } : {}),
  });
}

export interface IssueTriageResult {
  category: string;
  priority: string;
  summary: string;
  missing_details?: string[];
  suggested_reply: string;
  confidence: number;
  labels?: string[];
  maintainer_action?: string;
  suspected_module?: string;
  is_self_issue?: boolean;
  triaged_at: string;
}

export async function fetchWorkItemAITriage(workItemId: string): Promise<IssueTriageResult | null> {
  try {
    return await apiRequest<IssueTriageResult>(`/api/v1/work-items/${encodeURIComponent(workItemId)}/ai-triage`);
  } catch (err) {
    if ((err as { status?: number } | null)?.status === 404) {
      return null;
    }
    throw err;
  }
}

export interface TriggerAITriageReceipt {
  status: string;
  work_item_id: string;
}

export async function triggerWorkItemAITriage(workItemId: string): Promise<TriggerAITriageReceipt> {
  return await apiRequest<TriggerAITriageReceipt>(`/api/v1/work-items/${encodeURIComponent(workItemId)}/ai-triage`, {
    method: "POST",
    body: JSON.stringify({}),
  });
}

export interface DryRunChannelResult {
  channel_id: string;
  channel_type: string;
  name: string;
  matched: boolean;
  reason?: string;
  parse_mode: string;
}

export interface DryRunResponse {
  event_kind: string;
  action: string;
  repository: string;
  title: string;
  body_text: string;
  html_url: string;
  matched_rules: string[];
  channel_results: DryRunChannelResult[];
  is_muted: boolean;
  mute_reason?: string;
}

export interface DryRunParams {
  event_type: string;
  action?: string;
  repository?: string;
  branch?: string;
  payload_raw?: string;
}

export async function dryRunRules(params: DryRunParams): Promise<DryRunResponse> {
  return apiRequest<DryRunResponse>("/api/v1/rules/dry-run", {
    method: "POST",
    body: JSON.stringify(params),
  });
}

export interface SystemHealthDiagnostics {
  database_ok: boolean;
  database_driver: string;
  goroutines: number;
  memory_alloc_mb: number;
  memory_sys_mb: number;
  uptime_seconds: number;
  status: "ok" | "degraded";
  storage: {
    driver: string;
    file_size_bytes: number;
    wal_size_bytes?: number;
  };
  outbox: {
    pending_count: number;
    delivered_count: number;
    dead_count: number;
  };
  github: {
    configured: boolean;
    rate_limit_limit: number;
    rate_limit_remaining: number;
    status: "ok" | "degraded" | "unconfigured" | "timeout";
    error?: string;
  };
  ai_budget: {
    daily_tokens_used: number;
    daily_token_limit: number;
    daily_calls_used: number;
    daily_call_limit: number;
    is_throttled: boolean;
  };
}

export const systemHealthQueryOptions = queryOptions({
  queryKey: ["system-health"] as const,
  queryFn: () => apiRequest<SystemHealthDiagnostics>("/api/v1/system/health"),
  staleTime: 30_000,
  refetchInterval: 60_000,
});

export interface JevPlaneConfig {
  p50_budget_ms: number;
  p95_budget_ms: number;
  max_concurrency: number;
  cache_ttl_sec: number;
  circuit_fail_count: number;
  circuit_reset_sec: number;
}

export interface JevStatusDTO {
  mode: "disabled" | "shadow" | "active" | string;
  shadow_days: number;
  shadow_started_at?: string | null;
  total_requests: number;
  total_failed: number;
  success_rate: number;
  cache_hits: number;
  cache_hit_rate?: number;
  cache_evictions?: number;
  latency_p50_ms?: number;
  latency_p95_ms?: number;
  circuit_state?: "closed" | "half_open" | "open" | string;
  circuit_transitions?: number;
  would_suppress_count: number;
  would_skip_count: number;
  suppressed_count: number;
  skipped_count: number;
  active_ready: boolean;
  active_gate_detail: string;
}

export interface JevConfigDTO {
  enabled: boolean;
  base_url: string;
  has_api_key: boolean;
  api_key_source: "env" | "db" | "none" | string;
  model: string;
  mode: "shadow" | "active" | string;
  retries: number;
  noise_filter_enabled: boolean;
  routing_enabled: boolean;
  cascade_gate_enabled: boolean;
  chatops_guardrail_enabled: boolean;
  allow_private_state: boolean;
  notification: JevPlaneConfig;
  review: JevPlaneConfig;
  chatops: JevPlaneConfig;
  emergency_advisory_until?: string | null;
  emergency_advisory_reason?: string;
  status?: JevStatusDTO;
}

export interface UpdateJevConfigPayload {
  enabled?: boolean;
  base_url?: string;
  api_key?: string;
  clear_api_key?: boolean;
  model?: string;
  mode?: string;
  retries?: number;
  noise_filter_enabled?: boolean;
  routing_enabled?: boolean;
  cascade_gate_enabled?: boolean;
  chatops_guardrail_enabled?: boolean;
  allow_private_state?: boolean;
  notification?: Partial<JevPlaneConfig>;
  review?: Partial<JevPlaneConfig>;
  chatops?: Partial<JevPlaneConfig>;
  emergency_advisory_until?: string | null;
  emergency_advisory_reason?: string;
}

export async function fetchJevConfig(): Promise<JevConfigDTO> {
  return await apiRequest<JevConfigDTO>("/api/v1/jev/config");
}

export async function updateJevConfig(payload: UpdateJevConfigPayload): Promise<void> {
  await apiRequest("/api/v1/jev/config", {
    method: "PUT",
    body: JSON.stringify(payload),
  });
}

export interface JevTestResult {
  status: string;
  model?: string;
  input_tokens?: number;
  output_tokens?: number;
}

export async function testJevConfig(): Promise<JevTestResult> {
  return await apiRequest<JevTestResult>("/api/v1/jev/test", {
    method: "POST",
    body: JSON.stringify({}),
  });
}

export const jevConfigQueryOptions = queryOptions({
  queryKey: ["system", "jev"] as const,
  queryFn: () => fetchJevConfig(),
  staleTime: 60_000,
  refetchInterval: 60_000,
});

export interface ChatOpsWebActionRequest {
  action: string;
  repo_id: string;
  issue_number?: number;
  run_id?: string;
  payload?: string;
}

export interface ChatOpsWebActionResult {
  status: string;
  message: string;
  action: string;
}

export async function executeChatOpsWebAction(req: ChatOpsWebActionRequest): Promise<ChatOpsWebActionResult> {
  return await apiRequest<ChatOpsWebActionResult>("/api/v1/chatops/web-action", {
    method: "POST",
    body: JSON.stringify(req),
  });
}

export async function fetchGitHubManifest(options?: { forkSyncWrite: boolean; forkSyncWorkflows: boolean }): Promise<Record<string, unknown>> {
  const params = new URLSearchParams();
  if (options?.forkSyncWrite) params.set("fork_sync_write", "true");
  if (options?.forkSyncWrite && options.forkSyncWorkflows) params.set("fork_sync_workflows", "true");
  return apiRequest<Record<string, unknown>>("/api/v1/github/manifest" + (params.size ? "?" + params : ""));
}

export async function exchangeGitHubManifest(code: string): Promise<{ success: boolean; app_id: number; client_id: string }> {
  return await apiRequest<{ success: boolean; app_id: number; client_id: string }>("/api/v1/github/manifest/exchange", {
    method: "POST",
    body: JSON.stringify({ code }),
  });
}
