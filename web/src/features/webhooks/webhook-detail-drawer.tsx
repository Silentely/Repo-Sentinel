import { useQuery } from "@tanstack/react-query";
import { Check, Copy, Play } from "lucide-react";
import { useMemo, useState } from "react";

import {
  ApiErrorAlert,
  DetailDrawer,
  ErrorDetail,
  LoadingState,
  SemanticStatus,
  type DrawerNavigationProps,
} from "../../components/module";
import {
  type Installation,
  type Repository,
  webhookDeliveryDetailQueryOptions,
} from "./api";
import {
  SIGNATURE_STATUS_MAP,
  WEBHOOK_STATUS_MAP,
  formatPayloadPreview,
  formatProcessingDuration,
  resolveDeliveryInstallation,
  resolveSignatureStatus,
} from "./display";

export interface WebhookDetailDrawerProps {
  deliveryId: string | null;
  repoByFullName: Map<string, Repository>;
  installationById: Map<string, Installation>;
  replaying: boolean;
  navigation?: DrawerNavigationProps;
  onClose: () => void;
  onReplay: (id: string) => void;
}

export function WebhookDetailDrawer({
  deliveryId,
  repoByFullName,
  installationById,
  replaying,
  navigation,
  onClose,
  onReplay,
}: WebhookDetailDrawerProps) {
  const [copied, setCopied] = useState(false);

  const detailQuery = useQuery(webhookDeliveryDetailQueryOptions(deliveryId ?? ""));
  const detail = detailQuery.data;

  const formattedPayload = useMemo(
    () => (detail ? formatPayloadPreview(detail.payload_json, detail.payload_raw) : ""),
    [detail],
  );

  const handleCopy = async () => {
    if (!formattedPayload) return;
    try {
      await navigator.clipboard.writeText(formattedPayload);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // 忽略无剪贴板权限时的错误
    }
  };

  const delivery = detail?.delivery;
  const sigStatus = delivery ? resolveSignatureStatus(delivery) : null;
  const installation = delivery
    ? resolveDeliveryInstallation(delivery, repoByFullName, installationById)
    : null;
  const errorCode = delivery?.error_code || delivery?.last_error_code;

  return (
    <DetailDrawer
      open={deliveryId !== null}
      size="lg"
      ariaLabel="Webhook 载荷检查 (Inspector)"
      eyebrow="Webhook Inspector"
      title="Webhook 载荷检查 (Inspector)"
      subtitle={delivery?.delivery_id ?? deliveryId ?? undefined}
      navigation={navigation}
      onClose={onClose}
      bodyKey={deliveryId ?? "closed"}
    >
      {detailQuery.isLoading ? (
        <LoadingState rows={4} />
      ) : detailQuery.isError ? (
        <ApiErrorAlert error={detailQuery.error} title="无法拉取投递载荷" />
      ) : delivery ? (
        <>
          <div className="webhooks-drawer-meta">
            <div className="webhooks-drawer-meta__item">
              <span className="webhooks-drawer-meta__label">Delivery ID</span>
              <code className="webhooks-drawer-meta__value">{delivery.delivery_id}</code>
            </div>
            <div className="webhooks-drawer-meta__item">
              <span className="webhooks-drawer-meta__label">事件类型 / Action</span>
              <code className="webhooks-drawer-meta__value">
                {delivery.event_type}
                {delivery.action ? `.${delivery.action}` : ""}
              </code>
            </div>
            <div className="webhooks-drawer-meta__item">
              <span className="webhooks-drawer-meta__label">仓库</span>
              <span className="webhooks-drawer-meta__value">
                {delivery.repository_full_name || "全局 / App 级"}
              </span>
            </div>
            <div className="webhooks-drawer-meta__item">
              <span className="webhooks-drawer-meta__label">Installation</span>
              <span className="webhooks-drawer-meta__value">
                {installation?.label ?? "—"}
                {installation?.accountType ? ` (${installation.accountType})` : ""}
              </span>
            </div>
            <div className="webhooks-drawer-meta__item">
              <span className="webhooks-drawer-meta__label">验签状态</span>
              <div>
                {sigStatus ? (
                  <SemanticStatus value={sigStatus} statusMap={SIGNATURE_STATUS_MAP} />
                ) : (
                  "—"
                )}
              </div>
            </div>
            <div className="webhooks-drawer-meta__item">
              <span className="webhooks-drawer-meta__label">处理状态</span>
              <div>
                <SemanticStatus value={delivery.status} statusMap={WEBHOOK_STATUS_MAP} />
              </div>
            </div>
            <div className="webhooks-drawer-meta__item">
              <span className="webhooks-drawer-meta__label">接收时间</span>
              <span className="webhooks-drawer-meta__value">{delivery.received_at}</span>
            </div>
            <div className="webhooks-drawer-meta__item">
              <span className="webhooks-drawer-meta__label">处理耗时</span>
              <span className="webhooks-drawer-meta__value">
                {formatProcessingDuration(delivery.received_at, delivery.processed_at)}
              </span>
            </div>
          </div>

          {errorCode ? (
            <ErrorDetail message="排障错误码" errorCode={errorCode} />
          ) : null}

          <div className="webhooks-drawer-payload-head">
            <div>
              <strong>请求载荷（已敏感字段脱敏）</strong>
            </div>
            <div className="webhooks-drawer-payload-actions">
              <button
                type="button"
                className="quiet-button quiet-button--compact"
                onClick={() => void handleCopy()}
              >
                {copied ? <Check size={13} aria-hidden="true" /> : <Copy size={13} aria-hidden="true" />}
                {copied ? "已复制" : "复制载荷"}
              </button>
              <button
                type="button"
                className="primary-button primary-button--inline"
                onClick={() => onReplay(delivery.id)}
                disabled={replaying}
              >
                <Play size={14} aria-hidden="true" />
                {replaying ? "重放中…" : "一键重放此 Webhook"}
              </button>
            </div>
          </div>

          <pre className="webhooks-payload-pre">{formattedPayload}</pre>
        </>
      ) : (
        <p className="rs-muted">未找到记录详情</p>
      )}
    </DetailDrawer>
  );
}
