import type { SemanticStatusSpec } from "../../components/module";
import type { AIConfig, CodeReviewResult, JevStatusDTO } from "./api";

export const AI_ENGINE_STATUS_MAP: Record<string, SemanticStatusSpec> = {
  active: { label: "已启用", tone: "success" },
  disabled: { label: "已停用", tone: "neutral" },
  unconfigured: { label: "未配置密钥", tone: "warning" },
};

export const JEV_MODE_STATUS_MAP: Record<string, SemanticStatusSpec> = {
  active: { label: "生产接管 (Active)", tone: "success" },
  shadow: { label: "影子观察 (Shadow)", tone: "warning" },
  disabled: { label: "已停用", tone: "neutral" },
};

export const CIRCUIT_STATUS_MAP: Record<string, SemanticStatusSpec> = {
  closed: { label: "正常闭合", tone: "success" },
  half_open: { label: "半开探测", tone: "warning" },
  open: { label: "熔断开启", tone: "danger" },
};

export const REVIEW_VERDICT_STATUS_MAP: Record<string, SemanticStatusSpec> = {
  ready: { label: "建议合入", tone: "success" },
  needs_attention: { label: "需人工复核", tone: "warning" },
  block: { label: "建议阻断", tone: "danger" },
  skipped: { label: "门控跳过", tone: "info" },
  unreviewed: { label: "未审查", tone: "neutral" },
};

export function resolveAIEngineStatus(cfg?: AIConfig): "active" | "disabled" | "unconfigured" {
  if (!cfg || !cfg.enabled) return "disabled";
  if (!cfg.api_key_configured) return "unconfigured";
  return "active";
}

export function resolveJevMode(status?: JevStatusDTO, enabled?: boolean, mode?: string): "active" | "shadow" | "disabled" {
  const m = status?.mode || (enabled ? mode : "disabled") || "disabled";
  if (m === "active") return "active";
  if (m === "shadow") return "shadow";
  return "disabled";
}

export function resolveCircuitState(state?: string): "closed" | "half_open" | "open" {
  if (state === "open") return "open";
  if (state === "half_open") return "half_open";
  return "closed";
}

export function resolveReviewVerdictKey(review: CodeReviewResult | null | undefined): string {
  if (!review) return "unreviewed";
  if (review.review_status === "skipped" || review.skip_reason) return "skipped";
  const verdict = (review.maintainer_verdict || "").toLowerCase();
  const risk = (review.merge_risk || "").toLowerCase();
  if (verdict.includes("block") || risk === "high" || risk === "critical") return "block";
  if (verdict.includes("approve") || verdict.includes("safe") || verdict.includes("ready") || risk === "low") {
    return "ready";
  }
  return "needs_attention";
}

export function configSourceLabel(source?: string): string {
  if (source === "env") return "环境变量锁定";
  if (source === "db") return "管理台配置";
  return "默认值";
}

export function formatDateTime(iso?: string | null): string {
  if (!iso) return "—";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  return date.toLocaleString("zh-CN", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  });
}
