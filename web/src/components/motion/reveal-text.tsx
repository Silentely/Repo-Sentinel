import { MotionGlobalConfig, motion } from "motion/react";
import { useEffect, useState } from "react";

import { BEZIER_TUPLES, usePrefersReducedMotion } from "../../lib/motion";

export interface RevealTextProps {
  text: string;
  as?: "h1" | "h2" | "span" | "p";
  id?: string;
  className?: string;
  staggerMs?: number;
  forceAnimate?: boolean;
}

const MAX_TOTAL_STAGGER_S = 0.28;

/**
 * 克制逐字入场标题（React Bits 风格）：
 * - 入场期间通过 aria-label 保持完整可访问名称，空格保持原生文本节点；
 * - 动画结束或处于 skipAnimations/减弱动态效果模式时落定为纯净文本单节点，
 *   兼顾原生字距、文本划选及整串文本查询。
 */
export function RevealText({
  text,
  as = "span",
  id,
  className,
  staggerMs = 12,
  forceAnimate = false,
}: RevealTextProps) {
  const reducedMotion = usePrefersReducedMotion();
  const shouldSkip = !forceAnimate && (Boolean(MotionGlobalConfig.skipAnimations) || reducedMotion);
  const renderKey = `${text}::${forceAnimate}::${shouldSkip}`;
  const [settled, setSettled] = useState(shouldSkip);
  const [prevKey, setPrevKey] = useState(renderKey);

  if (prevKey !== renderKey) {
    setPrevKey(renderKey);
    setSettled(shouldSkip);
  }

  const chars = Array.from(text);
  const maxStep = chars.length > 1 ? MAX_TOTAL_STAGGER_S / (chars.length - 1) : 0;
  const stepSec = Math.min(staggerMs / 1000, maxStep);
  const totalDurationMs = Math.ceil(((chars.length - 1) * stepSec + 0.28) * 1000);

  let lastAnimatedIndex = -1;
  for (let i = chars.length - 1; i >= 0; i -= 1) {
    if (chars[i]?.trim()) {
      lastAnimatedIndex = i;
      break;
    }
  }

  useEffect(() => {
    if (settled || shouldSkip || forceAnimate || lastAnimatedIndex < 0) return;
    const timer = window.setTimeout(() => setSettled(true), totalDurationMs);
    return () => window.clearTimeout(timer);
  }, [settled, shouldSkip, forceAnimate, lastAnimatedIndex, totalDurationMs, text]);

  const classes = className ? `rs-reveal-text ${className}` : "rs-reveal-text";
  const Tag = as;

  if (settled || lastAnimatedIndex < 0) {
    return (
      <Tag id={id} className={classes}>
        {text}
      </Tag>
    );
  }

  return (
    <Tag id={id} aria-label={text} className={classes}>
      {chars.map((char, index) => {
        if (!char.trim()) {
          return char;
        }
        return (
          <motion.span
            key={`${index}-${char}`}
            className="rs-reveal-char"
            aria-hidden="true"
            initial={{ opacity: 0, y: 6 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{
              duration: 0.24,
              delay: index * stepSec,
              ease: BEZIER_TUPLES.enter,
            }}
            onAnimationComplete={
              !forceAnimate && index === lastAnimatedIndex ? () => setSettled(true) : undefined
            }
          >
            {char}
          </motion.span>
        );
      })}
    </Tag>
  );
}
