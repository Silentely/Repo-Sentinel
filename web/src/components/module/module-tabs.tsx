import type { ReactNode } from "react";

export interface ModuleTabItem<T extends string = string> {
  key: T;
  label: string;
}

export interface ModuleTabsProps<T extends string = string> {
  items: readonly ModuleTabItem<T>[];
  activeKey: T;
  onChange: (key: T) => void;
  ariaLabel: string;
  trailing?: ReactNode;
  className?: string;
}

export function ModuleTabs<T extends string = string>({
  items,
  activeKey,
  onChange,
  ariaLabel,
  trailing,
  className,
}: ModuleTabsProps<T>) {
  return (
    <div className={className ? `rs-tabbar ${className}` : "rs-tabbar"}>
      <nav aria-label={ariaLabel}>
        {items.map((item) => (
          <button
            type="button"
            key={item.key}
            aria-pressed={activeKey === item.key}
            onClick={() => onChange(item.key)}
          >
            {item.label}
          </button>
        ))}
      </nav>
      {trailing}
    </div>
  );
}

export interface ModuleStatusIndicatorProps {
  active: boolean;
  label: string;
  className?: string;
}

export function ModuleStatusIndicator({ active, label, className }: ModuleStatusIndicatorProps) {
  return (
    <span
      className={className ? `rs-beacon ${className}` : "rs-beacon"}
      data-active={active ? "true" : "false"}
    >
      <span className="rs-beacon__dot" aria-hidden="true" />
      {label}
    </span>
  );
}
