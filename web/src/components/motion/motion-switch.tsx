import { motion } from "motion/react";
import type { ReactNode } from "react";

import { SPRINGS } from "../../lib/motion";

export interface MotionSwitchProps {
  id?: string;
  checked: boolean;
  disabled?: boolean;
  onChange: (checked: boolean) => void;
  label: ReactNode;
  description?: ReactNode;
  className?: string;
}

/**
 * 弹簧回弹开关（Animate UI 风格）：
 * - 内部保留真实 <input type="checkbox">，兼容读屏软件、键盘空格切换与 Testing Library role 查询；
 * - 视觉滑块使用 Motion layout + 高阻尼弹簧过渡，提供干脆利落的器物级拨动反馈。
 */
export function MotionSwitch({
  id,
  checked,
  disabled = false,
  onChange,
  label,
  description,
  className,
}: MotionSwitchProps) {
  const rootClass = [
    "rs-motion-switch",
    checked ? "is-checked" : "",
    disabled ? "is-disabled" : "",
    className ?? "",
  ]
    .filter(Boolean)
    .join(" ");

  return (
    <label className={rootClass} htmlFor={id}>
      <input
        id={id}
        type="checkbox"
        className="rs-motion-switch__input"
        checked={checked}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span className="rs-motion-switch__track" aria-hidden="true">
        <motion.span
          className="rs-motion-switch__thumb"
          layout
          transition={SPRINGS.snappy}
        >
          <span className="rs-motion-switch__dot" />
        </motion.span>
      </span>
      <span className="rs-motion-switch__content">
        <span className="rs-motion-switch__label">{label}</span>
        {description ? <span className="rs-motion-switch__desc">{description}</span> : null}
      </span>
    </label>
  );
}
