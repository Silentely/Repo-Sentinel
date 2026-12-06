export type SemanticTone = "neutral" | "success" | "warning" | "danger" | "info";

export interface SemanticStatusSpec {
  label: string;
  tone?: SemanticTone;
}

export const COMMON_STATUS_MAP: Record<string, SemanticStatusSpec> = {
  unchecked: { label: "未检查" },
  discovered: { label: "未检查" },
  unknown: { label: "尚无状态" },
  current: { label: "已是最新", tone: "success" },
  already_current: { label: "已是最新", tone: "success" },
  synced: { label: "已同步", tone: "success" },
  succeeded: { label: "成功", tone: "success" },
  completed: { label: "已完成", tone: "success" },
  success: { label: "成功", tone: "success" },
  checked: { label: "已检查", tone: "success" },
  healthy: { label: "正常", tone: "success" },
  behind: { label: "落后", tone: "warning" },
  ahead: { label: "含独立提交", tone: "info" },
  diverged: { label: "已分歧", tone: "warning" },
  conflict: { label: "冲突", tone: "warning" },
  pending_pr: { label: "待审核 PR", tone: "info" },
  permission_denied: { label: "权限不足", tone: "warning" },
  failed: { label: "失败", tone: "danger" },
  sync_failed: { label: "同步失败", tone: "danger" },
  upstream_unavailable: { label: "上游不可访问", tone: "danger" },
  partial: { label: "部分成功", tone: "warning" },
  partial_success: { label: "部分成功", tone: "warning" },
  interrupted: { label: "已中断", tone: "warning" },
  cancelled: { label: "已取消" },
  canceled: { label: "已取消" },
  skipped: { label: "已跳过" },
  archived: { label: "已归档" },
  disabled: { label: "已停用" },
  user_disabled: { label: "已停用" },
  unauthorized: { label: "未授权", tone: "warning" },
  queued: { label: "排队中", tone: "info" },
  pending: { label: "排队中", tone: "info" },
  running: { label: "运行中", tone: "info" },
  cancelling: { label: "正在取消", tone: "warning" },
  cancel_requested: { label: "正在取消", tone: "warning" },
  dry_run: { label: "已预演", tone: "info" },
  timed_out: { label: "已超时", tone: "danger" },
  no_data: { label: "无数据" },
  stale: { label: "数据过期", tone: "warning" },
};

export interface SemanticStatusProps {
  value?: string;
  label?: string;
  tone?: SemanticTone;
  statusMap?: Record<string, SemanticStatusSpec>;
  className?: string;
}

export function SemanticStatus({ value = "", label, tone, statusMap, className }: SemanticStatusProps) {
  const mapped = statusMap?.[value] ?? COMMON_STATUS_MAP[value];
  const resolvedLabel = label ?? mapped?.label ?? (value || "未检查");
  const resolvedTone = tone ?? mapped?.tone;
  const dataTone = resolvedTone && resolvedTone !== "neutral" ? resolvedTone : undefined;

  return (
    <span className={className ? `rs-status ${className}` : "rs-status"} data-tone={dataTone}>
      {resolvedLabel}
    </span>
  );
}
