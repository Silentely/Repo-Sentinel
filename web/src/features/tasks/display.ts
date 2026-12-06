import type { SemanticStatusSpec } from "../../components/module";
import type { TaskDrilldown, TaskModule, TaskOverview, TaskRunSummary } from "./api";

export const TASK_MODULE_OPTIONS: ReadonlyArray<{ value: TaskModule; label: string }> = [
  { value: "fork_sync", label: "上游同步" },
  { value: "reconcile", label: "仓库对账" },
  { value: "external_poll", label: "外部仓库轮询" },
  { value: "starred_poll", label: "Star 列表同步" },
  { value: "release_poll", label: "Release 轮询" },
  { value: "notification_delivery", label: "通知投递" },
];

export const TASK_MODULE_LABELS: Record<string, string> = {
  fork_sync: "上游同步",
  reconcile: "仓库对账",
  external_poll: "外部仓库轮询",
  starred_poll: "Star 列表同步",
  release_poll: "Release 轮询",
  notification_delivery: "通知投递",
};

export const TASK_STATUS_MAP: Record<string, SemanticStatusSpec> = {
  never_run: { label: "未运行", tone: "neutral" },
  queued: { label: "排队中", tone: "info" },
  running: { label: "运行中", tone: "info" },
  succeeded: { label: "成功", tone: "success" },
  partial_failed: { label: "部分失败", tone: "warning" },
  failed: { label: "失败", tone: "danger" },
  cancelled: { label: "已取消", tone: "neutral" },
  interrupted: { label: "已中断", tone: "warning" },
  skipped: { label: "已跳过", tone: "neutral" },
};

export const TASK_TRIGGER_LABELS: Record<string, string> = {
  scheduled: "定时调度",
  manual: "手动触发",
  retry: "失败重试",
  outbox: "队列投递",
  webhook: "Webhook",
};

export type TaskTimeRange = "" | "24h" | "7d" | "30d";

export const ACTIVE_STATUS_FILTER = "running,queued";
export const FAILED_STATUS_FILTER = "failed,partial_failed,interrupted";
export const SUCCEEDED_STATUS_FILTER = "succeeded";

export function taskModuleLabel(module: string): string {
  return TASK_MODULE_LABELS[module] ?? module;
}

export function taskTriggerLabel(trigger?: string): string {
  if (!trigger) return "—";
  return TASK_TRIGGER_LABELS[trigger] ?? trigger;
}

export function taskRowKey(task: TaskRunSummary, index: number): string {
  return task.run_id ? `${task.module}:${task.run_id}` : `${task.module}:summary:${index}`;
}

export function formatDurationMs(ms?: number): string {
  if (ms === undefined || ms === null || !Number.isFinite(ms) || ms < 0) {
    return "—";
  }
  if (ms < 1000) {
    return `${Math.round(ms)} ms`;
  }
  const totalSeconds = ms / 1000;
  if (totalSeconds < 60) {
    return `${totalSeconds.toFixed(totalSeconds < 10 ? 1 : 0)}s`;
  }
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = Math.round(totalSeconds % 60);
  if (minutes < 60) {
    return seconds > 0 ? `${minutes}m ${seconds}s` : `${minutes}m`;
  }
  const hours = Math.floor(minutes / 60);
  const remMinutes = minutes % 60;
  return remMinutes > 0 ? `${hours}h ${remMinutes}m` : `${hours}h`;
}

export function canCancelTask(task: TaskRunSummary): boolean {
  return (
    Boolean(task.capabilities?.cancel) &&
    task.module === "fork_sync" &&
    Boolean(task.run_id) &&
    (task.status === "running" || task.status === "queued")
  );
}

export function canRetryTask(task: TaskRunSummary): boolean {
  return (
    Boolean(task.capabilities?.retry) &&
    task.module === "fork_sync" &&
    Boolean(task.run_id) &&
    (task.status === "failed" ||
      task.status === "partial_failed" ||
      task.status === "cancelled" ||
      task.status === "interrupted")
  );
}

export function hasTaskError(task: TaskRunSummary): boolean {
  return Boolean(task.error_code || task.error_message || (task.failed ?? 0) > 0);
}

export interface ResolvedDrilldown {
  to: string;
  search?: Record<string, string>;
  label: string;
}

export function resolveDrilldownTarget(drilldown: TaskDrilldown): ResolvedDrilldown {
  const path = drilldown.path || "/";
  if (path === "/repositories" || path === "/repos") {
    return { to: "/repos", label: "前往仓库管理" };
  }
  if (path === "/notifications/outbox" || (path === "/notifications" && drilldown.tab === "outbox")) {
    return { to: "/notifications/outbox", label: "前往投递记录" };
  }
  if (path === "/fork-sync") {
    const search: Record<string, string> = {};
    if (drilldown.tab === "runs") search.tab = "history";
    if (drilldown.run_id) search.run_id = drilldown.run_id;
    return {
      to: "/fork-sync",
      search: Object.keys(search).length > 0 ? search : undefined,
      label: "前往上游同步",
    };
  }
  if (path === "/starred-releases") {
    return { to: "/starred-releases", label: "前往 Star Release" };
  }
  return { to: path, label: `前往 ${taskModuleLabel(drilldown.module)}` };
}

export interface TaskOverviewMetrics {
  total: number;
  running: number;
  failed: number;
  succeeded: number;
  neverRun: number;
  latestSucceededAt?: string;
}

export function computeTaskMetrics(items: TaskRunSummary[], overview?: TaskOverview): TaskOverviewMetrics {
  if (overview) {
    return {
      total: overview.total,
      running: overview.running,
      failed: overview.failed,
      succeeded: overview.succeeded,
      neverRun: overview.never_run,
      latestSucceededAt: overview.latest_succeeded_at,
    };
  }

  let running = 0;
  let failed = 0;
  let succeeded = 0;
  let neverRun = 0;
  let latestSucceededAt: string | undefined;

  for (const item of items) {
    switch (item.status) {
      case "running":
      case "queued":
        running += 1;
        break;
      case "failed":
      case "partial_failed":
      case "interrupted":
        failed += 1;
        break;
      case "succeeded": {
        succeeded += 1;
        const ts = item.finished_at ?? item.started_at;
        if (ts && (!latestSucceededAt || ts > latestSucceededAt)) {
          latestSucceededAt = ts;
        }
        break;
      }
      case "never_run":
        neverRun += 1;
        break;
      default:
        break;
    }
  }

  return {
    total: items.length,
    running,
    failed,
    succeeded,
    neverRun,
    latestSucceededAt,
  };
}

export function resolveTimeRangeFromIso(range: TaskTimeRange, nowMs: number): string | undefined {
  if (!range) return undefined;
  const hours = range === "24h" ? 24 : range === "7d" ? 24 * 7 : 24 * 30;
  return new Date(nowMs - hours * 3600 * 1000).toISOString();
}
