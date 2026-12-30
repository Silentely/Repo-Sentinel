import { Loader2, PauseCircle, PlayCircle, Power } from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import type { ReactNode } from "react";

import { TRANSITIONS } from "../../lib/motion";

export interface SegmentedActionItem {
  key: string;
  label: string;
  ariaLabel?: string;
  icon?: ReactNode;
  accent?: boolean;
  disabled?: boolean;
  title?: string;
  onClick: () => void;
}

export interface SegmentedActionsProps {
  items: SegmentedActionItem[];
  className?: string;
}

export function SegmentedActions({ items, className }: SegmentedActionsProps) {
  return (
    <div className={className ? `rs-segmented-group ${className}` : "rs-segmented-group"}>
      {items.map((item) => (
        <button
          key={item.key}
          type="button"
          className={item.accent ? "rs-seg-btn rs-seg-btn--accent" : "rs-seg-btn"}
          title={item.title}
          aria-label={item.ariaLabel}
          disabled={item.disabled}
          onClick={item.onClick}
        >
          {item.icon}
          {item.label}
        </button>
      ))}
    </div>
  );
}

export interface EnableDisableButtonProps {
  disabledState: boolean;
  pending?: boolean;
  variant?: "icon" | "button";
  enableLabel?: string;
  disableLabel?: string;
  ariaLabel?: string;
  className?: string;
  onToggle: () => void;
}

export function EnableDisableButton({
  disabledState,
  pending,
  variant = "button",
  enableLabel = "恢复",
  disableLabel = "停用",
  ariaLabel,
  className,
  onToggle,
}: EnableDisableButtonProps) {
  if (variant === "icon") {
    return (
      <motion.button
        type="button"
        className={`rs-power-btn ${disabledState ? "is-off" : "is-on"}${className ? ` ${className}` : ""}`}
        title={disabledState ? enableLabel : disableLabel}
        aria-label={ariaLabel ?? (disabledState ? enableLabel : disableLabel)}
        disabled={pending}
        whileTap={pending ? undefined : { scale: 0.92 }}
        transition={TRANSITIONS.snap}
        onClick={onToggle}
      >
        <span className="rs-action-btn__icon" aria-hidden="true" style={{ width: 14, height: 14 }}>
          <AnimatePresence initial={false}>
            {pending ? (
              <motion.span
                key="pending"
                className="rs-action-btn__glyph"
                initial={{ opacity: 0, scale: 0.6 }}
                animate={{ opacity: 1, scale: 1 }}
                exit={{ opacity: 0, scale: 0.6 }}
                transition={TRANSITIONS.snap}
              >
                <Loader2 size={14} className="rs-spin" />
              </motion.span>
            ) : (
              <motion.span
                key={disabledState ? "off" : "on"}
                className="rs-action-btn__glyph"
                initial={{ opacity: 0, scale: 0.7 }}
                animate={{ opacity: 1, scale: 1 }}
                exit={{ opacity: 0, scale: 0.7 }}
                transition={TRANSITIONS.tactile}
              >
                <Power size={14} />
              </motion.span>
            )}
          </AnimatePresence>
        </span>
      </motion.button>
    );
  }

  return disabledState ? (
    <button
      type="button"
      className={className ? `secondary-button ${className}` : "secondary-button"}
      aria-label={ariaLabel}
      disabled={pending}
      onClick={onToggle}
    >
      <PlayCircle size={14} aria-hidden="true" /> {enableLabel}
    </button>
  ) : (
    <button
      type="button"
      className={className ? `quiet-button ${className}` : "quiet-button"}
      aria-label={ariaLabel}
      disabled={pending}
      onClick={onToggle}
    >
      <PauseCircle size={13} aria-hidden="true" /> {disableLabel}
    </button>
  );
}
