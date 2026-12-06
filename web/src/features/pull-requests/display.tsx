import type { SemanticStatusSpec } from "../../components/module";
import type { WorkItem } from "../monitor/work-item-helpers";

export type PRStateKey = "open" | "draft" | "merged" | "closed";
export type PRReviewKey = "approved" | "changes_requested" | "pending" | "unchecked";
export type PRCheckKey = "passed" | "failed" | "pending" | "unchecked";
export type MergeReadinessKey = "ready" | "blocked" | "pending" | "draft" | "merged" | "closed" | "unchecked";

export const PR_STATE_MAP: Record<PRStateKey, SemanticStatusSpec> = {
  open: { label: "未关闭", tone: "success" },
  draft: { label: "草稿", tone: "neutral" },
  merged: { label: "已合并", tone: "info" },
  closed: { label: "已关闭", tone: "neutral" },
};

export const PR_REVIEW_MAP: Record<PRReviewKey, SemanticStatusSpec> = {
  approved: { label: "已通过", tone: "success" },
  changes_requested: { label: "需修改", tone: "danger" },
  pending: { label: "待审核", tone: "warning" },
  unchecked: { label: "未审核", tone: "neutral" },
};

export const PR_CHECK_MAP: Record<PRCheckKey, SemanticStatusSpec> = {
  passed: { label: "通过", tone: "success" },
  failed: { label: "失败", tone: "danger" },
  pending: { label: "运行中", tone: "warning" },
  unchecked: { label: "未检查", tone: "neutral" },
};

export const PR_MERGE_READINESS_MAP: Record<MergeReadinessKey, SemanticStatusSpec> = {
  ready: { label: "可合入", tone: "success" },
  blocked: { label: "受阻", tone: "danger" },
  pending: { label: "等待中", tone: "warning" },
  draft: { label: "草稿", tone: "neutral" },
  merged: { label: "已合并", tone: "info" },
  closed: { label: "已关闭", tone: "neutral" },
  unchecked: { label: "待评估", tone: "neutral" },
};

export function resolvePRStateKey(item: WorkItem): PRStateKey {
  if (item.merged) return "merged";
  if (item.state === "closed") return "closed";
  if (item.draft) return "draft";
  return "open";
}

export function resolvePRReviewKey(item: WorkItem): PRReviewKey {
  const decision = (item.review_decision || "").toLowerCase();
  if (decision === "approved") return "approved";
  if (decision === "changes_requested") return "changes_requested";
  if (decision === "pending" || decision === "review_required") return "pending";
  if (item.reviewers && item.reviewers.length > 0) return "pending";
  return "unchecked";
}

export function resolvePRCheckKey(item: WorkItem): PRCheckKey {
  const status = (item.check_status || "").toLowerCase();
  if (status === "success" || status === "passed") return "passed";
  if (status === "failure" || status === "failed" || status === "error") return "failed";
  if (status === "pending" || status === "in_progress" || status === "queued") return "pending";
  if (item.checks_total && item.checks_total > 0) {
    if ((item.checks_passed ?? 0) >= item.checks_total) return "passed";
    return "pending";
  }
  return "unchecked";
}

export interface MergeReadinessInfo {
  key: MergeReadinessKey;
  reason: string;
}

export function resolveMergeReadiness(item: WorkItem): MergeReadinessInfo {
  if (item.merged) {
    return { key: "merged", reason: "该 PR 已合入目标分支" };
  }
  if (item.state === "closed") {
    return { key: "closed", reason: "该 PR 已关闭" };
  }
  if (item.draft) {
    return { key: "draft", reason: "草稿状态，标记 Ready 前不可合入" };
  }

  const review = resolvePRReviewKey(item);
  const check = resolvePRCheckKey(item);

  const blockReasons: string[] = [];
  if (review === "changes_requested") blockReasons.push("审核要求修改");
  if (check === "failed") {
    const failedCount =
      item.checks_total && item.checks_total > 0
        ? Math.max(1, item.checks_total - (item.checks_passed ?? 0))
        : 0;
    blockReasons.push(failedCount > 0 ? `${failedCount} 项检查未通过` : "CI 检查未通过");
  }
  if (blockReasons.length > 0) {
    return { key: "blocked", reason: blockReasons.join(" · ") };
  }

  if (review === "approved" && (check === "passed" || check === "unchecked")) {
    return {
      key: "ready",
      reason: check === "passed" ? "审核与检查均已通过" : "审核已通过（无必需检查）",
    };
  }

  const pendingReasons: string[] = [];
  if (review === "pending") pendingReasons.push("等待审核");
  if (check === "pending") pendingReasons.push("检查运行中");
  if (pendingReasons.length > 0) {
    return { key: "pending", reason: pendingReasons.join(" · ") };
  }

  if (check === "passed" && review === "unchecked") {
    return { key: "pending", reason: "检查已通过，尚未获得审核" };
  }

  return { key: "unchecked", reason: "暂无审核与检查结论" };
}

export function formatChecksSummary(item: WorkItem): string {
  if (item.checks_total && item.checks_total > 0) {
    return `${item.checks_passed ?? 0}/${item.checks_total}`;
  }
  return "无数据";
}

export function extractAccountFromRepoName(fullName?: string): string {
  if (!fullName) return "";
  const idx = fullName.indexOf("/");
  return idx > 0 ? fullName.slice(0, idx) : fullName;
}
