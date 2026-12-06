import type { SemanticStatusSpec } from "../../components/module";
import type { SecurityAlert } from "./api";

export type SecuritySeverityKey = "critical" | "high" | "medium" | "low" | "unknown";
export type SecuritySeverityFilter = "" | "critical_high" | "medium_low" | "critical" | "high" | "medium" | "low";
export type SecurityKindFilter = "" | "dependabot" | "code_scanning" | "secret_scanning";
export type SecurityStateFilter = "" | "open" | "fixed" | "dismissed" | "withdrawn" | "ignored";
export type SecurityTimeRangeFilter = "" | "7d" | "30d" | "90d";

export interface SecurityFilterState {
  search: string;
  account: string;
  repositoryId: string;
  kind: SecurityKindFilter;
  severity: SecuritySeverityFilter;
  state: SecurityStateFilter;
  timeRange: SecurityTimeRangeFilter;
}

export const SECURITY_SEVERITY_MAP: Record<SecuritySeverityKey, SemanticStatusSpec> = {
  critical: { label: "严重", tone: "danger" },
  high: { label: "高危", tone: "danger" },
  medium: { label: "中危", tone: "warning" },
  low: { label: "低危", tone: "info" },
  unknown: { label: "未分级", tone: "neutral" },
};

export const SECURITY_KIND_MAP: Record<string, SemanticStatusSpec> = {
  dependabot: { label: "Dependabot", tone: "warning" },
  code_scanning: { label: "Code Scanning", tone: "info" },
  secret_scanning: { label: "Secret Scanning", tone: "danger" },
};

export const SECURITY_STATE_MAP: Record<string, SemanticStatusSpec> = {
  open: { label: "待修复", tone: "danger" },
  fixed: { label: "已修复", tone: "success" },
  dismissed: { label: "GitHub 已忽略", tone: "neutral" },
  auto_dismissed: { label: "自动忽略", tone: "neutral" },
  withdrawn: { label: "已撤回", tone: "neutral" },
  ignored: { label: "本地已忽略", tone: "neutral" },
};

export function normalizeSeverity(raw?: string): SecuritySeverityKey {
  const value = (raw ?? "").trim().toLowerCase();
  if (value === "critical") return "critical";
  if (value === "high" || value === "error") return "high";
  if (value === "medium" || value === "moderate" || value === "warning") return "medium";
  if (value === "low" || value === "note" || value === "info") return "low";
  return "unknown";
}

export function resolveSeverityRank(raw?: string): number {
  switch (normalizeSeverity(raw)) {
    case "critical":
      return 4;
    case "high":
      return 3;
    case "medium":
      return 2;
    case "low":
      return 1;
    default:
      return 0;
  }
}

export function resolveAlertSemanticState(alert: SecurityAlert): string {
  if (alert.ignored) return "ignored";
  const state = (alert.state ?? "").trim().toLowerCase();
  if (state in SECURITY_STATE_MAP) return state;
  return "open";
}

export function resolveAlertAccount(alert: SecurityAlert): string {
  const fullName = (alert.repository_full_name ?? "").trim();
  const slashIdx = fullName.indexOf("/");
  if (slashIdx > 0) return fullName.slice(0, slashIdx);
  return "";
}

export function resolveAlertTitle(alert: SecurityAlert): string {
  const rule = (alert.rule_or_dependency ?? "").trim();
  if (rule) return rule;
  return "未命名安全告警";
}

export function resolveAlertTimestamp(alert: SecurityAlert): string {
  return alert.source_updated_at || alert.updated_at || alert.created_at || "";
}

export function matchesTimeRange(alert: SecurityAlert, timeRange: SecurityTimeRangeFilter, nowMs = Date.now()): boolean {
  if (!timeRange) return true;
  const ts = resolveAlertTimestamp(alert);
  if (!ts) return false;
  const parsed = Date.parse(ts);
  if (Number.isNaN(parsed)) return false;
  const days = timeRange === "7d" ? 7 : timeRange === "30d" ? 30 : 90;
  return nowMs - parsed <= days * 24 * 60 * 60 * 1000;
}

export function matchesSeverityFilter(alert: SecurityAlert, filter: SecuritySeverityFilter): boolean {
  if (!filter) return true;
  const sev = normalizeSeverity(alert.severity);
  if (filter === "critical_high") return sev === "critical" || sev === "high";
  if (filter === "medium_low") return sev === "medium" || sev === "low";
  return sev === filter;
}

export function matchesStateFilter(alert: SecurityAlert, filter: SecurityStateFilter): boolean {
  if (!filter) return true;
  if (filter === "ignored") return Boolean(alert.ignored);
  if (alert.ignored) return false;
  const state = (alert.state ?? "open").trim().toLowerCase();
  if (filter === "open") return state === "open" || state === "reopened";
  if (filter === "dismissed") return state === "dismissed" || state === "auto_dismissed";
  return state === filter;
}

export function filterSecurityAlerts(
  alerts: SecurityAlert[],
  filters: SecurityFilterState,
  nowMs = Date.now(),
): SecurityAlert[] {
  const query = filters.search.trim().toLowerCase();
  return alerts.filter((alert) => {
    if (filters.account && resolveAlertAccount(alert).toLowerCase() !== filters.account.toLowerCase()) {
      return false;
    }
    if (filters.repositoryId && alert.repository_id !== filters.repositoryId) {
      return false;
    }
    if (filters.kind && alert.alert_kind !== filters.kind) {
      return false;
    }
    if (!matchesSeverityFilter(alert, filters.severity)) {
      return false;
    }
    if (!matchesStateFilter(alert, filters.state)) {
      return false;
    }
    if (!matchesTimeRange(alert, filters.timeRange, nowMs)) {
      return false;
    }
    if (query) {
      const haystacks = [
        `#${alert.alert_number ?? 0}`,
        String(alert.alert_number ?? ""),
        alert.rule_or_dependency ?? "",
        alert.repository_full_name ?? "",
        alert.alert_kind ?? "",
        alert.severity ?? "",
        alert.dismissed_reason ?? "",
      ];
      const matched = haystacks.some((item) => item.toLowerCase().includes(query));
      if (!matched) return false;
    }
    return true;
  });
}

export interface SecuritySummary {
  totalOpen: number;
  critical: number;
  high: number;
  medium: number;
  low: number;
  unknown: number;
  criticalAndHigh: number;
  mediumAndLow: number;
  affectedRepos: number;
  dependabotOpen: number;
  codeScanningOpen: number;
  secretScanningOpen: number;
  localIgnored: number;
}

/**
 * 基于与列表共用同一作用域（account/repo/timeRange）的数据源计算总览指标，
 * 保证点击任一风险指标后，筛选列表条数与指标数值严格一致。
 */
export function computeSecuritySummary(alerts: SecurityAlert[]): SecuritySummary {
  const summary: SecuritySummary = {
    totalOpen: 0,
    critical: 0,
    high: 0,
    medium: 0,
    low: 0,
    unknown: 0,
    criticalAndHigh: 0,
    mediumAndLow: 0,
    affectedRepos: 0,
    dependabotOpen: 0,
    codeScanningOpen: 0,
    secretScanningOpen: 0,
    localIgnored: 0,
  };
  const openRepos = new Set<string>();

  for (const alert of alerts) {
    if (alert.ignored) {
      summary.localIgnored += 1;
      continue;
    }
    if (!matchesStateFilter(alert, "open")) {
      continue;
    }
    summary.totalOpen += 1;
    const repoKey = alert.repository_id || alert.repository_full_name || "";
    if (repoKey) openRepos.add(repoKey);

    const sev = normalizeSeverity(alert.severity);
    summary[sev] += 1;
    if (sev === "critical" || sev === "high") summary.criticalAndHigh += 1;
    if (sev === "medium" || sev === "low") summary.mediumAndLow += 1;

    if (alert.alert_kind === "dependabot") summary.dependabotOpen += 1;
    else if (alert.alert_kind === "code_scanning") summary.codeScanningOpen += 1;
    else if (alert.alert_kind === "secret_scanning") summary.secretScanningOpen += 1;
  }

  summary.affectedRepos = openRepos.size;
  return summary;
}
