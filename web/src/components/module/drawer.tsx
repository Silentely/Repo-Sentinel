import { ChevronLeft, ChevronRight, X } from "lucide-react";
import { motion } from "motion/react";
import { useCallback, useEffect, useState, type KeyboardEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";

import { SPRINGS, TRANSITIONS } from "../../lib/motion";
import { useModalLayer } from "../../lib/use-modal-layer";
import { ConfirmDialog } from "../confirm-dialog";

export interface DrawerNavigationProps {
  hasPrev: boolean;
  hasNext: boolean;
  onPrev: () => void;
  onNext: () => void;
  positionLabel?: string;
}

export interface DrawerBaseProps {
  open: boolean;
  ariaLabel: string;
  eyebrow?: string;
  title: string;
  subtitle?: ReactNode;
  closeLabel?: string;
  size?: "sm" | "md" | "lg";
  footer?: ReactNode;
  headerActions?: ReactNode;
  navigation?: DrawerNavigationProps;
  /** 表单存在未保存修改时开启：拦截遮罩点击、Escape 与右上角关闭按钮并弹出确认框。 */
  dirty?: boolean;
  /** 异步保存/删除进行中时锁死关闭路径，避免误关导致状态不一致。 */
  busy?: boolean;
  onClose: () => void;
  bodyKey?: string;
  className?: string;
  children: ReactNode;
}

function SlideOverDrawer({
  open,
  ariaLabel,
  eyebrow,
  title,
  subtitle,
  closeLabel = "关闭面板",
  size = "md",
  footer,
  headerActions,
  navigation,
  dirty = false,
  busy = false,
  onClose,
  bodyKey,
  className,
  children,
}: DrawerBaseProps) {
  const [confirmDiscardOpen, setConfirmDiscardOpen] = useState(false);

  useEffect(() => {
    if (!open || !dirty) {
      setConfirmDiscardOpen(false);
    }
  }, [open, dirty]);

  const requestClose = useCallback(() => {
    if (busy) return;
    if (dirty) {
      setConfirmDiscardOpen(true);
      return;
    }
    onClose();
  }, [busy, dirty, onClose]);

  const panelRef = useModalLayer<HTMLDivElement>({
    open,
    onClose: requestClose,
    locked: busy,
  });

  if (typeof document === "undefined") {
    return null;
  }

  function handleKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (!navigation || confirmDiscardOpen) return;
    const target = event.target as HTMLElement | null;
    if (
      target &&
      (target.tagName === "INPUT" ||
        target.tagName === "TEXTAREA" ||
        target.tagName === "SELECT" ||
        target.isContentEditable)
    ) {
      return;
    }
    if (event.altKey && event.key === "ArrowUp" && navigation.hasPrev) {
      event.preventDefault();
      navigation.onPrev();
    } else if (event.altKey && event.key === "ArrowDown" && navigation.hasNext) {
      event.preventDefault();
      navigation.onNext();
    }
  }

  const sizeClass = `rs-drawer--${size}`;
  const drawerClass = ["rs-drawer", sizeClass, className ?? ""].filter(Boolean).join(" ");

  return createPortal(
    <>
      {open ? (
        <motion.div
          key="rs-drawer-overlay"
          className="rs-drawer-overlay"
          onClick={requestClose}
          role="presentation"
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          transition={TRANSITIONS.enter}
        >
          <motion.div
            ref={panelRef}
            className={drawerClass}
            role="dialog"
            aria-modal="true"
            aria-label={ariaLabel}
            tabIndex={-1}
            onClick={(event) => event.stopPropagation()}
            onKeyDown={handleKeyDown}
            initial={{ x: 28, opacity: 0 }}
            animate={{ x: 0, opacity: 1 }}
            transition={SPRINGS.panel}
          >
            <div className="rs-drawer__header">
              <div className="rs-drawer__header-title">
                {eyebrow ? <span className="rs-eyebrow">{eyebrow}</span> : null}
                <h2>{title}</h2>
                {subtitle ? <p className="rs-mono rs-muted">{subtitle}</p> : null}
              </div>
              <div className="rs-drawer__header-actions">
                {navigation ? (
                  <div className="rs-drawer__nav" role="group" aria-label="抽屉项切换">
                    <button
                      type="button"
                      className="quiet-button quiet-button--icon"
                      aria-label="上一条"
                      title="上一条 (Alt+↑)"
                      disabled={!navigation.hasPrev}
                      onClick={navigation.onPrev}
                    >
                      <ChevronLeft size={16} aria-hidden="true" />
                    </button>
                    {navigation.positionLabel ? (
                      <span className="rs-drawer__nav-pos">{navigation.positionLabel}</span>
                    ) : null}
                    <button
                      type="button"
                      className="quiet-button quiet-button--icon"
                      aria-label="下一条"
                      title="下一条 (Alt+↓)"
                      disabled={!navigation.hasNext}
                      onClick={navigation.onNext}
                    >
                      <ChevronRight size={16} aria-hidden="true" />
                    </button>
                  </div>
                ) : null}
                {headerActions}
                <button
                  type="button"
                  className="quiet-button quiet-button--icon"
                  aria-label={closeLabel}
                  disabled={busy}
                  onClick={requestClose}
                >
                  <X size={18} aria-hidden="true" />
                </button>
              </div>
            </div>

            <div className="rs-drawer__body rs-stack" key={bodyKey}>
              {children}
            </div>

            {footer ? <div className="rs-drawer__footer">{footer}</div> : null}
          </motion.div>
        </motion.div>
      ) : null}

      <ConfirmDialog
        open={confirmDiscardOpen}
        title="放弃未保存的修改？"
        message="当前表单有尚未保存的更改，关闭后修改内容将会丢失。"
        confirmLabel="放弃修改"
        cancelLabel="继续编辑"
        danger
        onConfirm={() => {
          setConfirmDiscardOpen(false);
          onClose();
        }}
        onCancel={() => setConfirmDiscardOpen(false)}
      />
    </>,
    document.body,
  );
}

export function buildDrawerNavigation<T>(
  items: readonly T[],
  currentId: string | null | undefined,
  getId: (item: T) => string,
  onSelect: (id: string) => void,
): DrawerNavigationProps | undefined {
  if (!currentId || items.length <= 1) {
    return undefined;
  }
  const idx = items.findIndex((item) => getId(item) === currentId);
  if (idx < 0) {
    return undefined;
  }
  return {
    hasPrev: idx > 0,
    hasNext: idx < items.length - 1,
    positionLabel: `${idx + 1} / ${items.length}`,
    onPrev: () => {
      const prev = items[idx - 1];
      if (prev) onSelect(getId(prev));
    },
    onNext: () => {
      const next = items[idx + 1];
      if (next) onSelect(getId(next));
    },
  };
}

export function ConfigurationDrawer(props: DrawerBaseProps) {
  return <SlideOverDrawer {...props} />;
}

export function DetailDrawer(props: DrawerBaseProps) {
  return <SlideOverDrawer {...props} />;
}
