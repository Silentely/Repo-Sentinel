import { ErrorDetail, Pagination, SemanticStatus, type SemanticStatusSpec } from "../../components/module";

export { Pagination };

export const strategies = {
  disabled: "停用",
  monitor: "仅监控",
  direct: "直接同步",
  pr: "通过 PR",
};

export const modes = { check: "检查", sync: "同步", dry_run: "预演" };
export const activeStatuses = ["queued", "pending", "running", "cancelling", "cancel_requested"];

const forkStatusOverrides: Record<string, SemanticStatusSpec> = {
  disabled: { label: "GitHub 已停用", tone: "warning" },
  github_disabled: { label: "GitHub 已停用", tone: "warning" },
  unauthorized: { label: "已取消授权", tone: "warning" },
  installation_scope_disabled: { label: "Installation 未启用上游同步", tone: "warning" },
  would_open_pr: { label: "预演：将创建同步 PR", tone: "info" },
  would_fast_forward: { label: "预演：将快进", tone: "info" },
  would_merge_upstream: { label: "预演：将合并上游", tone: "info" },
};

export function Status({ value }: { value: string }) {
  return <SemanticStatus value={value} statusMap={forkStatusOverrides} />;
}

export function Failure({ error }: { error: unknown }) {
  return <ErrorDetail error={error} />;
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
