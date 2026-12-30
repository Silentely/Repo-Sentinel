import { AnimatePresence, motion } from "motion/react";
import { Check, Copy, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import { TRANSITIONS } from "../../lib/motion";
import { useCopyFeedback } from "../../lib/use-copy-feedback";

interface CopyButtonBaseProps {
  idleLabel?: string;
  copiedLabel?: string;
  failedLabel?: string;
  ariaLabel?: string;
  compact?: boolean;
  iconSize?: number;
  className?: string;
  disabled?: boolean;
  title?: string;
}

export type CopyButtonProps = CopyButtonBaseProps &
  (
    | { text: string; copied?: never; failed?: never; onCopy?: never }
    | { text?: never; copied?: boolean; failed?: boolean; onCopy: () => void | Promise<void> }
  );

/**
 * 复制微交互按钮（Magic UI 风格）：
 * - 固定宽高图标容器，Copy / Check / X 以微过冲回弹平滑切换，不引发按钮宽度抖动；
 * - 支持传入 text 自管理剪贴板状态，也支持外部传入 copied/failed/onCopy 受控模式；
 * - 保留 quiet-button 语义类名以契合 Watchtower Ledger 按钮规范。
 */
export function CopyButton({
  text,
  copied,
  failed,
  onCopy,
  idleLabel = "复制",
  copiedLabel = "已复制",
  failedLabel = "复制失败",
  ariaLabel,
  compact = false,
  iconSize = 13,
  className,
  disabled = false,
  title,
}: CopyButtonProps) {
  const internal = useCopyFeedback();
  const [controlledFailed, setControlledFailed] = useState(false);
  const failTimerRef = useRef<number | null>(null);
  const controlledSeqRef = useRef(0);

  useEffect(() => {
    return () => {
      // 卸载后在途 onCopy 拒绝不再写入状态或重新设置定时器。
      controlledSeqRef.current += 1;
      if (failTimerRef.current !== null) {
        window.clearTimeout(failTimerRef.current);
        failTimerRef.current = null;
      }
    };
  }, []);

  useEffect(() => {
    if (copied && controlledFailed) {
      setControlledFailed(false);
      if (failTimerRef.current !== null) {
        window.clearTimeout(failTimerRef.current);
        failTimerRef.current = null;
      }
    }
  }, [copied, controlledFailed]);

  const isControlled = text === undefined;
  const isCopied = isControlled ? Boolean(copied) : internal.isCopied("self");
  const isFailed = isControlled ? Boolean(failed || (!copied && controlledFailed)) : internal.isFailed("self");
  const state = isCopied ? "copied" : isFailed ? "failed" : "idle";

  const label = isCopied ? copiedLabel : isFailed ? failedLabel : idleLabel;
  const classes = [
    "quiet-button",
    compact ? "quiet-button--compact" : "",
    "rs-copy-btn",
    className ?? "",
  ]
    .filter(Boolean)
    .join(" ");

  function markControlledFailed(seq: number) {
    if (seq !== controlledSeqRef.current) return;
    setControlledFailed(true);
    failTimerRef.current = window.setTimeout(() => {
      setControlledFailed(false);
      failTimerRef.current = null;
    }, 2200);
  }

  function handleClick() {
    if (disabled) return;
    if (isControlled) {
      const seq = ++controlledSeqRef.current;
      if (failTimerRef.current !== null) {
        window.clearTimeout(failTimerRef.current);
        failTimerRef.current = null;
      }
      setControlledFailed(false);
      try {
        const result = onCopy?.();
        if (result && typeof (result as PromiseLike<void>).then === "function") {
          void Promise.resolve(result).catch(() => markControlledFailed(seq));
        }
      } catch {
        markControlledFailed(seq);
      }
      return;
    }
    void internal.copy("self", text);
  }

  return (
    <motion.button
      type="button"
      className={classes}
      data-copy-state={state}
      disabled={disabled}
      title={title}
      aria-label={ariaLabel}
      aria-live="polite"
      whileTap={disabled ? undefined : { scale: 0.97 }}
      transition={TRANSITIONS.snap}
      onClick={handleClick}
    >
      <span className="rs-copy-btn__icon" aria-hidden="true" style={{ width: iconSize, height: iconSize }}>
        <AnimatePresence initial={false}>
          {isCopied ? (
            <motion.span
              key="copied"
              className="rs-copy-btn__glyph"
              initial={{ opacity: 0, scale: 0.5, rotate: -18 }}
              animate={{ opacity: 1, scale: 1, rotate: 0 }}
              exit={{ opacity: 0, scale: 0.6 }}
              transition={TRANSITIONS.tactile}
            >
              <Check size={iconSize} />
            </motion.span>
          ) : isFailed ? (
            <motion.span
              key="failed"
              className="rs-copy-btn__glyph"
              initial={{ opacity: 0, scale: 0.5 }}
              animate={{ opacity: 1, scale: 1 }}
              exit={{ opacity: 0, scale: 0.6 }}
              transition={TRANSITIONS.snap}
            >
              <X size={iconSize} />
            </motion.span>
          ) : (
            <motion.span
              key="idle"
              className="rs-copy-btn__glyph"
              initial={{ opacity: 0, scale: 0.7 }}
              animate={{ opacity: 1, scale: 1 }}
              exit={{ opacity: 0, scale: 0.7 }}
              transition={TRANSITIONS.snap}
            >
              <Copy size={iconSize} />
            </motion.span>
          )}
        </AnimatePresence>
      </span>
      {label ? <span>{label}</span> : null}
    </motion.button>
  );
}
