import { styles as numberFlowStyles } from "@number-flow/react";
import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { RefreshCw } from "lucide-react";
import { describe, expect, it, vi } from "vitest";

import { BEZIER_CSS, BEZIER_TUPLES, easings, sampleBezierCurve } from "../../lib/motion";
import { useCopyFeedback } from "../../lib/use-copy-feedback";
import { ExecutionProgress } from "../module/execution";
import {
  ActionFeedbackButton,
  AnimatedNumber,
  AnimatedProgressBar,
  CopyButton,
  LiquidGlassSurface,
  MotionSwitch,
  ProgressRing,
  RevealText,
  buildDisplacementMapUri,
} from "./index";

describe("lib/motion 贝塞尔缓动真相源", () => {
  it("所有曲线满足端点 0→1 且符合起步/减速/回弹特性", () => {
    for (const name of ["enter", "snap", "exit", "tactile"] as const) {
      expect(easings[name](0)).toBe(0);
      expect(easings[name](1)).toBe(1);
      expect(BEZIER_CSS[name]).toBe(`cubic-bezier(${BEZIER_TUPLES[name].join(", ")})`);
      const samples = sampleBezierCurve(name, 10);
      expect(samples).toHaveLength(11);
      expect(samples[0]).toBe(0);
      expect(samples[10]).toBe(1);
    }

    // enter/snap 快速起步：t=0.2 时进度 > 0.4
    expect(easings.enter(0.2)).toBeGreaterThan(0.4);
    expect(easings.snap(0.2)).toBeGreaterThan(0.35);

    // exit 慢起步加速离开：t=0.2 时进度 < 0.2
    expect(easings.exit(0.2)).toBeLessThan(0.2);

    // tactile 存在轻微过冲（> 1.0）
    const tactileSamples = sampleBezierCurve("tactile", 20);
    expect(Math.max(...tactileSamples)).toBeGreaterThan(1);
  });

  it("sampleBezierCurve 对非有限或超大步数做安全限幅", () => {
    expect(sampleBezierCurve("enter", Number.POSITIVE_INFINITY)).toHaveLength(11);
    expect(sampleBezierCurve("enter", Number.NaN)).toHaveLength(11);
    expect(sampleBezierCurve("enter", 5000)).toHaveLength(1001);
  });

  it("NumberFlow Shadow DOM 样式表哈希与生产 CSP 白名单保持同步", async () => {
    const encoded = new TextEncoder().encode(numberFlowStyles[2]);
    const digest = await crypto.subtle.digest("SHA-256", encoded);
    const bytes = new Uint8Array(digest);
    let binary = "";
    for (const b of bytes) binary += String.fromCharCode(b);
    const hash = `sha256-${btoa(binary)}`;
    expect(hash).toBe("sha256-HR6/MuuYfB8aijiNP5MPm3YOR8WqVmL7UkE3Q8OslTs=");
  });
});

describe("共享动效原语组件", () => {
  it("AnimatedNumber 正确格式化并拼接前后缀", () => {
    render(<AnimatedNumber value={1234} suffix="%" prefix="~" />);
    expect(screen.getByText("~1,234%")).toBeInTheDocument();
  });

  it("ProgressRing 与 AnimatedProgressBar 处理边界值与 ARIA 属性", () => {
    const { rerender } = render(
      <>
        <ProgressRing value={3} max={5} ariaLabel="接入圆环" />
        <AnimatedProgressBar value={3} max={5} active ariaLabel="接入进度" />
      </>,
    );

    const ring = screen.getByRole("progressbar", { name: "接入圆环" });
    expect(ring).toHaveAttribute("aria-valuenow", "60");
    expect(ring).toHaveTextContent("60%");

    const bar = screen.getByRole("progressbar", { name: "接入进度" });
    expect(bar).toHaveAttribute("aria-valuenow", "3");
    expect(bar).toHaveAttribute("aria-valuemax", "5");
    expect(bar).toHaveAttribute("data-active", "true");

    // 边界：total=0 与超出最大值
    rerender(
      <>
        <ProgressRing value={5} max={0} ariaLabel="接入圆环" />
        <AnimatedProgressBar value={12} max={5} active ariaLabel="接入进度" />
      </>,
    );
    expect(screen.getByRole("progressbar", { name: "接入圆环" })).toHaveAttribute("aria-valuenow", "0");
    expect(screen.getByRole("progressbar", { name: "接入进度" })).toHaveAttribute("aria-valuenow", "5");
    expect(screen.getByRole("progressbar", { name: "接入进度" })).not.toHaveAttribute("data-active");

    // 边界：NaN / 小数上限 / 装饰性圆环
    rerender(
      <>
        <ProgressRing value={Number.NaN} max={5} ariaLabel="异常圆环" />
        <AnimatedProgressBar value={Number.NaN} max={Number.NaN} active ariaLabel="异常进度" />
        <AnimatedProgressBar value={0.5} max={0.5} ariaLabel="小数上限" />
        <ProgressRing value={2} max={4} decorative />
      </>,
    );
    expect(screen.getByRole("progressbar", { name: "异常圆环" })).toHaveAttribute("aria-valuenow", "0");
    expect(screen.getByRole("progressbar", { name: "异常圆环" })).toHaveTextContent("0%");
    const nanBar = screen.getByRole("progressbar", { name: "异常进度" });
    expect(nanBar).toHaveAttribute("aria-valuenow", "0");
    expect(nanBar).toHaveAttribute("aria-valuemax", "100");
    const fracBar = screen.getByRole("progressbar", { name: "小数上限" });
    expect(fracBar).toHaveAttribute("aria-valuenow", "0.5");
    expect(fracBar).toHaveAttribute("aria-valuemax", "0.5");
    expect(screen.getAllByRole("progressbar")).toHaveLength(3);
  });

  it("ExecutionProgress 仅暴露一个进度条 ARIA 节点", () => {
    render(<ExecutionProgress title="同步任务" processed={5} total={8} progressAriaLabel="任务进度" />);
    const bars = screen.getAllByRole("progressbar");
    expect(bars).toHaveLength(1);
    expect(bars[0]).toHaveAttribute("aria-valuenow", "5");
    expect(bars[0]).toHaveAttribute("aria-valuemax", "8");
  });

  it("CopyButton 支持受控态待命/已复制/复制失败切换", () => {
    const onCopy = vi.fn();
    const { rerender } = render(<CopyButton onCopy={onCopy} ariaLabel="复制链接" />);

    const btn = screen.getByRole("button", { name: "复制链接" });
    expect(btn).toHaveTextContent("复制");
    expect(btn).toHaveAttribute("data-copy-state", "idle");
    fireEvent.click(btn);
    expect(onCopy).toHaveBeenCalledTimes(1);

    act(() => {
      rerender(<CopyButton copied onCopy={onCopy} ariaLabel="复制链接" />);
    });
    expect(screen.getByRole("button", { name: "复制链接" })).toHaveTextContent("已复制");
    expect(screen.getByRole("button", { name: "复制链接" })).toHaveAttribute("data-copy-state", "copied");

    act(() => {
      rerender(<CopyButton failed onCopy={onCopy} ariaLabel="复制链接" />);
    });
    expect(screen.getByRole("button", { name: "复制链接" })).toHaveTextContent("复制失败");
    expect(screen.getByRole("button", { name: "复制链接" })).toHaveAttribute("data-copy-state", "failed");
  });

  it("CopyButton 自管理态写入剪贴板并反馈", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText },
    });

    render(<CopyButton text="hello-watchtower" idleLabel="复制文本" />);
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "复制文本" }));
    });
    expect(writeText).toHaveBeenCalledWith("hello-watchtower");
    expect(screen.getByRole("button", { name: "已复制" })).toBeInTheDocument();
  });

  it("CopyButton 受控模式捕获被拒绝的 Promise 并切换失败态", async () => {
    const onCopy = vi.fn().mockRejectedValue(new Error("permission denied"));
    render(<CopyButton onCopy={onCopy} ariaLabel="复制密钥" />);

    fireEvent.click(screen.getByRole("button", { name: "复制密钥" }));
    await waitFor(() => {
      const btn = screen.getByRole("button", { name: "复制密钥" });
      expect(btn).toHaveAttribute("data-copy-state", "failed");
      expect(btn).toHaveTextContent("复制失败");
    });
  });

  it("useCopyFeedback 忽略过期并发结果避免覆盖最新状态", async () => {
    let rejectFirst!: (reason?: unknown) => void;
    let resolveSecond!: () => void;
    const writeText = vi
      .fn()
      .mockImplementationOnce(
        () =>
          new Promise<void>((_resolve, reject) => {
            rejectFirst = reject;
          }),
      )
      .mockImplementationOnce(
        () =>
          new Promise<void>((resolve) => {
            resolveSecond = resolve;
          }),
      );
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText },
    });

    const { result } = renderHook(() => useCopyFeedback());
    let firstPromise!: Promise<void>;
    let secondPromise!: Promise<void>;
    act(() => {
      firstPromise = result.current.copy("a", "first");
      secondPromise = result.current.copy("b", "second");
    });

    await act(async () => {
      resolveSecond();
      await secondPromise;
    });
    expect(result.current.isCopied("b")).toBe(true);

    await act(async () => {
      rejectFirst(new Error("stale failure"));
      await firstPromise;
    });
    expect(result.current.isCopied("b")).toBe(true);
    expect(result.current.isFailed("a")).toBe(false);
  });

  it("useCopyFeedback 卸载后忽略在途剪贴板写入且不再创建定时器", async () => {
    let resolveCopy!: () => void;
    const writeText = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          resolveCopy = resolve;
        }),
    );
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText },
    });

    vi.useFakeTimers();
    try {
      const { result, unmount } = renderHook(() => useCopyFeedback());
      let pending!: Promise<void>;
      act(() => {
        pending = result.current.copy("self", "late-copy");
      });
      unmount();
      await act(async () => {
        resolveCopy();
        await pending;
      });
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it("CopyButton 卸载后在途受控复制失败不再进入失败态或创建定时器", async () => {
    let rejectCopy!: (reason?: unknown) => void;
    const onCopy = vi.fn(
      () =>
        new Promise<void>((_resolve, reject) => {
          rejectCopy = reject;
        }),
    );

    vi.useFakeTimers();
    try {
      const { unmount } = render(<CopyButton onCopy={onCopy} ariaLabel="复制载荷" />);
      fireEvent.click(screen.getByRole("button", { name: "复制载荷" }));
      unmount();
      await act(async () => {
        rejectCopy(new Error("permission denied"));
        await Promise.resolve();
        await Promise.resolve();
      });
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it("MotionSwitch 保留原生 checkbox 可访问语义与切换回调", () => {
    const onChange = vi.fn();
    render(<MotionSwitch checked={false} onChange={onChange} label="自动同步" />);

    const checkbox = screen.getByRole("checkbox", { name: "自动同步" });
    expect(checkbox).not.toBeChecked();
    fireEvent.click(checkbox);
    expect(onChange).toHaveBeenCalledWith(true);
  });

  it("ActionFeedbackButton 在 pending 态禁用并展示完成反馈", () => {
    const onClick = vi.fn();
    const { rerender } = render(
      <ActionFeedbackButton
        status="idle"
        icon={<RefreshCw size={14} />}
        idleLabel="刷新"
        pendingLabel="刷新中…"
        successLabel="已刷新"
        onClick={onClick}
      />,
    );

    const idleBtn = screen.getByRole("button", { name: "刷新" });
    fireEvent.click(idleBtn);
    expect(onClick).toHaveBeenCalledTimes(1);

    act(() => {
      rerender(
        <ActionFeedbackButton
          status="pending"
          icon={<RefreshCw size={14} />}
          idleLabel="刷新"
          pendingLabel="刷新中…"
          successLabel="已刷新"
          onClick={onClick}
        />,
      );
    });
    expect(screen.getByRole("button", { name: "刷新中…" })).toBeDisabled();

    act(() => {
      rerender(
        <ActionFeedbackButton
          status="success"
          icon={<RefreshCw size={14} />}
          idleLabel="刷新"
          pendingLabel="刷新中…"
          successLabel="已刷新"
          onClick={onClick}
        />,
      );
    });
    expect(screen.getByRole("button", { name: "已刷新" })).toHaveAttribute("data-status", "success");
  });

  it("RevealText 保留精确 heading 可访问名称与 textContent", () => {
    const { rerender } = render(<RevealText as="h1" text="RepoSentinel 值守台" />);
    const heading = screen.getByRole("heading", { name: "RepoSentinel 值守台", level: 1 });
    expect(heading.textContent).toBe("RepoSentinel 值守台");
    expect(screen.getByText("RepoSentinel 值守台")).toBe(heading);

    rerender(<RevealText as="h1" text="RepoSentinel 值守台" forceAnimate />);
    const animatingHeading = screen.getByRole("heading", { name: "RepoSentinel 值守台", level: 1 });
    expect(animatingHeading.textContent).toBe("RepoSentinel 值守台");
    expect(animatingHeading.querySelectorAll(".rs-reveal-char").length).toBeGreaterThan(0);
  });

  it("LiquidGlassSurface 生成包含渐变与中心中性区的位移贴图并在 jsdom 安全降级", () => {
    const uri = buildDisplacementMapUri(10);
    expect(uri.startsWith("data:image/svg+xml;utf8,")).toBe(true);
    const decoded = decodeURIComponent(uri);
    expect(decoded).toContain("linearGradient");
    expect(decoded).toContain("rgb(128,128,128)");

    render(
      <LiquidGlassSurface intensity="medium" data-testid="glass-panel">
        <span>清晰文字</span>
      </LiquidGlassSurface>,
    );
    const el = screen.getByTestId("glass-panel");
    expect(el).toHaveAttribute("data-liquid-glass", "fallback");
    expect(el).toHaveClass("rs-liquid-glass--medium", "rs-liquid-glass--fallback");
    expect(el).toHaveTextContent("清晰文字");
  });

  it("LiquidGlassSurface 在运行中切换 prefers-reduced-motion 时即时降级", () => {
    const originalUA = navigator.userAgent;
    const originalCSS = globalThis.CSS;
    const listeners = new Set<() => void>();
    let reduced = false;

    Object.defineProperty(navigator, "userAgent", {
      configurable: true,
      value: "Mozilla/5.0 Chrome/131.0.0.0 Safari/537.36",
    });
    Object.defineProperty(globalThis, "CSS", {
      configurable: true,
      value: {
        supports: (prop: string, val: string) =>
          prop === "backdrop-filter" && val.includes("url("),
      },
    });
    const matchMediaSpy = vi.spyOn(window, "matchMedia").mockImplementation((query: string) => ({
      matches: query === "(prefers-reduced-motion: reduce)" ? reduced : false,
      media: query,
      onchange: null,
      addEventListener: (_type: string, cb: EventListenerOrEventListenerObject) => {
        if (typeof cb === "function") listeners.add(() => cb(new Event("change")));
      },
      removeEventListener: () => listeners.clear(),
      addListener: () => undefined,
      removeListener: () => undefined,
      dispatchEvent: () => false,
    }));

    try {
      render(
        <LiquidGlassSurface intensity="subtle" data-testid="glass-live">
          <span>动态降级</span>
        </LiquidGlassSurface>,
      );
      const el = screen.getByTestId("glass-live");
      expect(el).toHaveAttribute("data-liquid-glass", "refract");
      expect(el.style.backdropFilter).toContain("url(");

      act(() => {
        reduced = true;
        for (const cb of listeners) cb();
      });
      expect(el).toHaveAttribute("data-liquid-glass", "fallback");
      expect(el.style.backdropFilter).toBe("");
    } finally {
      matchMediaSpy.mockRestore();
      Object.defineProperty(navigator, "userAgent", { configurable: true, value: originalUA });
      Object.defineProperty(globalThis, "CSS", { configurable: true, value: originalCSS });
    }
  });
});
