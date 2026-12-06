import type { SemanticStatusSpec } from "../../components/module";
import type { Installation, Repository, WebhookDeliveryItem } from "./api";

export type WebhookStatusFilter = "" | "accepted" | "processed" | "failed";
export type SignatureStatus = "verified" | "replayed" | "invalid";
export type SignatureFilter = "" | SignatureStatus;
export type TimeRangeFilter = "" | "24h" | "7d" | "30d";

export const WEBHOOK_STATUS_MAP: Record<string, SemanticStatusSpec> = {
  processed: { label: "已处理", tone: "success" },
  accepted: { label: "已接收", tone: "info" },
  failed: { label: "处理失败", tone: "danger" },
};

export const SIGNATURE_STATUS_MAP: Record<SignatureStatus, SemanticStatusSpec> = {
  verified: { label: "验签通过", tone: "success" },
  replayed: { label: "手动回放", tone: "neutral" },
  invalid: { label: "验签异常", tone: "danger" },
};

export function parseStatusFilter(raw: string): WebhookStatusFilter {
  switch (raw) {
    case "accepted":
    case "processed":
    case "failed":
      return raw;
    default:
      return "";
  }
}

export function parseSignatureFilter(raw: string): SignatureFilter {
  switch (raw) {
    case "verified":
    case "replayed":
    case "invalid":
      return raw;
    default:
      return "";
  }
}

export function parseTimeRange(raw: string): TimeRangeFilter {
  switch (raw) {
    case "24h":
    case "7d":
    case "30d":
      return raw;
    default:
      return "";
  }
}

export function resolveSignatureStatus(item: Pick<WebhookDeliveryItem, "delivery_id" | "error_code">): SignatureStatus {
  const err = (item.error_code ?? "").toLowerCase();
  if (err.includes("signature") || err.includes("hmac") || err.includes("unauthorized")) {
    return "invalid";
  }
  if (item.delivery_id.includes("-replay-")) {
    return "replayed";
  }
  return "verified";
}

export interface DeliveryInstallationInfo {
  label: string;
  accountType?: string;
  avatarUrl?: string;
}

export function resolveDeliveryInstallation(
  item: Pick<WebhookDeliveryItem, "repository_full_name">,
  repoByFullName: Map<string, Repository>,
  installationById: Map<string, Installation>,
): DeliveryInstallationInfo {
  const fullName = item.repository_full_name?.trim();
  if (!fullName) {
    return { label: "全局 / App 级" };
  }
  const repo = repoByFullName.get(fullName.toLowerCase());
  if (repo?.installation_id) {
    const inst = installationById.get(repo.installation_id);
    if (inst) {
      return {
        label: inst.account_login,
        accountType: inst.account_type,
        avatarUrl: inst.avatar_url || `https://github.com/${inst.account_login}.png?size=40`,
      };
    }
  }
  const owner = fullName.split("/")[0];
  if (owner) {
    return {
      label: owner,
      avatarUrl: `https://github.com/${owner}.png?size=40`,
    };
  }
  return { label: "全局 / App 级" };
}

export function isWithinTimeRange(isoDate: string, range: TimeRangeFilter, nowMs: number): boolean {
  if (!range) return true;
  const ts = Date.parse(isoDate);
  if (!Number.isFinite(ts)) return true;
  const diffMs = Math.max(0, nowMs - ts);
  switch (range) {
    case "24h":
      return diffMs <= 24 * 60 * 60 * 1000;
    case "7d":
      return diffMs <= 7 * 24 * 60 * 60 * 1000;
    case "30d":
      return diffMs <= 30 * 24 * 60 * 60 * 1000;
    default:
      return true;
  }
}

export interface WebhookMetrics {
  total: number;
  processed: number;
  accepted: number;
  failed: number;
}

export function computeWebhookMetrics(items: WebhookDeliveryItem[], total: number): WebhookMetrics {
  let processed = 0;
  let accepted = 0;
  let failed = 0;
  for (const item of items) {
    if (item.status === "processed") processed += 1;
    else if (item.status === "accepted") accepted += 1;
    else if (item.status === "failed") failed += 1;
  }
  return { total, processed, accepted, failed };
}

const SENSITIVE_KEY_PATTERN =
  /(token|secret|password|passwd|authorization|api[_-]?key|access[_-]?key|private[_-]?key|cookie|credential|signature)/i;

export function sanitizePayloadForDisplay(value: unknown, depth = 0): unknown {
  if (depth > 12) return "[TRUNCATED]";
  if (value === null || value === undefined) {
    return value;
  }
  if (Array.isArray(value)) {
    return value.map((entry) => sanitizePayloadForDisplay(entry, depth + 1));
  }
  if (typeof value === "object") {
    const out: Record<string, unknown> = {};
    for (const [key, val] of Object.entries(value as Record<string, unknown>)) {
      if (SENSITIVE_KEY_PATTERN.test(key) && val !== null && val !== undefined && val !== "") {
        out[key] = "[REDACTED]";
      } else {
        out[key] = sanitizePayloadForDisplay(val, depth + 1);
      }
    }
    return out;
  }
  return value;
}

export function formatPayloadPreview(
  payloadJson?: Record<string, unknown> | unknown[] | null,
  payloadRaw?: string,
): string {
  if (payloadJson !== undefined && payloadJson !== null) {
    return JSON.stringify(sanitizePayloadForDisplay(payloadJson), null, 2);
  }
  if (payloadRaw) {
    try {
      const parsed = JSON.parse(payloadRaw) as unknown;
      return JSON.stringify(sanitizePayloadForDisplay(parsed), null, 2);
    } catch {
      return payloadRaw;
    }
  }
  return "（空载荷或已归档脱敏）";
}

export function formatProcessingDuration(receivedAt: string, processedAt?: string): string {
  if (!processedAt) return "—";
  const start = Date.parse(receivedAt);
  const end = Date.parse(processedAt);
  if (!Number.isFinite(start) || !Number.isFinite(end) || end < start) {
    return "—";
  }
  const ms = end - start;
  if (ms < 1000) return `${ms}ms`;
  return `${(ms / 1000).toFixed(2)}s`;
}
