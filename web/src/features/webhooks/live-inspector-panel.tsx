import { useEffect, useRef, useState } from "react";
import { Activity, Clock, Pause, Play } from "lucide-react";

import { SemanticStatus } from "../../components/module";
import {
  reconnectSSE,
  subscribeDeliveryStage,
  useSSEConnectionState,
  type SSEEventPayload,
} from "../../lib/sse-client";

export interface DeliveryStageInfo {
  stage: string;
  durationMs: number;
  detail?: string;
  occurredAt: string;
}

export interface LiveDeliveryItem {
  id: string;
  deliveryId: string;
  eventType?: string;
  stages: Record<string, DeliveryStageInfo>;
  currentStage: string;
  totalDurationMs: number;
  status: "processing" | "completed" | "failed";
  updatedAt: number;
}

const STAGE_ORDER = [
  { key: "accepted", label: "已接收" },
  { key: "processing", label: "排队处理" },
  { key: "rules_evaluated", label: "规则评估" },
  { key: "outbox_queued", label: "写入队列" },
  { key: "channel_delivered", label: "渠道投递" },
];

export function LiveInspectorPanel({ maxItems = 8 }: { maxItems?: number }) {
  const sseState = useSSEConnectionState();
  const [deliveries, setDeliveries] = useState<LiveDeliveryItem[]>([]);
  const [autoScroll, setAutoScroll] = useState(true);
  const containerRef = useRef<HTMLDivElement>(null);

  const sseStatusBadge =
    sseState === "connected" ? (
      <SemanticStatus tone="success" label="SSE 实时连线中" />
    ) : sseState === "connecting" ? (
      <SemanticStatus tone="warning" label="SSE 连接中…" />
    ) : sseState === "reconnecting" ? (
      <SemanticStatus tone="warning" label="SSE 重连中…" />
    ) : sseState === "disconnected" ? (
      <SemanticStatus tone="danger" label="SSE 已断开" />
    ) : (
      <SemanticStatus tone="neutral" label="SSE 待连接" />
    );

  useEffect(() => {
    return subscribeDeliveryStage((event: SSEEventPayload) => {
      if (!event.resource_id) return;
      const deliveryId = event.resource_id;
      const stage = event.stage || "processing";
      const durationMs = event.duration_ms ?? 0;
      const detail = event.detail;

      setDeliveries((prev) => {
        const existingIdx = prev.findIndex((d) => d.deliveryId === deliveryId);
        const now = Date.now();
        const stageInfo: DeliveryStageInfo = {
          stage,
          durationMs,
          detail,
          occurredAt: event.occurred_at,
        };

        const isCompleted = stage === "channel_delivered";
        const isFailed = detail?.startsWith("failed:") || false;

        if (existingIdx >= 0) {
          const item = prev[existingIdx];
          if (!item) return prev;
          const updatedStages = { ...item.stages, [stage]: stageInfo };
          const maxDur = Math.max(item.totalDurationMs, durationMs);
          const nextItem: LiveDeliveryItem = {
            ...item,
            stages: updatedStages,
            currentStage: stage,
            totalDurationMs: maxDur,
            status: isFailed ? "failed" : isCompleted ? "completed" : item.status,
            updatedAt: now,
          };
          const nextList = [...prev];
          nextList[existingIdx] = nextItem;
          return nextList;
        }

        const newItem: LiveDeliveryItem = {
          id: event.id || deliveryId,
          deliveryId,
          eventType: event.resource,
          stages: { [stage]: stageInfo },
          currentStage: stage,
          totalDurationMs: durationMs,
          status: isFailed ? "failed" : isCompleted ? "completed" : "processing",
          updatedAt: now,
        };
        return [newItem, ...prev].slice(0, maxItems);
      });
    });
  }, [maxItems]);

  useEffect(() => {
    if (autoScroll && containerRef.current) {
      containerRef.current.scrollTop = 0;
    }
  }, [deliveries, autoScroll]);

  return (
    <section className="webhooks-live-panel" data-testid="live-inspector-waterfall">
      <div className="webhooks-live-panel__head">
        <div className="webhooks-live-panel__title-group">
          <Activity size={16} aria-hidden="true" />
          <h2 className="webhooks-live-panel__title">Webhook 实时交付瀑布流 (Live Inspector)</h2>
          {sseStatusBadge}
          {sseState === "disconnected" ? (
            <button
              type="button"
              className="quiet-button quiet-button--compact"
              onClick={reconnectSSE}
            >
              重新连接
            </button>
          ) : null}
        </div>
        <div className="webhooks-live-panel__actions">
          <button
            type="button"
            className="quiet-button quiet-button--compact"
            onClick={() => setAutoScroll((prev) => !prev)}
            aria-label={autoScroll ? "暂停自动滚动" : "开启自动滚动"}
          >
            {autoScroll ? (
              <>
                <Pause size={13} aria-hidden="true" />
                暂停自动滚动
              </>
            ) : (
              <>
                <Play size={13} aria-hidden="true" />
                开启自动滚动
              </>
            )}
          </button>
          {deliveries.length > 0 ? (
            <button
              type="button"
              className="quiet-button quiet-button--compact"
              onClick={() => setDeliveries([])}
            >
              清空
            </button>
          ) : null}
        </div>
      </div>

      {deliveries.length === 0 ? (
        <div className="webhooks-live-empty">
          <Clock size={18} aria-hidden="true" />
          <span>等待 GitHub Webhook 触发，实时交付阶段耗时瀑布流将在此呈现…</span>
        </div>
      ) : (
        <div ref={containerRef} className="webhooks-live-list">
          {deliveries.map((item) => (
            <div key={item.deliveryId} className="webhooks-live-item">
              <div className="webhooks-live-item__meta">
                <div>
                  <span className="rs-mono" title={item.deliveryId}>
                    {item.deliveryId.length > 20 ? `${item.deliveryId.slice(0, 20)}…` : item.deliveryId}
                  </span>
                  <span className="rs-muted" style={{ marginLeft: "0.5rem" }}>
                    耗时：<strong>{item.totalDurationMs}ms</strong>
                  </span>
                </div>
                <div>
                  {item.status === "completed" ? (
                    <SemanticStatus tone="success" label="已完成" />
                  ) : item.status === "failed" ? (
                    <SemanticStatus tone="danger" label="失败" />
                  ) : (
                    <SemanticStatus tone="warning" label={`处理中 (${item.currentStage})`} />
                  )}
                </div>
              </div>

              <div className="webhooks-live-stages">
                {STAGE_ORDER.map((stage) => {
                  const info = item.stages[stage.key];
                  const hasReached = Boolean(info);
                  return (
                    <div
                      key={stage.key}
                      className={`webhooks-live-stage${hasReached ? " is-reached" : ""}`}
                      title={info ? `${stage.label}: ${info.durationMs}ms ${info.detail || ""}` : `${stage.label}: 等待中`}
                    >
                      <div className="webhooks-live-stage__row">
                        <span className="webhooks-live-stage__label">{stage.label}</span>
                        <span>{info ? `${info.durationMs}ms` : "—"}</span>
                      </div>
                      <div className="webhooks-live-stage__bar">
                        <div
                          className="webhooks-live-stage__fill"
                          style={{ width: hasReached ? "100%" : "0%" }}
                        />
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          ))}
        </div>
      )}
    </section>
  );
}
