import { COMMON_STATUS_MAP, type SemanticStatusSpec } from "../../components/module";
import type {
  Installation,
  InstallationCapabilitiesResponse,
  Repository,
  SystemSettings,
} from "./api";

export const REPO_STATUS_MAP: Record<string, SemanticStatusSpec> = {
  ...COMMON_STATUS_MAP,
  active: { label: "正常", tone: "success" },
  healthy: { label: "正常", tone: "success" },
  baseline_sync: { label: "运行中", tone: "info" },
  syncing: { label: "运行中", tone: "info" },
  pending: { label: "待处理", tone: "info" },
  permission_denied: { label: "权限不足", tone: "warning" },
  unauthorized: { label: "未授权", tone: "warning" },
  unavailable: { label: "权限不足", tone: "warning" },
  sync_failed: { label: "同步失败", tone: "danger" },
  disabled: { label: "已停用" },
  archived: { label: "已停用" },
  unchecked: { label: "未检查" },
  no_data: { label: "无数据" },
};

export type RepoSemanticStatusKey =
  | "healthy"
  | "running"
  | "pending"
  | "permission_denied"
  | "unauthorized"
  | "sync_failed"
  | "disabled"
  | "unchecked"
  | "no_data";

export function resolveRepoSemanticStatus(
  repo: Repository,
  installation?: Installation,
): RepoSemanticStatusKey {
  if (repo.is_archived || !repo.monitor_enabled) {
    return "disabled";
  }
  if (installation && (!installation.authorized || installation.suspended === "true")) {
    return "unauthorized";
  }
  if (installation && !installation.monitor_enabled) {
    return "disabled";
  }
  const errCode = (repo.last_sync_error_code ?? "").toLowerCase();
  if (errCode) {
    if (errCode.includes("401") || errCode.includes("unauth")) {
      return "unauthorized";
    }
    if (errCode.includes("403") || errCode.includes("permission") || errCode.includes("forbidden")) {
      return "permission_denied";
    }
    return "sync_failed";
  }
  switch (repo.sync_status) {
    case "baseline_sync":
    case "syncing":
      return "running";
    case "pending":
      return "pending";
    case "unavailable":
      return "permission_denied";
    case "active":
      return repo.last_synced_at ? "healthy" : "unchecked";
    default:
      return repo.last_synced_at ? "healthy" : "unchecked";
  }
}

export interface CapabilityBadgeState {
  key: "issues" | "pull_requests" | "actions" | "security" | "fork_sync" | "ai_review";
  label: string;
  shortLabel: string;
  state: "enabled" | "disabled" | "blocked";
  reason?: string;
}

export function resolveRepoCapabilities(
  repo: Repository,
  globalSettings?: SystemSettings,
  installation?: Installation,
  installationCaps?: InstallationCapabilitiesResponse,
): CapabilityBadgeState[] {
  const capByModule = new Map(
    (installationCaps?.items ?? []).map((item) => [item.module, item]),
  );

  const monitorGateOpen =
    !repo.is_archived &&
    repo.monitor_enabled &&
    (!installation || (installation.authorized && installation.suspended !== "true" && installation.monitor_enabled));

  const resolveMonitorModule = (
    key: "issues" | "pull_requests" | "actions" | "security",
    label: string,
    shortLabel: string,
    globalFlag: boolean,
    repoFlag: boolean,
  ): CapabilityBadgeState => {
    if (!globalFlag) {
      return { key, label, shortLabel, state: "blocked", reason: "全局功能已关闭" };
    }
    const accCap = capByModule.get(key);
    if (accCap && !accCap.allowed) {
      return {
        key,
        label,
        shortLabel,
        state: "blocked",
        reason: accCap.authorized ? "所属账户已停用此模块" : "所属账户未获得值守授权",
      };
    }
    if (!monitorGateOpen) {
      return {
        key,
        label,
        shortLabel,
        state: "disabled",
        reason: repo.is_archived ? "仓库已归档" : "仓库监控或账户值守未开启",
      };
    }
    return {
      key,
      label,
      shortLabel,
      state: repoFlag ? "enabled" : "disabled",
      reason: repoFlag ? "已启用" : "仓库级已关闭",
    };
  };

  const forkCap = capByModule.get("fork_sync");
  const forkState: CapabilityBadgeState = (() => {
    if (repo.type === "external_public") {
      return { key: "fork_sync", label: "Fork Sync", shortLabel: "Fork", state: "disabled", reason: "外部公开仓不适用" };
    }
    if (forkCap) {
      return {
        key: "fork_sync",
        label: "Fork Sync",
        shortLabel: "Fork",
        state: forkCap.allowed ? "enabled" : "disabled",
        reason: forkCap.allowed ? "账户已启用 Fork Sync" : "账户未启用 Fork Sync",
      };
    }
    if (installation) {
      return {
        key: "fork_sync",
        label: "Fork Sync",
        shortLabel: "Fork",
        state: installation.fork_sync_enabled ? "enabled" : "disabled",
        reason: installation.fork_sync_enabled ? "账户已启用 Fork Sync" : "账户未启用 Fork Sync",
      };
    }
    return { key: "fork_sync", label: "Fork Sync", shortLabel: "Fork", state: "disabled", reason: "未关联 Installation" };
  })();

  const aiCap = capByModule.get("ai_review");
  const settingsRecord = globalSettings as Record<string, unknown> | undefined;
  const aiGlobalOn =
    settingsRecord?.["ai.enabled"] !== false && settingsRecord?.["ai.pr_review.enabled"] !== false;
  const aiState: CapabilityBadgeState = (() => {
    if (!aiGlobalOn) {
      return { key: "ai_review", label: "AI Review", shortLabel: "AI", state: "blocked", reason: "全局 AI Review 未开启" };
    }
    if (aiCap && !aiCap.allowed) {
      return { key: "ai_review", label: "AI Review", shortLabel: "AI", state: "blocked", reason: aiCap.authorized ? "所属账户已停用 AI Review" : "所属账户未获得值守授权" };
    }
    if (!monitorGateOpen || !repo.pr_enabled) {
      return { key: "ai_review", label: "AI Review", shortLabel: "AI", state: "disabled", reason: "需开启仓库监控与 PR 能力" };
    }
    return { key: "ai_review", label: "AI Review", shortLabel: "AI", state: "enabled", reason: "按需可用" };
  })();

  return [
    resolveMonitorModule("issues", "Issues", "Issues", globalSettings?.["feature.issues"] !== false, repo.issues_enabled),
    resolveMonitorModule("pull_requests", "Pull Requests", "PR", globalSettings?.["feature.pull_requests"] !== false, repo.pr_enabled),
    resolveMonitorModule("actions", "Actions", "Actions", globalSettings?.["feature.actions"] !== false, repo.actions_enabled),
    resolveMonitorModule("security", "Security", "安全", globalSettings?.["feature.security_alerts"] !== false, repo.alerts_enabled),
    forkState,
    aiState,
  ];
}
