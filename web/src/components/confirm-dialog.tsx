import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { X } from "lucide-react";

import { ApiError, toApiError } from "../lib/api/errors";
import { useModalLayer } from "../lib/use-modal-layer";
import { ErrorAlert } from "./error-alert";

export interface ConfirmDialogProps {
  open: boolean;
  title: string;
  message: ReactNode;
  confirmLabel: string;
  cancelLabel?: string;
  danger?: boolean;
  busy?: boolean;
  busyLabel?: string;
  /** 外部受控错误消息（如配合 mutate 使用时透传失败信息）。 */
  error?: string | null;
  /** 高危不可逆操作防误触：要求用户精确输入指定文本才可激活确认按钮。 */
  requireConfirmText?: string;
  requireConfirmLabel?: string;
  onConfirm: () => void | Promise<void>;
  onCancel: () => void;
}

/**
 * 样式化确认对话框：替代原生 window.confirm，通过 Portal 挂载并接入模态层栈。
 * - 支持异步 onConfirm：请求在途时自动锁死遮罩、× 按钮与 Escape；
 * - 异步失败时就近在对话框内展示 ErrorAlert，保持对话框打开；
 * - danger 模式下默认将焦点移至安全的「取消」按钮，并支持可选确认文本校验。
 */
export function ConfirmDialog({
  open,
  title,
  message,
  confirmLabel,
  cancelLabel = "取消",
  danger = false,
  busy = false,
  busyLabel,
  error,
  requireConfirmText,
  requireConfirmLabel,
  onConfirm,
  onCancel,
}: ConfirmDialogProps) {
  const titleId = useId();
  const descId = useId();
  const confirmInputId = useId();
  const [submitting, setSubmitting] = useState(false);
  const [internalError, setInternalError] = useState<string | null>(null);
  const [typedConfirm, setTypedConfirm] = useState("");
  const openRef = useRef(open);
  useEffect(() => {
    openRef.current = open;
  }, [open]);

  useEffect(() => {
    if (!open) {
      setSubmitting(false);
      setInternalError(null);
      setTypedConfirm("");
    }
  }, [open]);

  const isBusy = Boolean(busy || submitting);

  const panelRef = useModalLayer<HTMLDivElement>({
    open,
    onClose: () => {
      if (!isBusy) {
        onCancel();
      }
    },
    locked: isBusy,
    initialFocusSelector: danger ? ".confirm-dialog__cancel" : undefined,
  });

  if (!open || typeof document === "undefined") {
    return null;
  }

  const confirmTextMatches =
    !requireConfirmText || typedConfirm.trim() === requireConfirmText.trim();
  const displayedError = error || internalError;

  function handleConfirmClick() {
    if (isBusy || !confirmTextMatches) return;
    setInternalError(null);
    try {
      const result = onConfirm();
      if (result && typeof (result as Promise<void>).then === "function") {
        setSubmitting(true);
        void Promise.resolve(result)
          .catch((err) => {
            if (openRef.current) {
              const msg =
                err instanceof ApiError
                  ? err.message
                  : err instanceof Error && err.message
                    ? err.message
                    : toApiError(err).message;
              setInternalError(msg || "操作失败，请稍后重试。");
            }
          })
          .finally(() => {
            if (openRef.current) {
              setSubmitting(false);
            }
          });
      }
    } catch (err) {
      if (openRef.current) {
        const msg =
          err instanceof ApiError
            ? err.message
            : err instanceof Error && err.message
              ? err.message
              : toApiError(err).message;
        setInternalError(msg || "操作失败，请稍后重试。");
      }
    }
  }

  return createPortal(
    <div
      className="dialog-overlay"
      onClick={() => {
        if (!isBusy) onCancel();
      }}
      role="presentation"
    >
      <div
        ref={panelRef}
        className="confirm-dialog"
        role="dialog"
        aria-modal="true"
        aria-label={title}
        aria-labelledby={titleId}
        aria-describedby={descId}
        tabIndex={-1}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="confirm-dialog__header">
          <h2 id={titleId}>{title}</h2>
          <button
            className="quiet-button quiet-button--icon"
            type="button"
            onClick={() => {
              if (!isBusy) onCancel();
            }}
            disabled={isBusy}
            aria-label="关闭"
          >
            <X size={16} aria-hidden="true" />
          </button>
        </div>

        <div id={descId} className="confirm-dialog__body">
          {message}
          {requireConfirmText ? (
            <div className="confirm-dialog__confirm-input">
              <label htmlFor={confirmInputId}>
                {requireConfirmLabel || `请输入「${requireConfirmText}」以确认操作`}
              </label>
              <input
                id={confirmInputId}
                type="text"
                value={typedConfirm}
                disabled={isBusy}
                autoComplete="off"
                placeholder={requireConfirmText}
                onChange={(e) => setTypedConfirm(e.target.value)}
              />
            </div>
          ) : null}
        </div>

        {displayedError ? (
          <ErrorAlert title="操作失败" message={displayedError} />
        ) : null}

        <div className="confirm-dialog__actions">
          <button
            className="secondary-button confirm-dialog__cancel"
            type="button"
            onClick={() => {
              if (!isBusy) onCancel();
            }}
            disabled={isBusy}
          >
            {cancelLabel}
          </button>
          <button
            className={danger ? "primary-button primary-button--danger" : "primary-button"}
            type="button"
            onClick={handleConfirmClick}
            disabled={isBusy || !confirmTextMatches}
          >
            {isBusy && busyLabel ? busyLabel : confirmLabel}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}
