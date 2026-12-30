import NumberFlow, { type Format } from "@number-flow/react";
import { useMemo } from "react";

import { NUMBER_FLOW_TIMINGS } from "../../lib/motion";

export interface AnimatedNumberProps {
  value: number;
  format?: Format;
  locales?: Intl.LocalesArgument;
  prefix?: string;
  suffix?: string;
  trend?: number | ((oldValue: number, value: number) => number);
  className?: string;
}

function canUseNumberFlow(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.customElements !== "undefined" &&
    typeof Element !== "undefined" &&
    typeof Element.prototype.animate === "function"
  );
}

/**
 * 逐位滚动数字（基于 @number-flow/react）：
 * - 现代浏览器使用 WAAPI 驱动数字滚动切换，前缀/百分号稳态对齐；
 * - jsdom 或缺少 WAAPI 的环境回退为 Intl 格式化文本，保证单测与可访问性稳定。
 */
export function AnimatedNumber({
  value,
  format,
  locales,
  prefix,
  suffix,
  trend,
  className,
}: AnimatedNumberProps) {
  const safeValue = Number.isFinite(value) ? value : 0;
  const supported = useMemo(() => canUseNumberFlow(), []);
  const combinedClass = className ? `rs-animated-number ${className}` : "rs-animated-number";

  if (!supported) {
    const formatted = new Intl.NumberFormat(locales, format).format(safeValue);
    return (
      <span className={combinedClass}>
        {prefix}
        {formatted}
        {suffix}
      </span>
    );
  }

  return (
    <NumberFlow
      value={safeValue}
      format={format}
      locales={locales}
      prefix={prefix}
      suffix={suffix}
      trend={trend}
      className={combinedClass}
      respectMotionPreference
      willChange
      transformTiming={NUMBER_FLOW_TIMINGS.transformTiming}
      spinTiming={NUMBER_FLOW_TIMINGS.spinTiming}
      opacityTiming={NUMBER_FLOW_TIMINGS.opacityTiming}
    />
  );
}
