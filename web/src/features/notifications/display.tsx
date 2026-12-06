import type { SemanticStatusSpec } from "../../components/module";
import { htmlToPlainText } from "../../lib/format";
import type { NotificationChannelRow, OutboxItem } from "./api";

export type TimeRangeFilter = "" | "24h" | "7d" | "30d";

export const CHANNEL_STATUS_MAP: Record<string, SemanticStatusSpec> = {
  enabled: { label: "已启用", tone: "success" },
  disabled: { label: "已停用", tone: "neutral" },
  unconfigured: { label: "未配置", tone: "neutral" },
};

export const OUTBOX_STATUS_MAP: Record<string, SemanticStatusSpec> = {
  sent: { label: "已发送", tone: "success" },
  pending: { label: "待发送", tone: "warning" },
  sending: { label: "发送中", tone: "info" },
  dead: { label: "投递失败", tone: "danger" },
};

export function resolveChannelStatus(channel?: NotificationChannelRow): "enabled" | "disabled" | "unconfigured" {
  if (!channel) return "unconfigured";
  return channel.enabled ? "enabled" : "disabled";
}

export function resolveQuietHoursLabel(channel?: NotificationChannelRow): string {
  if (!channel?.quiet_hours_enabled) return "未开启";
  const start = channel.quiet_hours_start || "23:00";
  const end = channel.quiet_hours_end || "08:00";
  const tz = channel.quiet_hours_tz || "Asia/Shanghai";
  return `${start}–${end} (${tz})`;
}

export function isWithinTimeRange(isoDate: string | undefined, range: TimeRangeFilter, nowMs: number): boolean {
  if (!range) return true;
  if (!isoDate) return false;
  const ts = Date.parse(isoDate);
  if (Number.isNaN(ts)) return false;
  const diffMs = nowMs - ts;
  if (range === "24h") return diffMs <= 24 * 60 * 60 * 1000;
  if (range === "7d") return diffMs <= 7 * 24 * 60 * 60 * 1000;
  if (range === "30d") return diffMs <= 30 * 24 * 60 * 60 * 1000;
  return true;
}

/** 脱敏摘要：屏蔽 URL 查询串中的 token/key/secret，并将 HTML 正文转为纯文本。 */
export function sanitizeTargetPreview(raw: string): string {
  if (!raw) return "（未配置目标）";
  try {
    const u = new URL(raw);
    for (const key of ["key", "token", "access_token", "secret", "sign"]) {
      if (u.searchParams.has(key)) {
        u.searchParams.set(key, "***");
      }
    }
    return u.toString().replace(/%2A%2A%2A/g, "***");
  } catch {
    return raw;
  }
}

export function sanitizeOutboxBody(item: OutboxItem): string {
  if (!item.body_text) return "";
  return htmlToPlainText(item.body_text).replace(
    /((?:token|secret|key|access_token|password)\s*[=:]\s*)([^\s&,;"']+)/gi,
    "$1***",
  );
}
