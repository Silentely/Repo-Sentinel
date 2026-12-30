import type { ReactNode } from "react";

import { AnimatedNumber } from "../motion";

export type MetricRailTone = "accent" | "success" | "warning" | "danger" | "info";

function renderMetricValue(value: ReactNode): ReactNode {
  return typeof value === "number" ? <AnimatedNumber value={value} /> : value;
}

export interface MetricGridProps {
  children: ReactNode;
  className?: string;
}

export function MetricGrid({ children, className }: MetricGridProps) {
  return <dl className={className ? `rs-metrics ${className}` : "rs-metrics"}>{children}</dl>;
}

export interface MetricCardProps {
  label: string;
  value: ReactNode;
  caption?: ReactNode;
  rail?: MetricRailTone;
  className?: string;
}

export function MetricCard({ label, value, caption, rail, className }: MetricCardProps) {
  return (
    <div className={className ? `rs-metric-card ${className}` : "rs-metric-card"} data-rail={rail}>
      <dt>{label}</dt>
      <dd>{renderMetricValue(value)}</dd>
      {caption ? <dd className="rs-metric-card__caption">{caption}</dd> : null}
    </div>
  );
}

export interface MetricFilterLinkProps extends MetricCardProps {
  active?: boolean;
  onClick: () => void;
}

export function MetricFilterLink({ label, value, caption, rail, active, className, onClick }: MetricFilterLinkProps) {
  return (
    <div
      className={
        className
          ? `rs-metric-card rs-metric-card--clickable ${className}`
          : "rs-metric-card rs-metric-card--clickable"
      }
      data-rail={rail}
      data-active={active ? "true" : undefined}
      role="button"
      aria-pressed={active}
      tabIndex={0}
      onClick={onClick}
      onKeyDown={(event) => {
        if (event.key === "Enter" || event.key === " ") {
          event.preventDefault();
          onClick();
        }
      }}
    >
      <dt>{label}</dt>
      <dd>{renderMetricValue(value)}</dd>
      {caption ? <dd className="rs-metric-card__caption">{caption}</dd> : null}
    </div>
  );
}

export interface OverviewPanelProps {
  title: string;
  subtitle?: ReactNode;
  children: ReactNode;
  className?: string;
}

export function OverviewPanel({ title, subtitle, children, className }: OverviewPanelProps) {
  return (
    <section className={className ? `rs-panel-card ${className}` : "rs-panel-card"}>
      <div className="rs-panel-card__head">
        <h2>{title}</h2>
        {subtitle ? <p className="rs-muted">{subtitle}</p> : null}
      </div>
      {children}
    </section>
  );
}
