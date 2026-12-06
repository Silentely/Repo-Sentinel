import { Eye, Play } from "lucide-react";

import { ErrorDetail } from "../../components/module";
import type { WebhookDeliveryItem } from "./api";
import {
  type DeliveryInstallationInfo,
  formatProcessingDuration,
} from "./display";

export interface WebhookExpandedPanelProps {
  delivery: WebhookDeliveryItem;
  installation: DeliveryInstallationInfo;
  replaying: boolean;
  onInspect: () => void;
  onReplay: () => void;
}

export function WebhookExpandedPanel({
  delivery,
  installation,
  replaying,
  onInspect,
  onReplay,
}: WebhookExpandedPanelProps) {
  const errCode = delivery.error_code || delivery.last_error_code;

  return (
    <div className="webhooks-expanded">
      <div className="webhooks-expanded__grid">
        <div className="webhooks-expanded__kv">
          <span className="webhooks-expanded__label">完整 Delivery ID</span>
          <code className="webhooks-expanded__value">{delivery.delivery_id}</code>
        </div>
        <div className="webhooks-expanded__kv">
          <span className="webhooks-expanded__label">所属 Installation</span>
          <span className="webhooks-expanded__value">
            {installation.label}
            {installation.accountType ? ` (${installation.accountType})` : ""}
          </span>
        </div>
        <div className="webhooks-expanded__kv">
          <span className="webhooks-expanded__label">接收时间</span>
          <span className="webhooks-expanded__value">{delivery.received_at}</span>
        </div>
        <div className="webhooks-expanded__kv">
          <span className="webhooks-expanded__label">处理耗时</span>
          <span className="webhooks-expanded__value">
            {formatProcessingDuration(delivery.received_at, delivery.processed_at)}
          </span>
        </div>
        {typeof delivery.attempt_count === "number" && delivery.attempt_count > 0 ? (
          <div className="webhooks-expanded__kv">
            <span className="webhooks-expanded__label">处理尝试次数</span>
            <span className="webhooks-expanded__value">{delivery.attempt_count} 次</span>
          </div>
        ) : null}
      </div>

      {errCode ? (
        <ErrorDetail message="处理错误码" errorCode={errCode} inline />
      ) : null}

      <div className="webhooks-expanded__actions">
        <button
          type="button"
          className="quiet-button quiet-button--compact"
          onClick={onInspect}
        >
          <Eye size={13} aria-hidden="true" />
          查看完整脱敏载荷
        </button>
        <button
          type="button"
          className="quiet-button quiet-button--compact quiet-button--primary-ghost"
          disabled={replaying}
          onClick={onReplay}
        >
          <Play size={13} aria-hidden="true" />
          {replaying ? "重放中…" : "重放此 Webhook"}
        </button>
      </div>
    </div>
  );
}
