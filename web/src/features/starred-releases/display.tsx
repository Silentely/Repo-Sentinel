import type { SemanticStatusSpec } from "../../components/module";
import type { MonitorEvent, StarredTrackerItem } from "./api";

export const STARRED_STATUS_MAP: Record<string, SemanticStatusSpec> = {
  tracking: { label: "追踪中", tone: "success" },
  inactive: { label: "无 Release" },
  disabled: { label: "已停用" },
  unavailable: { label: "不可用", tone: "danger" },
};

export type ReleaseRecencyFilter = "all" | "has_release" | "no_release" | "7d" | "30d";

export interface ParsedReleaseEvent {
  id: string;
  repository: string;
  tagName: string;
  title: string;
  prerelease: boolean;
  occurredAt: string;
  htmlUrl: string;
  actor: string;
  notes: string;
  aiSummary: string;
  hasBreakingChanges: boolean;
  impactedRepos: string[];
  upgradeGuidance: string;
  severity: string;
}

export function extractOwner(fullName: string): string {
  const idx = fullName.indexOf("/");
  return idx > 0 ? fullName.slice(0, idx) : fullName;
}

export function repoGitHubURL(fullName: string): string {
  const parts = fullName.split("/");
  if (parts.length === 2) {
    return `https://github.com/${parts[0]}/${parts[1]}`;
  }
  return `https://github.com/${fullName}`;
}

export function releaseURL(fullName: string, tag: string | undefined): string {
  const base = `${repoGitHubURL(fullName)}/releases`;
  return tag ? `${base}/tag/${encodeURIComponent(tag)}` : base;
}

export function parseGoDurationSeconds(raw: string): number | null {
  const s = raw.trim();
  if (!s || !/^(\d+(\.\d+)?(ms|s|m|h))+$/.test(s)) {
    return null;
  }
  let total = 0;
  const re = /(\d+(?:\.\d+)?)(ms|s|m|h)/g;
  let m: RegExpExecArray | null;
  while ((m = re.exec(s)) !== null) {
    const value = parseFloat(m[1] ?? "");
    switch (m[2]) {
      case "ms":
        total += value / 1000;
        break;
      case "s":
        total += value;
        break;
      case "m":
        total += value * 60;
        break;
      case "h":
        total += value * 3600;
        break;
      default:
        return null;
    }
  }
  return total;
}

export function validateInterval(raw: string, maxSeconds: number): string {
  const seconds = parseGoDurationSeconds(raw);
  if (seconds == null) {
    return "周期格式非法，请使用 Go duration 格式（如 6h、10m、1.5h）。";
  }
  if (seconds < 60 || seconds > maxSeconds) {
    const maxHuman =
      maxSeconds >= 86400
        ? `${Math.round(maxSeconds / 86400)} 天`
        : `${Math.round(maxSeconds / 3600)} 小时`;
    return `周期需在 1 分钟 ~ ${maxHuman} 之间。`;
  }
  return "";
}

function asString(value: unknown): string {
  return typeof value === "string" ? value.trim() : "";
}

function asStringArray(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value.filter((item): item is string => typeof item === "string" && item.trim().length > 0);
}

export function parseReleaseEvent(event: MonitorEvent): ParsedReleaseEvent | null {
  const summary = event.payload_summary ?? {};
  const repository = asString(summary.repository);
  if (!repository) return null;

  const impactRaw =
    summary.release_impact && typeof summary.release_impact === "object"
      ? (summary.release_impact as Record<string, unknown>)
      : undefined;

  const impactedRepos = asStringArray(
    summary.impacted_repos ?? impactRaw?.impacted_repo_names ?? impactRaw?.ImpactedRepoNames,
  );
  const hasBreakingChanges = Boolean(
    summary.has_breaking_changes ?? impactRaw?.has_breaking_changes ?? impactRaw?.HasBreakingChanges,
  );
  const upgradeGuidance = asString(
    summary.upgrade_guidance ?? impactRaw?.upgrade_guidance ?? impactRaw?.UpgradeGuidance,
  );
  const aiSummary = asString(summary.ai_summary ?? summary.summary);

  return {
    id: event.id,
    repository,
    tagName: asString(summary.tag_name) || event.title || "",
    title: event.title || asString(summary.tag_name) || "Release",
    prerelease: Boolean(summary.prerelease),
    occurredAt: event.occurred_at,
    htmlUrl: event.html_url || releaseURL(repository, asString(summary.tag_name) || undefined),
    actor: event.actor || "",
    notes: asString(summary.notes),
    aiSummary,
    hasBreakingChanges,
    impactedRepos,
    upgradeGuidance,
    severity: event.severity || "",
  };
}

export function groupReleaseEventsByRepo(events: MonitorEvent[]): Map<string, ParsedReleaseEvent[]> {
  const map = new Map<string, ParsedReleaseEvent[]>();
  for (const ev of events) {
    const parsed = parseReleaseEvent(ev);
    if (!parsed) continue;
    const list = map.get(parsed.repository) ?? [];
    list.push(parsed);
    map.set(parsed.repository, list);
  }
  for (const [, list] of map) {
    list.sort((a, b) => new Date(b.occurredAt).getTime() - new Date(a.occurredAt).getTime());
  }
  return map;
}

export function formatVersionChange(
  history: ParsedReleaseEvent[],
  currentTag?: string,
): { label: string; isUpgrade: boolean } {
  const latest = currentTag || history[0]?.tagName || "";
  if (!latest) {
    return { label: "无数据", isUpgrade: false };
  }
  const previous = history.find((item) => item.tagName && item.tagName !== latest)?.tagName;
  if (previous) {
    return { label: `${previous} → ${latest}`, isUpgrade: true };
  }
  return { label: latest, isUpgrade: false };
}

export function matchesReleaseRecency(
  item: StarredTrackerItem,
  filter: ReleaseRecencyFilter,
  nowMs: number,
): boolean {
  if (filter === "all") return true;
  if (filter === "has_release") return Boolean(item.last_release_tag);
  if (filter === "no_release") return !item.last_release_tag;
  if (!item.last_release_published_at) return false;
  const ts = Date.parse(item.last_release_published_at);
  if (Number.isNaN(ts)) return false;
  const diffDays = (nowMs - ts) / (1000 * 60 * 60 * 24);
  if (filter === "7d") return diffDays <= 7;
  if (filter === "30d") return diffDays <= 30;
  return true;
}

export function canRestoreTracker(item: StarredTrackerItem): boolean {
  return (
    item.state === "disabled" ||
    item.state === "unavailable" ||
    (item.state === "inactive" && Boolean(item.last_release_tag))
  );
}

export function canDeleteTracker(item: StarredTrackerItem): boolean {
  return item.state === "disabled" || item.state === "unavailable";
}
