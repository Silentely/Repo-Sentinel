import { motion } from "motion/react";

import { BEZIER_TUPLES, TRANSITIONS, usePrefersReducedMotion } from "../../lib/motion";
import { AnimatedNumber } from "./animated-number";

export type ProgressTone = "accent" | "success" | "warning" | "danger";

function normalizeProgress(value: number, max: number) {
  const safeMax = Number.isFinite(max) && max > 0 ? max : 0;
  const finiteValue = Number.isFinite(value) ? value : 0;
  const clamped = safeMax > 0 ? Math.min(safeMax, Math.max(0, finiteValue)) : 0;
  const ratio = safeMax > 0 ? clamped / safeMax : 0;
  const percent = Math.round(ratio * 100);
  return { safeMax, clamped, ratio, percent };
}

export interface ProgressRingProps {
  value: number;
  max: number;
  size?: number;
  strokeWidth?: number;
  showPercent?: boolean;
  tone?: ProgressTone;
  ariaLabel?: string;
  decorative?: boolean;
  className?: string;
}

/**
 * 环形进度指示器：SVG 进度弧缓动平滑推进，中心搭配 NumberFlow 逐位滚动百分比。
 */
export function ProgressRing({
  value,
  max,
  size = 40,
  strokeWidth = 3.5,
  showPercent = true,
  tone = "accent",
  ariaLabel,
  decorative = false,
  className,
}: ProgressRingProps) {
  const reducedMotion = usePrefersReducedMotion();
  const { ratio, percent } = normalizeProgress(value, max);

  const radius = Math.max(1, (size - strokeWidth) / 2);
  const circumference = 2 * Math.PI * radius;
  const dashOffset = circumference * (1 - ratio);

  const a11yProps = decorative
    ? { "aria-hidden": true as const }
    : {
        role: "progressbar" as const,
        "aria-valuenow": percent,
        "aria-valuemin": 0,
        "aria-valuemax": 100,
        "aria-label": ariaLabel ?? `进度 ${percent}%`,
      };

  return (
    <span
      className={className ? `rs-progress-ring ${className}` : "rs-progress-ring"}
      data-tone={tone}
      style={{ width: size, height: size }}
      {...a11yProps}
    >
      <svg
        width={size}
        height={size}
        viewBox={`0 0 ${size} ${size}`}
        className="rs-progress-ring__svg"
        aria-hidden="true"
      >
        <circle
          cx={size / 2}
          cy={size / 2}
          r={radius}
          fill="none"
          strokeWidth={strokeWidth}
          className="rs-progress-ring__track"
        />
        <motion.circle
          cx={size / 2}
          cy={size / 2}
          r={radius}
          fill="none"
          strokeWidth={strokeWidth}
          strokeLinecap="round"
          strokeDasharray={circumference}
          initial={false}
          animate={{ strokeDashoffset: dashOffset }}
          transition={reducedMotion ? { duration: 0 } : { duration: 0.42, ease: BEZIER_TUPLES.enter }}
          className="rs-progress-ring__arc"
        />
      </svg>
      {showPercent ? (
        <span className="rs-progress-ring__label" aria-hidden="true">
          <AnimatedNumber value={percent} suffix="%" className="rs-progress-ring__value" />
        </span>
      ) : null}
    </span>
  );
}

export interface AnimatedProgressBarProps {
  value: number;
  max: number;
  ariaLabel: string;
  active?: boolean;
  tone?: ProgressTone;
  className?: string;
}

/**
 * 线性动态进度条：平滑贝塞尔填充 + 运行中极克制微光扫掠（Magic UI 风格微交互）。
 */
export function AnimatedProgressBar({
  value,
  max,
  ariaLabel,
  active = false,
  tone = "accent",
  className,
}: AnimatedProgressBarProps) {
  const reducedMotion = usePrefersReducedMotion();
  const { safeMax, clamped, percent } = normalizeProgress(value, max);
  const showShimmer = !reducedMotion && active && percent > 0 && percent < 100;

  return (
    <div
      className={className ? `rs-progress-bar ${className}` : "rs-progress-bar"}
      data-tone={tone}
      data-active={showShimmer ? "true" : undefined}
      role="progressbar"
      aria-valuenow={clamped}
      aria-valuemin={0}
      aria-valuemax={safeMax > 0 ? safeMax : 100}
      aria-label={ariaLabel}
    >
      <motion.div
        className="rs-progress-bar__fill"
        initial={false}
        animate={{ width: `${percent}%` }}
        transition={reducedMotion ? { duration: 0 } : { ...TRANSITIONS.enter, duration: 0.42 }}
      />
    </div>
  );
}
