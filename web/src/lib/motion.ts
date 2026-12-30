import BezierEasing from "bezier-easing";
import { useSyncExternalStore } from "react";

export type BezierName = "enter" | "snap" | "exit" | "tactile";

/**
 * Watchtower 统一贝塞尔缓动曲线控制点（单一事实源，与 tokens.css 保持一致）：
 * - enter: 快速起步、长尾沉静落位（抽屉、弹层、进度条、文字入场）
 * - snap: 利落响应、零拖泥带水（悬停态、标签切换、控件色变）
 * - exit: 干脆收敛加速离开（模态关闭、提示退场）
 * - tactile: 极克制微过冲回弹（复制成功对勾、开关、图标确认反馈）
 */
export const BEZIER_TUPLES = {
  enter: [0.16, 1, 0.3, 1],
  snap: [0.22, 1, 0.36, 1],
  exit: [0.4, 0, 1, 1],
  tactile: [0.34, 1.56, 0.64, 1],
} as const satisfies Record<BezierName, readonly [number, number, number, number]>;

function toCssCubicBezier(tuple: readonly [number, number, number, number]): string {
  return `cubic-bezier(${tuple[0]}, ${tuple[1]}, ${tuple[2]}, ${tuple[3]})`;
}

export const BEZIER_CSS = {
  enter: toCssCubicBezier(BEZIER_TUPLES.enter),
  snap: toCssCubicBezier(BEZIER_TUPLES.snap),
  exit: toCssCubicBezier(BEZIER_TUPLES.exit),
  tactile: toCssCubicBezier(BEZIER_TUPLES.tactile),
} as const satisfies Record<BezierName, string>;

export const easings = {
  enter: BezierEasing(...BEZIER_TUPLES.enter),
  snap: BezierEasing(...BEZIER_TUPLES.snap),
  exit: BezierEasing(...BEZIER_TUPLES.exit),
  tactile: BezierEasing(...BEZIER_TUPLES.tactile),
} as const satisfies Record<BezierName, (x: number) => number>;

/** 物理弹簧预设：高阻尼低弹跳，契合哨塔台账克制精密手感。 */
export const SPRINGS = {
  snappy: { type: "spring" as const, stiffness: 520, damping: 38, mass: 0.85 },
  panel: { type: "spring" as const, stiffness: 360, damping: 34, mass: 1 },
  gentle: { type: "spring" as const, stiffness: 280, damping: 28, mass: 1 },
} as const;

export const TRANSITIONS = {
  enter: { duration: 0.22, ease: BEZIER_TUPLES.enter },
  snap: { duration: 0.16, ease: BEZIER_TUPLES.snap },
  exit: { duration: 0.14, ease: BEZIER_TUPLES.exit },
  tactile: { duration: 0.24, ease: BEZIER_TUPLES.tactile },
} as const;

/** NumberFlow 滚动数字时序参数。 */
export const NUMBER_FLOW_TIMINGS = {
  transformTiming: { duration: 480, easing: BEZIER_CSS.enter },
  spinTiming: { duration: 480, easing: BEZIER_CSS.snap },
  opacityTiming: { duration: 220, easing: BEZIER_CSS.enter },
} as const;

const MAX_BEZIER_STEPS = 1000;

/** 按等距步数采样指定贝塞尔缓动曲线，返回 steps + 1 个数值。 */
export function sampleBezierCurve(name: BezierName, steps = 10): number[] {
  const safeSteps = Number.isFinite(steps)
    ? Math.min(MAX_BEZIER_STEPS, Math.max(1, Math.floor(steps)))
    : 10;
  const fn = easings[name];
  const points: number[] = [];
  for (let i = 0; i <= safeSteps; i += 1) {
    points.push(fn(i / safeSteps));
  }
  return points;
}

const REDUCED_MOTION_QUERY = "(prefers-reduced-motion: reduce)";

/** 运行时安全检测用户是否开启了减少动态效果偏好。 */
export function prefersReducedMotion(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return false;
  }
  return window.matchMedia(REDUCED_MOTION_QUERY).matches;
}

function subscribeReducedMotion(onChange: () => void): () => void {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return () => undefined;
  }
  const media = window.matchMedia(REDUCED_MOTION_QUERY);
  if (typeof media.addEventListener === "function") {
    media.addEventListener("change", onChange);
    return () => media.removeEventListener("change", onChange);
  }
  media.addListener(onChange);
  return () => media.removeListener(onChange);
}

/** 响应式订阅系统 prefers-reduced-motion 偏好，运行中切换也能即时降级。 */
export function usePrefersReducedMotion(): boolean {
  return useSyncExternalStore(subscribeReducedMotion, prefersReducedMotion, () => false);
}
