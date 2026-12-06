import { PauseCircle, PlayCircle, Power } from "lucide-react";
import type { ReactNode } from "react";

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
      <button
        type="button"
        className={`rs-power-btn ${disabledState ? "is-off" : "is-on"}${className ? ` ${className}` : ""}`}
        title={disabledState ? enableLabel : disableLabel}
        aria-label={ariaLabel ?? (disabledState ? enableLabel : disableLabel)}
        disabled={pending}
        onClick={onToggle}
      >
        <Power size={14} aria-hidden="true" />
      </button>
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
