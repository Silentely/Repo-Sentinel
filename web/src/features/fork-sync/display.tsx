import { ErrorAlert } from "../../components/error-alert";
import { toApiError } from "../../lib/api/errors";

export const strategies = {
  disabled: "停用",
  monitor: "仅监控",
  direct: "直接同步",
  pr: "通过 PR",
};

export const modes = { check: "检查", sync: "同步", dry_run: "预演" };
export const activeStatuses = ["queued", "pending", "running", "cancelling", "cancel_requested"];

const statuses: Record<string, [string, string?]> = {
  unchecked: ["未检查"], discovered: ["未检查"], unknown: ["尚无状态"], current: ["已是最新", "success"],
  already_current: ["已是最新", "success"], synced: ["已同步", "success"], succeeded: ["成功", "success"],
  completed: ["已完成", "success"], success: ["成功", "success"],
  behind: ["落后", "warning"], ahead: ["含独立提交", "info"], diverged: ["已分歧", "warning"],
  conflict: ["冲突", "warning"], pending_pr: ["待审核 PR", "info"], permission_denied: ["权限不足", "warning"],
  failed: ["失败", "danger"], sync_failed: ["同步失败", "danger"], upstream_unavailable: ["上游不可访问", "danger"], partial: ["部分成功", "warning"], partial_success: ["部分成功", "warning"],
  interrupted: ["已中断", "warning"], cancelled: ["已取消"], canceled: ["已取消"],
  skipped: ["已跳过"], archived: ["已归档"], disabled: ["GitHub 已停用", "warning"], github_disabled: ["GitHub 已停用", "warning"], user_disabled: ["已停用"],
  unauthorized: ["已取消授权", "warning"], installation_scope_disabled: ["Installation 未启用上游同步", "warning"],
  queued: ["排队中", "info"], pending: ["排队中", "info"], running: ["运行中", "info"],
  cancelling: ["正在取消", "warning"], cancel_requested: ["正在取消", "warning"],
  dry_run: ["已预演", "info"], would_open_pr: ["预演：将创建同步 PR", "info"],
  would_fast_forward: ["预演：将快进", "info"], would_merge_upstream: ["预演：将合并上游", "info"], timed_out: ["已超时", "danger"], checked: ["已检查", "success"],
};

export function Status({ value }: { value: string }) {
  const [label, tone] = statuses[value] ?? [value || "未检查"];
  return <span className="fork-status" data-tone={tone}>{label}</span>;
}

export function Failure({ error }: { error: unknown }) {
  const apiError = toApiError(error);
  return <ErrorAlert title={apiError.status === 403 ? "权限不足" : "操作失败"} message={apiError.message} errorCode={apiError.errorCode} />;
}

export function dateLabel(value?: string) {
  if (!value || value.startsWith("0001-")) return "—";
  const date = new Date(value);
  return Number.isNaN(date.valueOf()) ? "—" : date.toLocaleString("zh-CN", { hour12: false });
}

export function elapsed(start?: string, end?: string) {
  if (!start || !end || start.startsWith("0001-") || end.startsWith("0001-")) return null;
  const seconds = (new Date(end).valueOf() - new Date(start).valueOf()) / 1_000;
  return Number.isFinite(seconds) && seconds >= 0 ? seconds : null;
}

export function PullLink({ url, number }: { url?: string; number?: number }) {
  if (!url) return null;
  try {
    const target = new URL(url);
    if (target.protocol !== "https:" || target.hostname !== "github.com" || target.username || target.password || target.port) return null;
  } catch {
    return null;
  }
  return <a href={url} target="_blank" rel="noreferrer">{number ? `PR #${number}` : "查看 PR"}</a>;
}

export function Pagination({ page, total, size, setPage }: { page: number; total: number; size: number; setPage: (page: number) => void }) {
  const max = Math.max(1, Math.ceil(total / size));
  return (
    <nav className="fork-pagination" aria-label="分页">
      <span>共 {total} 条 · 第 {page} / {max} 页</span>
      <button type="button" className="quiet-button" disabled={page <= 1} onClick={() => setPage(page - 1)}>上一页</button>
      <button type="button" className="quiet-button" disabled={page >= max} onClick={() => setPage(page + 1)}>下一页</button>
    </nav>
  );
}
