import { LayoutGrid, List } from "lucide-react";
import type { ReactNode } from "react";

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
  return (
    <div className="rs-view-switch" role="group" aria-label={ariaLabel}>
      <button type="button" aria-pressed={value === "list"} onClick={() => onChange("list")}>
        <List size={14} aria-hidden="true" /> {listLabel}
      </button>
      <button type="button" aria-pressed={value === "cards"} onClick={() => onChange("cards")}>
        <LayoutGrid size={14} aria-hidden="true" /> {cardsLabel}
      </button>
    </div>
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
