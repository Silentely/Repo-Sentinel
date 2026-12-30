import { AnimatePresence, motion, type HTMLMotionProps } from "motion/react";
import { AlertCircle, Check, Loader2 } from "lucide-react";
import type { ReactNode } from "react";

import { TRANSITIONS } from "../../lib/motion";

export type ActionButtonStatus = "idle" | "pending" | "success" | "error";

export interface ActionFeedbackButtonProps
  extends Omit<HTMLMotionProps<"button">, "children"> {
  status?: ActionButtonStatus;
  icon?: ReactNode;
  idleLabel: ReactNode;
  pendingLabel?: ReactNode;
  successLabel?: ReactNode;
  errorLabel?: ReactNode;
  iconSize?: number;
}

/**
 * 带等待/完成/失败态的反馈按钮（Animate UI 风格）：
 * - 固定尺寸图标槽位，图标切换始终稳稳居中不偏移；
 * - pending 状态自动禁用防重复提交，success/error 以轻回弹微动画给出明确确认。
 */
export function ActionFeedbackButton({
  status = "idle",
  icon,
  idleLabel,
  pendingLabel = "处理中…",
  successLabel = "已完成",
  errorLabel = "操作失败",
  iconSize = 14,
  disabled,
  className,
  type = "button",
  ...rest
}: ActionFeedbackButtonProps) {
  const isPending = status === "pending";
  const isDisabled = Boolean(disabled || isPending);

  const activeLabel =
    status === "pending"
      ? pendingLabel
      : status === "success"
        ? successLabel
        : status === "error"
          ? errorLabel
          : idleLabel;

  const hasIconSlot = Boolean(icon) || status !== "idle";

  return (
    <motion.button
      type={type}
      className={className ? `rs-action-btn ${className}` : "rs-action-btn"}
      data-status={status}
      disabled={isDisabled}
      whileTap={isDisabled ? undefined : { scale: 0.98 }}
      transition={TRANSITIONS.snap}
      {...rest}
    >
      {hasIconSlot ? (
        <span
          className="rs-action-btn__icon"
          aria-hidden="true"
          style={{ width: iconSize, height: iconSize }}
        >
          <AnimatePresence initial={false}>
            {status === "pending" ? (
              <motion.span
                key="pending"
                className="rs-action-btn__glyph"
                initial={{ opacity: 0, scale: 0.6 }}
                animate={{ opacity: 1, scale: 1 }}
                exit={{ opacity: 0, scale: 0.6 }}
                transition={TRANSITIONS.snap}
              >
                <Loader2 size={iconSize} className="rs-spin" />
              </motion.span>
            ) : status === "success" ? (
              <motion.span
                key="success"
                className="rs-action-btn__glyph"
                initial={{ opacity: 0, scale: 0.5, rotate: -15 }}
                animate={{ opacity: 1, scale: 1, rotate: 0 }}
                exit={{ opacity: 0, scale: 0.6 }}
                transition={TRANSITIONS.tactile}
              >
                <Check size={iconSize} />
              </motion.span>
            ) : status === "error" ? (
              <motion.span
                key="error"
                className="rs-action-btn__glyph"
                initial={{ opacity: 0, scale: 0.6 }}
                animate={{ opacity: 1, scale: 1 }}
                exit={{ opacity: 0, scale: 0.6 }}
                transition={TRANSITIONS.snap}
              >
                <AlertCircle size={iconSize} />
              </motion.span>
            ) : (
              <motion.span
                key="idle"
                className="rs-action-btn__glyph"
                initial={{ opacity: 0, scale: 0.75 }}
                animate={{ opacity: 1, scale: 1 }}
                exit={{ opacity: 0, scale: 0.75 }}
                transition={TRANSITIONS.snap}
              >
                {icon}
              </motion.span>
            )}
          </AnimatePresence>
        </span>
      ) : null}
      <span>{activeLabel}</span>
    </motion.button>
  );
}
