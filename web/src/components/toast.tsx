import { AlertCircle, AlertTriangle, CheckCircle2, Info, X } from "lucide-react";
import { motion } from "motion/react";
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";

import { toApiError } from "../lib/api/errors";
import { SPRINGS } from "../lib/motion";

export type ToastTone = "success" | "info" | "warning" | "error";

export interface ToastAction {
  label: string;
  onClick: () => void | Promise<void>;
}

export interface ToastOptions {
  title?: string;
  durationMs?: number;
  action?: ToastAction;
}

export interface ToastEntry {
  id: string;
  tone: ToastTone;
  title?: string;
  message: string;
  durationMs: number;
  action?: ToastAction;
}

const MAX_TOASTS = 4;
let seq = 0;
let currentToasts: ToastEntry[] = [];
const listeners = new Set<() => void>();

function emitChange() {
  for (const listener of listeners) {
    listener();
  }
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

function getSnapshot(): ToastEntry[] {
  return currentToasts;
}

function pushToast(tone: ToastTone, message: string, options?: ToastOptions): string {
  const id = `rs-toast-${++seq}`;
  const defaultDuration = options?.action || tone === "error" ? 6000 : 4000;
  const durationMs = options?.durationMs ?? defaultDuration;
  const entry: ToastEntry = {
    id,
    tone,
    title: options?.title,
    message,
    durationMs,
    action: options?.action,
  };
  currentToasts = [...currentToasts.slice(-(MAX_TOASTS - 1)), entry];
  emitChange();
  return id;
}

export const toast = {
  success: (message: string, options?: ToastOptions) => pushToast("success", message, options),
  info: (message: string, options?: ToastOptions) => pushToast("info", message, options),
  warning: (message: string, options?: ToastOptions) => pushToast("warning", message, options),
  error: (message: string, options?: ToastOptions) => pushToast("error", message, options),
  dismiss: (id: string) => {
    const next = currentToasts.filter((item) => item.id !== id);
    if (next.length !== currentToasts.length) {
      currentToasts = next;
      emitChange();
    }
  },
  clear: () => {
    if (currentToasts.length > 0) {
      currentToasts = [];
      emitChange();
    }
  },
};

function ToastIcon({ tone }: { tone: ToastTone }) {
  if (tone === "success") return <CheckCircle2 size={17} aria-hidden="true" />;
  if (tone === "warning") return <AlertTriangle size={17} aria-hidden="true" />;
  if (tone === "error") return <AlertCircle size={17} aria-hidden="true" />;
  return <Info size={17} aria-hidden="true" />;
}

function ToastItem({ item }: { item: ToastEntry }) {
  const [paused, setPaused] = useState(false);
  const [actionBusy, setActionBusy] = useState(false);
  const remainingRef = useRef(item.durationMs);
  const startedAtRef = useRef(0);

  useEffect(() => {
    if (item.durationMs <= 0 || paused || actionBusy) {
      return;
    }
    startedAtRef.current = Date.now();
    const timer = window.setTimeout(() => {
      toast.dismiss(item.id);
    }, Math.max(0, remainingRef.current));

    return () => {
      window.clearTimeout(timer);
      const elapsed = Date.now() - startedAtRef.current;
      remainingRef.current = Math.max(0, remainingRef.current - elapsed);
    };
  }, [item.id, item.durationMs, paused, actionBusy]);

  async function handleActionClick() {
    if (!item.action || actionBusy) return;
    setActionBusy(true);
    try {
      await item.action.onClick();
      toast.dismiss(item.id);
    } catch (err) {
      toast.dismiss(item.id);
      toast.error(toApiError(err).message || "撤销操作失败");
    } finally {
      setActionBusy(false);
    }
  }

  const isAssertive = item.tone === "error" || item.tone === "warning";

  return (
    <motion.div
      layout="position"
      className="rs-toast"
      data-tone={item.tone}
      role={isAssertive ? "alert" : "status"}
      aria-live={isAssertive ? "assertive" : "polite"}
      initial={{ opacity: 0, y: 12, scale: 0.97 }}
      animate={{ opacity: 1, y: 0, scale: 1 }}
      transition={SPRINGS.panel}
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
      onFocusCapture={() => setPaused(true)}
      onBlurCapture={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
          setPaused(false);
        }
      }}
    >
      <span className="rs-toast__icon">
        <ToastIcon tone={item.tone} />
      </span>
      <div className="rs-toast__body">
        {item.title ? <strong className="rs-toast__title">{item.title}</strong> : null}
        <p className="rs-toast__message">{item.message}</p>
      </div>
      <div className="rs-toast__controls">
        {item.action ? (
          <button
            type="button"
            className="rs-toast__action"
            disabled={actionBusy}
            onClick={() => void handleActionClick()}
          >
            {actionBusy ? "处理中…" : item.action.label}
          </button>
        ) : null}
        <button
          type="button"
          className="rs-toast__close"
          aria-label="关闭通知"
          onClick={() => toast.dismiss(item.id)}
        >
          <X size={14} aria-hidden="true" />
        </button>
      </div>
    </motion.div>
  );
}

/** 全局通知视口：挂载在 AppProviders 中，通过 Portal 固定于页面右下角。 */
export function ToastViewport() {
  const toasts = useSyncExternalStore(subscribe, getSnapshot, getSnapshot);

  if (typeof document === "undefined") {
    return null;
  }

  return createPortal(
    <div className="rs-toast-viewport" aria-label="系统通知列表">
      {toasts.map((item) => (
        <ToastItem key={item.id} item={item} />
      ))}
    </div>,
    document.body,
  );
}
