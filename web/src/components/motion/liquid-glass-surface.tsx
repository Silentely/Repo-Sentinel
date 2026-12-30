import {
  useEffect,
  useId,
  useMemo,
  useState,
  type CSSProperties,
  type HTMLAttributes,
  type ReactNode,
  type Ref,
} from "react";

import { usePrefersReducedMotion } from "../../lib/motion";

export interface LiquidGlassSurfaceProps extends HTMLAttributes<HTMLElement> {
  as?: "div" | "header" | "section";
  intensity?: "subtle" | "medium";
  children: ReactNode;
  ref?: Ref<HTMLElement>;
}

/**
 * 生成边缘光学折射 SVG 位移贴图：
 * 中心大面积保持中性灰 rgb(128,128,128)（零形变，保证正文文字 100% 清晰），
 * 仅在四边透镜过渡带绘制平滑 R/G 位移渐变以呈现微妙的液态玻璃边缘弯折质感。
 */
export function buildDisplacementMapUri(radiusPct = 10): string {
  const inset = Math.max(4, Math.min(20, radiusPct));
  const svg = [
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100" preserveAspectRatio="none">`,
    `<defs>`,
    `<linearGradient id="rl" x1="0%" y1="0%" x2="100%" y2="0%">`,
    `<stop offset="0%" stop-color="rgb(220,128,128)"/>`,
    `<stop offset="100%" stop-color="rgb(128,128,128)"/>`,
    `</linearGradient>`,
    `<linearGradient id="rr" x1="0%" y1="0%" x2="100%" y2="0%">`,
    `<stop offset="0%" stop-color="rgb(128,128,128)"/>`,
    `<stop offset="100%" stop-color="rgb(36,128,128)"/>`,
    `</linearGradient>`,
    `<linearGradient id="rt" x1="0%" y1="0%" x2="0%" y2="100%">`,
    `<stop offset="0%" stop-color="rgb(128,220,128)"/>`,
    `<stop offset="100%" stop-color="rgb(128,128,128)"/>`,
    `</linearGradient>`,
    `<linearGradient id="rb" x1="0%" y1="0%" x2="0%" y2="100%">`,
    `<stop offset="0%" stop-color="rgb(128,128,128)"/>`,
    `<stop offset="100%" stop-color="rgb(128,36,128)"/>`,
    `</linearGradient>`,
    `</defs>`,
    `<rect width="100" height="100" fill="rgb(128,128,128)"/>`,
    `<rect x="0" y="0" width="${inset}" height="100" fill="url(#rl)"/>`,
    `<rect x="${100 - inset}" y="0" width="${inset}" height="100" fill="url(#rr)"/>`,
    `<rect x="0" y="0" width="100" height="${inset}" fill="url(#rt)"/>`,
    `<rect x="0" y="${100 - inset}" width="100" height="${inset}" fill="url(#rb)"/>`,
    `<rect x="${inset}" y="${inset}" width="${100 - inset * 2}" height="${100 - inset * 2}" rx="4" fill="rgb(128,128,128)"/>`,
    `</svg>`,
  ].join("");
  return `data:image/svg+xml;utf8,${encodeURIComponent(svg)}`;
}

function detectBrowserSvgBackdropSupport(): boolean {
  if (typeof window === "undefined" || typeof CSS === "undefined") {
    return false;
  }
  const ua = typeof navigator !== "undefined" ? navigator.userAgent : "";
  // Safari 与 Firefox 对 backdrop-filter: url(#svg-filter) 支持不完整或有渲染伪影，仅 Chromium 开启实时折射
  const isChromium = /Chrome|Chromium|Edg\//.test(ua) && !/Firefox/.test(ua);
  if (!isChromium) {
    return false;
  }
  return typeof CSS.supports === "function" && CSS.supports("backdrop-filter", "url(#rs-test)");
}

/**
 * 液态玻璃折射表面（仅限吸顶顶栏与 Cmd+K 浮层使用）：
 * - Chromium 环境下启用 SVG feDisplacementMap 边缘微折射 + blur + saturate；
 * - 其他浏览器/测试环境/减弱动态效果模式下平滑降级为高通透磨砂玻璃与 1px 内高光；
 * - 不强制覆盖宿主元素的 position、width、border-width 或 border-radius。
 */
export function LiquidGlassSurface({
  as = "div",
  intensity = "subtle",
  className,
  style,
  children,
  ref,
  ...rest
}: LiquidGlassSurfaceProps) {
  const rawId = useId();
  const filterId = `rs-lg-${rawId.replace(/[^a-zA-Z0-9_-]/g, "")}`;
  const reducedMotion = usePrefersReducedMotion();
  const [browserSvgSupported, setBrowserSvgSupported] = useState(false);

  useEffect(() => {
    setBrowserSvgSupported(detectBrowserSvgBackdropSupport());
  }, []);

  const svgSupported = !reducedMotion && browserSvgSupported;

  const mapUri = useMemo(
    () => buildDisplacementMapUri(intensity === "medium" ? 10 : 6),
    [intensity],
  );
  const scale = intensity === "medium" ? 14 : 8;
  const blurPx = intensity === "medium" ? 16 : 12;

  const classes = [
    "rs-liquid-glass",
    `rs-liquid-glass--${intensity}`,
    svgSupported ? "rs-liquid-glass--refract" : "rs-liquid-glass--fallback",
    className ?? "",
  ]
    .filter(Boolean)
    .join(" ");

  const mergedStyle: CSSProperties = svgSupported
    ? {
        backdropFilter: `url(#${filterId}) blur(${blurPx}px) saturate(1.35)`,
        WebkitBackdropFilter: `blur(${blurPx}px) saturate(1.35)`,
        ...style,
      }
    : { ...style };

  const Tag = as;

  return (
    <Tag
      ref={ref as never}
      className={classes}
      style={mergedStyle}
      data-liquid-glass={svgSupported ? "refract" : "fallback"}
      {...rest}
    >
      {svgSupported ? (
        <svg className="rs-liquid-glass__svg" aria-hidden="true" width="0" height="0">
          <defs>
            <filter
              id={filterId}
              x="-10%"
              y="-10%"
              width="120%"
              height="120%"
              colorInterpolationFilters="sRGB"
            >
              <feImage
                href={mapUri}
                x="0%"
                y="0%"
                width="100%"
                height="100%"
                result="rs_map"
                preserveAspectRatio="none"
              />
              <feDisplacementMap
                in="SourceGraphic"
                in2="rs_map"
                scale={scale}
                xChannelSelector="R"
                yChannelSelector="G"
              />
            </filter>
          </defs>
        </svg>
      ) : null}
      {children}
    </Tag>
  );
}
