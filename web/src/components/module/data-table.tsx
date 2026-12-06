import type { ReactNode } from "react";

export interface DataTableProps {
  ariaLabel: string;
  tableClassName?: string;
  compact?: boolean;
  head: ReactNode;
  children: ReactNode;
}

export function DataTable({ ariaLabel, tableClassName, compact, head, children }: DataTableProps) {
  const classes = ["rs-table", compact ? "rs-table--compact" : "", tableClassName ?? ""].filter(Boolean).join(" ");
  return (
    <div className="rs-table-scroll" tabIndex={0} aria-label={ariaLabel}>
      <table className={classes}>
        <thead>{head}</thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  );
}

export interface ExpandableTableRowProps {
  colSpan: number;
  className?: string;
  children: ReactNode;
}

export function ExpandableTableRow({ colSpan, className, children }: ExpandableTableRowProps) {
  return (
    <tr className={className ? `rs-expand-row ${className}` : "rs-expand-row"}>
      <td colSpan={colSpan}>{children}</td>
    </tr>
  );
}

export interface ResourceCardGridProps {
  ariaLabel: string;
  className?: string;
  children: ReactNode;
}

export function ResourceCardGrid({ ariaLabel, className, children }: ResourceCardGridProps) {
  return (
    <div className={className ? `rs-card-grid ${className}` : "rs-card-grid"} aria-label={ariaLabel}>
      {children}
    </div>
  );
}

export interface ResourceCardProps {
  disabled?: boolean;
  header: ReactNode;
  badges?: ReactNode;
  footerLeft?: ReactNode;
  footerActions?: ReactNode;
  className?: string;
  children?: ReactNode;
}

export function ResourceCard({
  disabled,
  header,
  badges,
  footerLeft,
  footerActions,
  className,
  children,
}: ResourceCardProps) {
  return (
    <article
      className={className ? `rs-resource-card ${className}` : "rs-resource-card"}
      data-disabled={disabled ? "true" : undefined}
    >
      <header className="rs-resource-card__head">{header}</header>
      {badges ? <div className="rs-resource-card__badges">{badges}</div> : null}
      {children}
      {footerLeft || footerActions ? (
        <footer className="rs-resource-card__foot">
          {footerLeft}
          {footerActions ? <div className="rs-resource-card__actions">{footerActions}</div> : null}
        </footer>
      ) : null}
    </article>
  );
}
