import { LayoutGroup, motion } from "motion/react";
import { useId, type ReactNode } from "react";

import { SPRINGS } from "../../lib/motion";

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
  const tabsId = useId();
  return (
    <div className={className ? `rs-tabbar ${className}` : "rs-tabbar"}>
      <LayoutGroup id={tabsId}>
        <nav aria-label={ariaLabel}>
          {items.map((item) => {
            const active = activeKey === item.key;
            return (
              <button
                type="button"
                key={item.key}
                aria-pressed={active}
                onClick={() => onChange(item.key)}
              >
                {active ? (
                  <motion.span
                    layoutId="rs-module-tab-pill"
                    className="rs-tabbar__pill"
                    aria-hidden="true"
                    transition={SPRINGS.snappy}
                  />
                ) : null}
                <span className="rs-tabbar__label">{item.label}</span>
              </button>
            );
          })}
        </nav>
      </LayoutGroup>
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
