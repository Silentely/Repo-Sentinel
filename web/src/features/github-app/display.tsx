import { COMMON_STATUS_MAP, type SemanticStatusSpec } from "../../components/module";
import type { Installation, InstallationCapabilityItem } from "./api";

export const INSTALLATION_STATUS_MAP: Record<string, SemanticStatusSpec> = {
  ...COMMON_STATUS_MAP,
  active: { label: "正常", tone: "success" },
  pending: { label: "待授权", tone: "info" },
  revoked: { label: "已撤权", tone: "danger" },
  suspended: { label: "已挂起", tone: "warning" },
  reinstall: { label: "待重装", tone: "warning" },
  unavailable: { label: "已撤权", tone: "danger" },
};

export type InstallationSemanticStatusKey =
  | "active"
  | "pending"
  | "revoked"
  | "suspended"
  | "reinstall";

export function resolveInstallationStatus(inst: Installation): InstallationSemanticStatusKey {
  const raw = (inst.authorization_status ?? "").toLowerCase();
  if (raw === "suspended" || inst.suspended === "true") {
    return "suspended";
  }
  if (raw === "reinstall") {
    return "reinstall";
  }
  if (raw === "revoked" || raw === "unavailable" || (!inst.authorized && !inst.current_authorization)) {
    return "revoked";
  }
  if (!inst.authorized && inst.current_authorization) {
    return "pending";
  }
  return "active";
}

export function isOrganizationAccount(accountType?: string): boolean {
  return (accountType ?? "").toLowerCase() === "organization";
}

export function accountTypeLabel(accountType?: string): string {
  if (isOrganizationAccount(accountType)) return "组织";
  if ((accountType ?? "").toLowerCase() === "user") return "个人";
  return accountType || "账户";
}

export interface CapabilityModuleMeta {
  key: "issues" | "pull_requests" | "actions" | "security" | "fork_sync" | "ai_review";
  label: string;
  shortLabel: string;
  description: string;
  gate: "monitor" | "fork_sync";
}

export const CAPABILITY_MODULES: CapabilityModuleMeta[] = [
  {
    key: "issues",
    label: "Issues 值守",
    shortLabel: "Issues",
    description: "Issue 分诊、标签同步与状态追踪",
    gate: "monitor",
  },
  {
    key: "pull_requests",
    label: "Pull Requests",
    shortLabel: "PR",
    description: "PR 审查状态、Checks 与合并就绪度",
    gate: "monitor",
  },
  {
    key: "actions",
    label: "Actions",
    shortLabel: "Actions",
    description: "工作流运行监控与失败告警",
    gate: "monitor",
  },
  {
    key: "security",
    label: "Security",
    shortLabel: "安全",
    description: "Dependabot、Code / Secret Scanning 告警",
    gate: "monitor",
  },
  {
    key: "fork_sync",
    label: "Fork Sync",
    shortLabel: "Fork",
    description: "上游仓库分支同步与 PR 追踪",
    gate: "fork_sync",
  },
  {
    key: "ai_review",
    label: "AI Review",
    shortLabel: "AI",
    description: "AI 自动代码审查与摘要",
    gate: "monitor",
  },
];

export interface CapabilityDisplayState {
  key: CapabilityModuleMeta["key"];
  label: string;
  shortLabel: string;
  state: "enabled" | "disabled" | "blocked";
  reason?: string;
}

export function resolveCapabilityMatrix(
  inst: Installation,
  items?: InstallationCapabilityItem[],
): CapabilityDisplayState[] {
  const byModule = new Map((items ?? []).map((item) => [item.module, item]));
  const status = resolveInstallationStatus(inst);

  return CAPABILITY_MODULES.map((meta) => {
    if (status !== "active") {
      return {
        key: meta.key,
        label: meta.label,
        shortLabel: meta.shortLabel,
        state: "blocked",
        reason: `Installation 当前${INSTALLATION_STATUS_MAP[status]?.label ?? "未授权"}`,
      };
    }

    const upperOpen = meta.gate === "fork_sync" ? inst.fork_sync_enabled : inst.monitor_enabled;
    const cap = byModule.get(meta.key);

    if (!upperOpen) {
      return {
        key: meta.key,
        label: meta.label,
        shortLabel: meta.shortLabel,
        state: "blocked",
        reason: meta.gate === "fork_sync" ? "上层 Fork Sync 作用域已关闭" : "上层仓库值守作用域已关闭",
      };
    }

    if (cap) {
      if (cap.blocked_reason) {
        return {
          key: meta.key,
          label: meta.label,
          shortLabel: meta.shortLabel,
          state: "blocked",
          reason: cap.blocked_reason,
        };
      }
      return {
        key: meta.key,
        label: meta.label,
        shortLabel: meta.shortLabel,
        state: cap.enabled ? "enabled" : "disabled",
        reason: cap.enabled ? "已启用" : "已在账户级停用",
      };
    }

    return {
      key: meta.key,
      label: meta.label,
      shortLabel: meta.shortLabel,
      state: "enabled",
      reason: "继承上层作用域",
    };
  });
}

export function installationStatusHint(status: InstallationSemanticStatusKey): string | null {
  switch (status) {
    case "suspended":
      return "该 Installation 已在 GitHub 被挂起，所有自动与手动同步操作均已门控暂停。";
    case "revoked":
      return "该 Installation 已撤权或卸载，不再具备 GitHub API 访问权限；如需清理历史值守数据请使用下方治理工具。";
    case "reinstall":
      return "该组织已重新安装 GitHub App，请确认作用域与授权仓库后再开启普通值守。";
    case "pending":
      return "等待 GitHub 完成授权确认，请前往 GitHub 安装管理页核对权限。";
    default:
      return null;
  }
}
