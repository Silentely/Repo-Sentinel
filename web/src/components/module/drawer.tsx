import { X } from "lucide-react";
import type { ReactNode } from "react";

import { useModalLayer } from "../../lib/use-modal-layer";

export interface DrawerBaseProps {
  open: boolean;
  ariaLabel: string;
  eyebrow?: string;
  title: string;
  subtitle?: ReactNode;
  closeLabel?: string;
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
  onClose,
  bodyKey,
  className,
  children,
}: DrawerBaseProps) {
  const panelRef = useModalLayer<HTMLDivElement>({ open, onClose });

  if (!open) {
    return null;
  }

  return (
    <div className="rs-drawer-overlay" onClick={onClose} role="presentation">
      <div
        ref={panelRef}
        className={className ? `rs-drawer ${className}` : "rs-drawer"}
        role="dialog"
        aria-modal="true"
        aria-label={ariaLabel}
        tabIndex={-1}
        onClick={(event) => event.stopPropagation()}
      >
        <div className="rs-drawer__header">
          <div>
            {eyebrow ? <span className="rs-eyebrow">{eyebrow}</span> : null}
            <h2>{title}</h2>
            {subtitle ? <p className="rs-mono rs-muted">{subtitle}</p> : null}
          </div>
          <button type="button" className="quiet-button quiet-button--icon" aria-label={closeLabel} onClick={onClose}>
            <X size={18} aria-hidden="true" />
          </button>
        </div>
        <div className="rs-drawer__body rs-stack" key={bodyKey}>
          {children}
        </div>
      </div>
    </div>
  );
}

export function ConfigurationDrawer(props: DrawerBaseProps) {
  return <SlideOverDrawer {...props} />;
}

export function DetailDrawer(props: DrawerBaseProps) {
  return <SlideOverDrawer {...props} />;
}
