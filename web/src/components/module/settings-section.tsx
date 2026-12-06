import type { ReactNode } from "react";

export interface SettingsSectionProps {
  legend: string;
  className?: string;
  children: ReactNode;
}

export function SettingsSection({ legend, className, children }: SettingsSectionProps) {
  return (
    <fieldset className={className ? `rs-settings-section ${className}` : "rs-settings-section"}>
      <legend>{legend}</legend>
      {children}
    </fieldset>
  );
}

export interface PaginationProps {
  page: number;
  total: number;
  size: number;
  setPage: (page: number) => void;
  ariaLabel?: string;
  className?: string;
}

export function Pagination({
  page,
  total,
  size,
  setPage,
  ariaLabel = "分页",
  className,
}: PaginationProps) {
  const max = Math.max(1, Math.ceil(total / size));
  return (
    <nav className={className ? `rs-pagination ${className}` : "rs-pagination"} aria-label={ariaLabel}>
      <span>
        共 {total} 条 · 第 {page} / {max} 页
      </span>
      <button type="button" className="quiet-button" disabled={page <= 1} onClick={() => setPage(page - 1)}>
        上一页
      </button>
      <button type="button" className="quiet-button" disabled={page >= max} onClick={() => setPage(page + 1)}>
        下一页
      </button>
    </nav>
  );
}
