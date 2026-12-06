import type { SemanticTone } from "../../components/module";
import { formatDuration } from "../../lib/format";
import { computeTaskMetrics, type TaskOverviewMetrics } from "../tasks/display";
import type {
  DashboardStats,
  ForkOverview,
  SyncFreshnessSummary,
  SystemHealthDiagnostics,
  TaskRunSummary,
} from "./api";

export interface DashboardRouteTarget {
  to: string;
  search?: Record<string, string>;
}

/**
 * 统一的指标跳转目标映射：
 * 严格对齐各目标模块 useUrlState 支持的查询参数，保证指标语义与目标列表筛选结果一致。
 */
export const DASHBOARD_METRIC_LINKS = {
  reposActive: { to: "/repos" } as DashboardRouteTarget,
  reposBaseline: { to: "/settings" } as DashboardRouteTarget,
  openIssues: { to: "/issues", search: { status: "open" } } as DashboardRouteTarget,
  openPulls: { to: "/pull-requests", search: { state: "open" } } as DashboardRouteTarget,
  failedActions: { to: "/actions", search: { status: "failure" } } as DashboardRouteTarget,
  openSecurity: { to: "/security", search: { state: "open" } } as DashboardRouteTarget,
  outboxDead: { to: "/notifications/outbox", search: { status: "dead" } } as DashboardRouteTarget,
  outboxAll: { to: "/notifications/outbox" } as DashboardRouteTarget,
  channelsEnabled: { to: "/notifications", search: { status: "enabled" } } as DashboardRouteTarget,
  forkSync: { to: "/fork-sync" } as DashboardRouteTarget,
  tasksAll: { to: "/tasks" } as DashboardRouteTarget,
  tasksRunning: { to: "/tasks", search: { status: "running" } } as DashboardRouteTarget,
  tasksFailed: { to: "/tasks", search: { status: "failed" } } as DashboardRouteTarget,
} as const;

export function buildHref(target: DashboardRouteTarget): string {
  if (!target.search || Object.keys(target.search).length === 0) {
    return target.to;
  }
  const qs = new URLSearchParams(target.search).toString();
  return qs ? `${target.to}?${qs}` : target.to;
}

export interface FreshnessStatusView {
  tone: SemanticTone;
  badgeVariant: "success" | "warning" | "danger";
  label: string;
  badgeText: string;
}

export function resolveFreshnessView(freshness?: SyncFreshnessSummary): FreshnessStatusView | null {
  if (!freshness) return null;
  const { has_sync_error, max_lag_seconds } = freshness;

  if (has_sync_error || max_lag_seconds > 300) {
    return {
      tone: "danger",
      badgeVariant: "danger",
      label: max_lag_seconds > 300 ? `同步滞后 (${formatDuration(max_lag_seconds)})` : "同步异常",
      badgeText: "同步滞后",
    };
  }
  if (max_lag_seconds > 60) {
    return {
      tone: "warning",
      badgeVariant: "warning",
      label: `对账延迟 (${formatDuration(max_lag_seconds)})`,
      badgeText: "对账延迟",
    };
  }
  return {
    tone: "success",
    badgeVariant: "success",
    label: "实时监控中",
    badgeText: "实时正常",
  };
}

export interface NotificationHealthSummary {
  channelsEnabled: number;
  pendingCount: number;
  deliveredCount: number;
  deadCount: number;
  tone: SemanticTone;
  statusLabel: string;
}

export function computeNotificationHealth(
  stats?: DashboardStats,
  health?: SystemHealthDiagnostics,
): NotificationHealthSummary {
  const channelsEnabled = stats?.channels_enabled ?? 0;
  const pendingCount = health?.outbox?.pending_count ?? 0;
  const deliveredCount = health?.outbox?.delivered_count ?? 0;
  const deadCount = stats?.outbox_dead ?? health?.outbox?.dead_count ?? 0;

  if (deadCount > 0) {
    return {
      channelsEnabled,
      pendingCount,
      deliveredCount,
      deadCount,
      tone: "danger",
      statusLabel: `${deadCount} 条死信失败`,
    };
  }
  if (pendingCount > 0) {
    return {
      channelsEnabled,
      pendingCount,
      deliveredCount,
      deadCount,
      tone: "warning",
      statusLabel: `${pendingCount} 条待投递`,
    };
  }
  if (channelsEnabled === 0) {
    return {
      channelsEnabled,
      pendingCount,
      deliveredCount,
      deadCount,
      tone: "neutral",
      statusLabel: "未启用渠道",
    };
  }
  return {
    channelsEnabled,
    pendingCount,
    deliveredCount,
    deadCount,
    tone: "success",
    statusLabel: "投递健康",
  };
}

export interface ForkSyncHealthSummary {
  total: number;
  current: number;
  behindOrDiverged: number;
  pendingPr: number;
  failed: number;
  disabled: number;
  tone: SemanticTone;
  statusLabel: string;
}

export function computeForkSyncHealth(overview?: ForkOverview): ForkSyncHealthSummary {
  const total = overview?.total ?? 0;
  const current = overview?.current ?? 0;
  const behindOrDiverged = (overview?.behind ?? 0) + (overview?.diverged ?? 0);
  const pendingPr = overview?.pending_pr ?? 0;
  const failed = overview?.failed ?? 0;
  const disabled = overview?.disabled ?? 0;

  if (failed > 0) {
    return {
      total,
      current,
      behindOrDiverged,
      pendingPr,
      failed,
      disabled,
      tone: "danger",
      statusLabel: `${failed} 个同步失败`,
    };
  }
  if (pendingPr > 0 || behindOrDiverged > 0) {
    return {
      total,
      current,
      behindOrDiverged,
      pendingPr,
      failed,
      disabled,
      tone: "warning",
      statusLabel: pendingPr > 0 ? `${pendingPr} 个待审 PR` : `${behindOrDiverged} 个待同步`,
    };
  }
  if (total === 0) {
    return {
      total,
      current,
      behindOrDiverged,
      pendingPr,
      failed,
      disabled,
      tone: "neutral",
      statusLabel: "暂无 Fork 仓库",
    };
  }
  return {
    total,
    current,
    behindOrDiverged,
    pendingPr,
    failed,
    disabled,
    tone: "success",
    statusLabel: "全部最新",
  };
}

export function computeDashboardTasksSummary(items: TaskRunSummary[]): TaskOverviewMetrics & {
  tone: SemanticTone;
  statusLabel: string;
} {
  const base = computeTaskMetrics(items);
  if (base.failed > 0) {
    return { ...base, tone: "danger", statusLabel: `${base.failed} 个任务异常` };
  }
  if (base.running > 0) {
    return { ...base, tone: "info", statusLabel: `${base.running} 个运行中` };
  }
  if (base.total === 0) {
    return { ...base, tone: "neutral", statusLabel: "暂无运行记录" };
  }
  return { ...base, tone: "success", statusLabel: "运行正常" };
}
