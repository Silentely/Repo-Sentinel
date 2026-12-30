import { Info } from "lucide-react";
import type { ReactNode } from "react";

import { ErrorAlert } from "../error-alert";
import { AnimatedProgressBar, ProgressRing } from "../motion";
import { toApiError } from "../../lib/api/errors";
import { DataTable } from "./data-table";

export interface ExecutionProgressProps {
  ariaLabel?: string;
  title: ReactNode;
  status?: ReactNode;
  processed: number;
  total: number;
  progressAriaLabel?: string;
  actions?: ReactNode;
  className?: string;
}

export function ExecutionProgress({
  ariaLabel = "当前任务",
  title,
  status,
  processed,
  total,
  progressAriaLabel = "当前任务进度",
  actions,
  className,
}: ExecutionProgressProps) {
  const safeMax = Math.max(total, 1);
  return (
    <section className={className ? `rs-live-progress ${className}` : "rs-live-progress"} aria-label={ariaLabel}>
      <ProgressRing
        value={processed}
        max={safeMax}
        size={44}
        strokeWidth={3.5}
        showPercent
        decorative
      />
      <strong>
        {title} {status}
      </strong>
      <AnimatedProgressBar
        value={processed}
        max={safeMax}
        active={processed < safeMax}
        ariaLabel={progressAriaLabel}
      />
      <span className="rs-mono">
        {processed} / {total}
      </span>
      {actions}
    </section>
  );
}

export interface RunHistoryTableProps {
  ariaLabel?: string;
  columns: readonly string[];
  children: ReactNode;
  tableClassName?: string;
}

export function RunHistoryTable({
  ariaLabel = "运行记录",
  columns,
  children,
  tableClassName,
}: RunHistoryTableProps) {
  return (
    <DataTable
      ariaLabel={ariaLabel}
      compact
      tableClassName={tableClassName}
      head={
        <tr>
          {columns.map((column) => (
            <th scope="col" key={column}>
              {column}
            </th>
          ))}
        </tr>
      }
    >
      {children}
    </DataTable>
  );
}

export interface ExecutionTimelineProps {
  ariaLabel?: string;
  className?: string;
  children: ReactNode;
}

export function ExecutionTimeline({ ariaLabel = "执行时间线", className, children }: ExecutionTimelineProps) {
  return (
    <ol className={className ? `rs-timeline ${className}` : "rs-timeline"} aria-label={ariaLabel}>
      {children}
    </ol>
  );
}

export interface ErrorDetailProps {
  error?: unknown;
  message?: string;
  errorCode?: string;
  inline?: boolean;
  className?: string;
}

export function ErrorDetail({ error, message, errorCode, inline, className }: ErrorDetailProps) {
  if (inline) {
    if (!message) return null;
    return (
      <p className={className ? `rs-error-text ${className}` : "rs-error-text"}>
        {message} {errorCode ? <code>{errorCode}</code> : null}
      </p>
    );
  }
  const apiError = error !== undefined ? toApiError(error) : { status: 0, message: message ?? "发生错误", errorCode };
  return (
    <ErrorAlert
      title={apiError.status === 403 ? "权限不足" : "操作失败"}
      message={apiError.message}
      errorCode={apiError.errorCode}
    />
  );
}

export interface PermissionNoticeProps {
  tone?: "accent" | "warning" | "danger";
  icon?: ReactNode;
  children: ReactNode;
  className?: string;
}

export function PermissionNotice({ tone = "accent", icon, children, className }: PermissionNoticeProps) {
  return (
    <div
      className={className ? `rs-notice ${className}` : "rs-notice"}
      data-tone={tone !== "accent" ? tone : undefined}
      role="status"
    >
      {icon ?? <Info size={16} aria-hidden="true" />}
      <span>{children}</span>
    </div>
  );
}
