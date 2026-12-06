import type { SemanticStatusSpec, SemanticTone } from "../../components/module";
import type { Installation, Repository, WorkItem } from "./api";

export type IssueSemanticStatus = "open" | "closed" | "ignored";

export const ISSUE_STATUS_MAP: Record<IssueSemanticStatus, SemanticStatusSpec> = {
  open: { label: "待处理", tone: "info" },
  closed: { label: "已关闭", tone: "neutral" },
  ignored: { label: "已归档", tone: "neutral" },
};

export function resolveIssueSemanticStatus(item: WorkItem): IssueSemanticStatus {
  if (item.ignored) return "ignored";
  if ((item.state || "").toLowerCase() === "closed") return "closed";
  return "open";
}

export type IssuePriority = "P0" | "P1" | "P2" | "P3" | "none";

export interface PrioritySpec {
  label: string;
  shortLabel: string;
  tone: SemanticTone;
}

export const ISSUE_PRIORITY_MAP: Record<Exclude<IssuePriority, "none">, PrioritySpec> = {
  P0: { label: "P0 紧急", shortLabel: "P0", tone: "danger" },
  P1: { label: "P1 高", shortLabel: "P1", tone: "warning" },
  P2: { label: "P2 中", shortLabel: "P2", tone: "info" },
  P3: { label: "P3 低", shortLabel: "P3", tone: "neutral" },
};

const P0_PATTERN = /\b(p0|sev0|s0|blocker|critical|urgent)\b|优先级[:：\s]*p0|紧急/i;
const P1_PATTERN = /\b(p1|sev1|s1|high)\b|优先级[:：\s]*p1|高优先/i;
const P2_PATTERN = /\b(p2|sev2|s2|medium|normal)\b|优先级[:：\s]*p2|中优先/i;
const P3_PATTERN = /\b(p3|sev3|s3|low|minor)\b|优先级[:：\s]*p3|低优先/i;

/**
 * 仅从 Issue 真实标签中提取优先级，不编造不存在的数据。
 */
export function resolveIssuePriority(labels?: string[]): IssuePriority {
  if (!labels || labels.length === 0) return "none";
  for (const raw of labels) {
    const label = raw.trim();
    if (!label) continue;
    if (P0_PATTERN.test(label)) return "P0";
  }
  for (const raw of labels) {
    const label = raw.trim();
    if (!label) continue;
    if (P1_PATTERN.test(label)) return "P1";
  }
  for (const raw of labels) {
    const label = raw.trim();
    if (!label) continue;
    if (P2_PATTERN.test(label)) return "P2";
  }
  for (const raw of labels) {
    const label = raw.trim();
    if (!label) continue;
    if (P3_PATTERN.test(label)) return "P3";
  }
  return "none";
}

export function isHighPriority(priority: IssuePriority): boolean {
  return priority === "P0" || priority === "P1";
}

const MS_PER_DAY = 86_400_000;

/**
 * 计算未关闭 Issue 距离最近一次源更新的停滞天数；已关闭或缺少时间戳返回 null。
 */
export function resolveStaleDays(item: WorkItem, nowMs: number = Date.now()): number | null {
  if ((item.state || "").toLowerCase() === "closed") return null;
  const ts = item.source_updated_at;
  if (!ts) return null;
  const parsed = Date.parse(ts);
  if (Number.isNaN(parsed)) return null;
  const diffMs = Math.max(0, nowMs - parsed);
  return Math.floor(diffMs / MS_PER_DAY);
}

export function resolveStaleTone(days: number | null): SemanticTone {
  if (days === null) return "neutral";
  if (days >= 14) return "danger";
  if (days >= 7) return "warning";
  if (days >= 3) return "info";
  return "neutral";
}

export function formatStaleDays(days: number | null): string {
  if (days === null) return "—";
  if (days < 1) return "< 1 天";
  return `${days} 天`;
}

export interface IssueAccountInfo {
  key: string;
  label: string;
  kindLabel: string;
}

export function resolveIssueAccount(
  item: WorkItem,
  repoById: Map<string, Repository>,
  installationById: Map<string, Installation>,
): IssueAccountInfo {
  const repo = item.repository_id ? repoById.get(item.repository_id) : undefined;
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
    (item.repository_full_name?.includes("/")
      ? item.repository_full_name.split("/")[0]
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
