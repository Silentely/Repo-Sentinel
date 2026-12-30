import { LayoutGrid, List } from "lucide-react";
import { LayoutGroup, motion } from "motion/react";
import { useId, type ReactNode } from "react";

import { SPRINGS } from "../../lib/motion";

export interface FilterToolbarProps {
  children: ReactNode;
  className?: string;
}

export function FilterToolbar({ children, className }: FilterToolbarProps) {
  return <div className={className ? `rs-toolbar rs-filter-bar ${className}` : "rs-toolbar rs-filter-bar"}>{children}</div>;
}

export interface AccountOption {
  value: string | number;
  label: string;
}

export interface AccountSelectorProps {
  value: string;
  onChange: (value: string) => void;
  options: AccountOption[];
  placeholder?: string;
  ariaLabel?: string;
  disabled?: boolean;
}

export function AccountSelector({
  value,
  onChange,
  options,
  placeholder = "全部账户与组织",
  ariaLabel = "所属账户",
  disabled,
}: AccountSelectorProps) {
  return (
    <select aria-label={ariaLabel} value={value} onChange={(event) => onChange(event.target.value)} disabled={disabled}>
      <option value="">{placeholder}</option>
      {options.map((option) => (
        <option key={option.value} value={option.value}>
          {option.label}
        </option>
      ))}
    </select>
  );
}

export interface RepositoryOption {
  value: string | number;
  label: string;
}

export interface RepositorySelectorProps {
  value: string;
  onChange: (value: string) => void;
  options: RepositoryOption[];
  placeholder?: string;
  ariaLabel?: string;
  disabled?: boolean;
}

export function RepositorySelector({
  value,
  onChange,
  options,
  placeholder = "全部仓库",
  ariaLabel = "选择仓库",
  disabled,
}: RepositorySelectorProps) {
  return (
    <select aria-label={ariaLabel} value={value} onChange={(event) => onChange(event.target.value)} disabled={disabled}>
      <option value="">{placeholder}</option>
      {options.map((option) => (
        <option key={option.value} value={option.value}>
          {option.label}
        </option>
      ))}
    </select>
  );
}

export type ViewMode = "list" | "cards";

export interface ViewModeSwitchProps {
  value: ViewMode;
  onChange: (next: ViewMode) => void;
  ariaLabel?: string;
  listLabel?: string;
  cardsLabel?: string;
}

export function ViewModeSwitch({
  value,
  onChange,
  ariaLabel = "视图切换",
  listLabel = "列表",
  cardsLabel = "卡片",
}: ViewModeSwitchProps) {
  const switchId = useId();
  return (
    <LayoutGroup id={switchId}>
      <div className="rs-view-switch" role="group" aria-label={ariaLabel}>
        <button type="button" aria-pressed={value === "list"} onClick={() => onChange("list")}>
          {value === "list" ? (
            <motion.span
              layoutId="rs-view-switch-pill"
              className="rs-view-switch__pill"
              aria-hidden="true"
              transition={SPRINGS.snappy}
            />
          ) : null}
          <span className="rs-view-switch__content">
            <List size={14} aria-hidden="true" /> {listLabel}
          </span>
        </button>
        <button type="button" aria-pressed={value === "cards"} onClick={() => onChange("cards")}>
          {value === "cards" ? (
            <motion.span
              layoutId="rs-view-switch-pill"
              className="rs-view-switch__pill"
              aria-hidden="true"
              transition={SPRINGS.snappy}
            />
          ) : null}
          <span className="rs-view-switch__content">
            <LayoutGrid size={14} aria-hidden="true" /> {cardsLabel}
          </span>
        </button>
      </div>
    </LayoutGroup>
  );
}

export interface BatchActionBarProps {
  countLabel: ReactNode;
  children: ReactNode;
  className?: string;
}

export function BatchActionBar({ countLabel, children, className }: BatchActionBarProps) {
  return (
    <div className={className ? `rs-toolbar rs-batch-bar ${className}` : "rs-toolbar rs-batch-bar"} aria-live="polite">
      <strong className="rs-batch-bar__count">{countLabel}</strong>
      <div className="rs-batch-bar__actions">{children}</div>
    </div>
  );
}
