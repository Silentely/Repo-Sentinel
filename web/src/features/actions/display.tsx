import type { SemanticStatusSpec, SemanticTone } from "../../components/module";
import type { Installation, Repository, WorkflowRun } from "./api";

export type ActionSemanticStatus =
  | "success"
  | "failure"
  | "in_progress"
  | "queued"
  | "cancelled"
  | "skipped"
  | "ignored"
  | "unknown";

export const ACTION_STATUS_MAP: Record<ActionSemanticStatus, SemanticStatusSpec> = {
  success: { label: "成功", tone: "success" },
  failure: { label: "失败", tone: "danger" },
  in_progress: { label: "运行中", tone: "info" },
  queued: { label: "排队中", tone: "info" },
  cancelled: { label: "已取消", tone: "neutral" },
  skipped: { label: "已跳过", tone: "neutral" },
  ignored: { label: "已忽略", tone: "neutral" },
  unknown: { label: "未检查", tone: "neutral" },
};

const FAILURE_CONCLUSIONS = new Set([
  "failure",
  "timed_out",
  "action_required",
  "startup_failure",
]);

export function isFailureConclusion(conclusion?: string | null): boolean {
  if (!conclusion) return false;
  return FAILURE_CONCLUSIONS.has(conclusion.toLowerCase());
}

export function resolveActionSemanticStatus(run: WorkflowRun): ActionSemanticStatus {
  if (run.ignored) return "ignored";
  const conclusion = (run.conclusion ?? "").trim().toLowerCase();
  const status = (run.status ?? "").trim().toLowerCase();

  if (conclusion === "success") return "success";
  if (isFailureConclusion(conclusion)) return "failure";
  if (conclusion === "cancelled") return "cancelled";
  if (conclusion === "skipped" || conclusion === "neutral" || conclusion === "stale") {
    return "skipped";
  }

  if (status === "in_progress" || status === "running") return "in_progress";
  if (status === "queued" || status === "waiting" || status === "pending" || status === "requested") {
    return "queued";
  }
  return "unknown";
}

/**
 * 仅在同时具备 run_started_at 与 run_completed_at 时返回真实执行耗时（秒），否则返回 null。
 */
export function resolveRunDurationSeconds(run: WorkflowRun): number | null {
  if (!run.run_started_at || !run.run_completed_at) return null;
  const start = Date.parse(run.run_started_at);
  const end = Date.parse(run.run_completed_at);
  if (Number.isNaN(start) || Number.isNaN(end) || end < start) return null;
  return Math.round((end - start) / 1000);
}

export function formatDurationSeconds(seconds: number | null | undefined): string {
  if (seconds === null || seconds === undefined || !Number.isFinite(seconds) || seconds < 0) {
    return "无数据";
  }
  const rounded = Math.round(seconds);
  if (rounded < 60) return `${rounded}s`;
  const mins = Math.floor(rounded / 60);
  const secs = rounded % 60;
  if (mins < 60) return secs > 0 ? `${mins}m ${secs}s` : `${mins}m`;
  const hours = Math.floor(mins / 60);
  const remMins = mins % 60;
  return remMins > 0 ? `${hours}h ${remMins}m` : `${hours}h`;
}

export interface FailureAttribution {
  category: string;
  label: string;
  description: string;
  canRetry: boolean;
  tone: SemanticTone;
}

/**
 * 严格基于真实 conclusion 字段归因，与后端 githubx.ClassifyCIFailure 语义一致，不编造日志内容。
 */
export function resolveFailureAttribution(run: WorkflowRun): FailureAttribution | null {
  const conclusion = (run.conclusion ?? "").trim().toLowerCase();
  if (!isFailureConclusion(conclusion)) return null;

  switch (conclusion) {
    case "timed_out":
      return {
        category: "timeout",
        label: "执行超时",
        description: "工作流运行超过 GitHub Actions 设定的超时上限，可检查慢任务或重试。",
        canRetry: true,
        tone: "warning",
      };
    case "action_required":
      return {
        category: "permission",
        label: "需人工确认",
        description: "工作流等待环境审批或权限确认后才能继续执行。",
        canRetry: false,
        tone: "warning",
      };
    case "startup_failure":
      return {
        category: "config",
        label: "启动配置失败",
        description: "Workflow YAML 语法或触发配置异常，导致任务未能正常启动。",
        canRetry: false,
        tone: "danger",
      };
    default:
      return {
        category: "build_test",
        label: "构建或测试失败",
        description: "步骤执行返回非零退出码，请前往 GitHub Actions 查看具体 Job 日志。",
        canRetry: true,
        tone: "danger",
      };
  }
}

export function resolveRetryLabel(run: WorkflowRun): string {
  if (!run.run_attempt || run.run_attempt <= 0) return "未记录";
  if (run.run_attempt === 1) return "首次运行";
  return `第 ${run.run_attempt} 次 (重试 ${run.run_attempt - 1} 次)`;
}

export interface ActionAccountInfo {
  key: string;
  label: string;
  kindLabel: string;
}

export function resolveActionAccount(
  run: WorkflowRun,
  repoById: Map<string, Repository>,
  installationById: Map<string, Installation>,
): ActionAccountInfo {
  const repo = run.repository_id ? repoById.get(run.repository_id) : undefined;
  if (repo?.type === "external_public") {
    return {
      key: "external",
      label: repo.owner || "外部公开仓",
      kindLabel: "外部公开仓",
    };
  }
  if (repo?.installation_id) {
    const inst = installationById.get(repo.installation_id);
    if (inst) {
      return {
        key: `inst:${inst.installation_id}`,
        label: inst.account_login,
        kindLabel: inst.account_type === "Organization" ? "组织" : "个人",
      };
    }
  }
  const owner =
    repo?.owner ||
    (run.repository_full_name?.includes("/")
      ? run.repository_full_name.split("/")[0]
      : "");
  if (owner) {
    return {
      key: `owner:${owner}`,
      label: owner,
      kindLabel: "仓库账户",
    };
  }
  return {
    key: "unknown",
    label: "未知账户",
    kindLabel: "—",
  };
}

export type TimeRangeFilter = "" | "24h" | "7d" | "30d";

const RANGE_MS_MAP: Record<Exclude<TimeRangeFilter, "">, number> = {
  "24h": 24 * 3600 * 1000,
  "7d": 7 * 24 * 3600 * 1000,
  "30d": 30 * 24 * 3600 * 1000,
};

export function isWithinTimeRange(
  run: WorkflowRun,
  range: TimeRangeFilter,
  nowMs: number,
): boolean {
  if (!range) return true;
  const ts = run.run_started_at || run.run_completed_at;
  if (!ts) return false;
  const parsed = Date.parse(ts);
  if (Number.isNaN(parsed)) return false;
  return nowMs - parsed <= RANGE_MS_MAP[range];
}

export interface ActionsMetricsSummary {
  total: number;
  failed: number;
  success: number;
  inProgress: number;
  cancelled: number;
  ignored: number;
  evaluated: number;
  successRate: number | null;
  avgDurationSeconds: number | null;
  p95DurationSeconds: number | null;
  durationSampleCount: number;
  retryRuns: number;
}

/**
 * 基于与表格完全相同的 scopedRuns 计算总览指标，保证指标点击与列表结果 100% 一致。
 */
export function computeActionsMetrics(runs: WorkflowRun[]): ActionsMetricsSummary {
  let total = 0;
  let failed = 0;
  let success = 0;
  let inProgress = 0;
  let cancelled = 0;
  let ignored = 0;
  let retryRuns = 0;
  const durations: number[] = [];

  for (const run of runs) {
    const st = resolveActionSemanticStatus(run);
    if (st === "ignored") {
      ignored++;
      continue;
    }
    total++;
    if (st === "failure") failed++;
    else if (st === "success") success++;
    else if (st === "in_progress" || st === "queued") inProgress++;
    else if (st === "cancelled") cancelled++;

    if (run.run_attempt && run.run_attempt > 1) {
      retryRuns++;
    }
    const dur = resolveRunDurationSeconds(run);
    if (dur !== null) {
      durations.push(dur);
    }
  }

  const evaluated = success + failed;
  const successRate =
    evaluated > 0 ? Math.round((success / evaluated) * 1000) / 10 : null;

  let avgDurationSeconds: number | null = null;
  let p95DurationSeconds: number | null = null;
  if (durations.length > 0) {
    durations.sort((a, b) => a - b);
    const sum = durations.reduce((acc, v) => acc + v, 0);
    avgDurationSeconds = Math.round((sum / durations.length) * 10) / 10;
    const p95Idx = Math.min(durations.length - 1, Math.floor(durations.length * 0.95));
    p95DurationSeconds = Math.round((durations[p95Idx] ?? 0) * 10) / 10;
  }

  return {
    total,
    failed,
    success,
    inProgress,
    cancelled,
    ignored,
    evaluated,
    successRate,
    avgDurationSeconds,
    p95DurationSeconds,
    durationSampleCount: durations.length,
    retryRuns,
  };
}
