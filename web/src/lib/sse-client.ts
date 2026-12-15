import { useEffect, useRef, useSyncExternalStore } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";

export type SSEConnectionState =
  | "idle"
  | "connecting"
  | "connected"
  | "reconnecting"
  | "disconnected";

let currentSSEState: SSEConnectionState = "idle";
const sseStateListeners = new Set<() => void>();
let activeReconnectHandler: (() => void) | null = null;

function setGlobalSSEState(next: SSEConnectionState) {
  if (currentSSEState === next) return;
  currentSSEState = next;
  for (const listener of sseStateListeners) {
    listener();
  }
}

function subscribeSSEState(listener: () => void): () => void {
  sseStateListeners.add(listener);
  return () => {
    sseStateListeners.delete(listener);
  };
}

function getSSEStateSnapshot(): SSEConnectionState {
  return currentSSEState;
}

/** 订阅当前 SSE 事件流连接态，供顶栏与 Live Inspector 实时展示。 */
export function useSSEConnectionState(): SSEConnectionState {
  return useSyncExternalStore(
    subscribeSSEState,
    getSSEStateSnapshot,
    getSSEStateSnapshot,
  );
}

/** 手动触发 SSE 重连（用于熔断断开后的用户主动恢复）。 */
export function reconnectSSE(): void {
  activeReconnectHandler?.();
}

/** 仅供测试清理全局 SSE 连接状态。 */
export function resetSSEConnectionStateForTest(): void {
  activeReconnectHandler = null;
  setGlobalSSEState("idle");
}

export interface SSEEventPayload {
  id: string;
  topic: string;
  version: number;
  occurred_at: string;
  resource: string;
  resource_id: string;
  stage?: string;
  duration_ms?: number;
  detail?: string;
  data?: unknown;
}

export type StageListener = (payload: SSEEventPayload) => void;
const stageListeners = new Set<StageListener>();

export function subscribeDeliveryStage(listener: StageListener): () => void {
  stageListeners.add(listener);
  return () => {
    stageListeners.delete(listener);
  };
}

export function emitDeliveryStage(payload: SSEEventPayload): void {
  for (const listener of stageListeners) {
    try {
      listener(payload);
    } catch {
      // Ignore listener error
    }
  }
}

export interface DebouncedInvalidator {
  schedule: (topic: string) => void;
  flush: () => void;
  cancel: () => void;
}

export interface SSEManagerOptions {
  url?: string;
  maxRetries?: number;
  debounceMs?: number;
  onCircuitBreak?: () => void;
  onEvent?: (event: SSEEventPayload) => void;
}

/**
 * Creates a debounced invalidator that coalesces high-frequency SSE events (e.g. 50 events in 100ms)
 * into a single batch of query invalidations, protecting browser render loops and network.
 */
export function createDebouncedInvalidator(
  queryClient: QueryClient,
  debounceMs = 150
): DebouncedInvalidator {
  let timer: ReturnType<typeof setTimeout> | null = null;
  const pendingDomains = new Set<string>();

  const flush = () => {
    if (timer) {
      clearTimeout(timer);
      timer = null;
    }
    if (pendingDomains.size === 0) return;

    const domains = Array.from(pendingDomains);
    pendingDomains.clear();

    for (const domain of domains) {
      queryClient.invalidateQueries({
        queryKey: [domain],
        refetchType: "active",
      });
    }
  };

  const schedule = (topic: string) => {
    // Every event updates dashboard counters
    pendingDomains.add("dashboard");

    switch (topic) {
      case "events.created":
        pendingDomains.add("events");
        break;
      case "outbox.changed":
        pendingDomains.add("outbox");
        break;
      case "ai_review.changed":
        pendingDomains.add("work-items");
        pendingDomains.add("pull-requests");
        break;
      case "work_items.changed":
        pendingDomains.add("work-items");
        break;
      case "delivery.stage":
        pendingDomains.add("webhook-deliveries");
        break;
      case "workflow_runs.changed":
        pendingDomains.add("workflow-runs");
        pendingDomains.add("actions-insights");
        break;
      case "security_alerts.changed":
        pendingDomains.add("security-alerts");
        break;
      default:
        break;
    }

    if (!timer) {
      timer = setTimeout(flush, debounceMs);
    }
  };

  const cancel = () => {
    if (timer) clearTimeout(timer);
    timer = null;
    pendingDomains.clear();
  };

  return { schedule, flush, cancel };
}

/**
 * SSEManager manages the SSE lifecycle with:
 * 1. Exponential backoff retry with max consecutive failure limit (circuit breaker)
 * 2. Tab visibility recovery
 * 3. Batched/debounced query invalidation
 */
export class SSEManager {
  private queryClient: QueryClient;
  private url: string;
  private maxRetries: number;
  private onCircuitBreak?: () => void;
  private onEvent?: (event: SSEEventPayload) => void;
  private invalidator: DebouncedInvalidator;

  private es: EventSource | null = null;
  private retryCount = 0;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private isStopped = false;
  private isCircuitBroken = false;
  private visibilityHandler: (() => void) | null = null;
  private reconnectHandlerRef: (() => void) | null = null;

  constructor(queryClient: QueryClient, options: SSEManagerOptions = {}) {
    this.queryClient = queryClient;
    this.url = options.url || "/api/v1/events/stream";
    this.maxRetries = options.maxRetries ?? 4;
    this.onCircuitBreak = options.onCircuitBreak;
    this.onEvent = options.onEvent;
    this.invalidator = createDebouncedInvalidator(
      queryClient,
      options.debounceMs ?? 150
    );
  }

  public start() {
    this.isStopped = false;
    this.isCircuitBroken = false;
    const handler = () => this.reconnectNow();
    this.reconnectHandlerRef = handler;
    activeReconnectHandler = handler;
    this.connect();

    if (typeof document !== "undefined") {
      this.visibilityHandler = () => {
        if (document.visibilityState === "visible") {
          // Invalidate active queries upon returning to tab
          this.queryClient.invalidateQueries({ refetchType: "active" });

          // Re-establish connection if dropped and circuit breaker not tripped
          if (!this.isStopped && (!this.es || this.es.readyState === 2)) {
            this.isCircuitBroken = false;
            this.retryCount = 0;
            this.connect();
          }
        }
      };
      document.addEventListener("visibilitychange", this.visibilityHandler);
    }
  }

  public stop() {
    this.isStopped = true;
    if (this.reconnectHandlerRef && activeReconnectHandler === this.reconnectHandlerRef) {
      activeReconnectHandler = null;
    }
    this.reconnectHandlerRef = null;
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    if (this.es) {
      this.es.close();
      this.es = null;
    }
    if (this.visibilityHandler && typeof document !== "undefined") {
      document.removeEventListener("visibilitychange", this.visibilityHandler);
      this.visibilityHandler = null;
    }
    this.invalidator.cancel();
    setGlobalSSEState("idle");
  }

  public reconnectNow() {
    if (this.isStopped) return;
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    this.isCircuitBroken = false;
    this.retryCount = 0;
    this.connect();
  }

  public getRetryCount(): number {
    return this.retryCount;
  }

  private connect() {
    if (this.isStopped || this.isCircuitBroken) return;

    if (this.es) {
      this.es.close();
      this.es = null;
    }

    try {
      setGlobalSSEState(this.retryCount > 0 ? "reconnecting" : "connecting");
      const es = new EventSource(this.url, { withCredentials: true });
      this.es = es;

      es.onopen = () => {
        this.retryCount = 0;
        setGlobalSSEState("connected");
      };

      es.onerror = () => {
        if (this.isStopped) return;

        es.close();
        this.es = null;

        this.retryCount++;
        if (this.retryCount >= this.maxRetries) {
          this.isCircuitBroken = true;
          setGlobalSSEState("disconnected");
          this.onCircuitBreak?.();
          return;
        }

        setGlobalSSEState("reconnecting");
        // Exponential backoff: 1s, 2s, 4s, 8s... max 30s
        const delay = Math.min(1000 * Math.pow(2, this.retryCount - 1), 30000);
        this.reconnectTimer = setTimeout(() => {
          this.connect();
        }, delay);
      };

      const handleEvent = (topic: string) => (evt?: MessageEvent) => {
        try {
          this.invalidator.schedule(topic);
          let parsed: SSEEventPayload | null = null;
          if (evt?.data) {
            parsed = JSON.parse(evt.data) as SSEEventPayload;
          }
          if (parsed) {
            this.onEvent?.(parsed);
            if (topic === "delivery.stage") {
              emitDeliveryStage(parsed);
            }
          }
        } catch {
          // Ignore parsing or handling errors
        }
      };

      es.addEventListener("events.created", handleEvent("events.created"));
      es.addEventListener("outbox.changed", handleEvent("outbox.changed"));
      es.addEventListener("ai_review.changed", handleEvent("ai_review.changed"));
      es.addEventListener("work_items.changed", handleEvent("work_items.changed"));
      es.addEventListener("workflow_runs.changed", handleEvent("workflow_runs.changed"));
      es.addEventListener("security_alerts.changed", handleEvent("security_alerts.changed"));
      es.addEventListener("delivery.stage", handleEvent("delivery.stage"));
    } catch {
      // EventSource instantiation error
    }
  }
}

/**
 * React hook that connects to the server SSE event stream and automatically
 * invalidates TanStack Query caches with debouncing when events arrive.
 *
 * 依赖只取原始值：options 若按内联对象传入，把对象放进依赖数组会导致每次渲染重连。
 * onCircuitBreak 走 ref，既保持最新实现又不触发重连。
 */
export function useLiveEventStream(options?: SSEManagerOptions): void {
  const queryClient = useQueryClient();
  // onCircuitBreak / onEvent 走 ref 保持最新实现；options 对象本身不进依赖数组，
  // 避免调用方传内联对象时每次渲染都重连。
  const optionsRef = useRef(options);

  const url = options?.url ?? "/api/v1/events/stream";
  const maxRetries = options?.maxRetries ?? 4;
  const debounceMs = options?.debounceMs ?? 150;

  useEffect(() => {
    optionsRef.current = options;
  });

  useEffect(() => {
    const manager = new SSEManager(queryClient, {
      url,
      maxRetries,
      debounceMs,
      onCircuitBreak: () => optionsRef.current?.onCircuitBreak?.(),
      onEvent: (event) => optionsRef.current?.onEvent?.(event),
    });

    manager.start();

    return () => {
      manager.stop();
    };
  }, [queryClient, url, maxRetries, debounceMs]);
}
