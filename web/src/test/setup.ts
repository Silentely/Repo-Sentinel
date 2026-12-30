import "@testing-library/jest-dom/vitest";
import { configure } from "@testing-library/dom";
import { MotionGlobalConfig } from "motion/react";

// 测试环境跳过所有 Motion 动画，避免 AnimatePresence 退出动画阻塞 jsdom 断言与假定时器
MotionGlobalConfig.skipAnimations = true;

if (typeof globalThis.ResizeObserver === "undefined") {
  class ResizeObserverStub implements ResizeObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
  Object.defineProperty(globalThis, "ResizeObserver", {
    configurable: true,
    value: ResizeObserverStub,
  });
}

// Configure React 19 act environment for Vitest fake timer testing
// @ts-expect-error React 18/19 act test flag
globalThis.IS_REACT_ACT_ENVIRONMENT = true;

// 提升异步查询默认超时，避免并发多测试文件 CPU 抖动偶发超时
configure({ asyncUtilTimeout: 8000 });

import { cleanup } from "@testing-library/react";
import { afterEach } from "vitest";

import { toast } from "../components/toast";
import { resetSSEConnectionStateForTest } from "../lib/sse-client";
import { resetModalLayerStateForTest } from "../lib/use-modal-layer";

if (!window.localStorage) {
  const values = new Map<string, string>();
  const storage: Storage = {
    get length() {
      return values.size;
    },
    clear: () => values.clear(),
    getItem: (key) => values.get(key) ?? null,
    key: (index) => [...values.keys()][index] ?? null,
    removeItem: (key) => values.delete(key),
    setItem: (key, value) => values.set(key, String(value)),
  };
  Object.defineProperty(window, "localStorage", { configurable: true, value: storage });
  Object.defineProperty(globalThis, "localStorage", { configurable: true, value: storage });
}

if (typeof window.matchMedia !== "function") {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: (query: string): MediaQueryList => ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
      addListener: () => undefined,
      removeListener: () => undefined,
      dispatchEvent: () => false,
    }),
  });
}

afterEach(() => {
  cleanup();
  toast.clear();
  resetModalLayerStateForTest();
  resetSSEConnectionStateForTest();
  window.localStorage.clear();
  document.documentElement.classList.remove("dark");
  for (const cookie of document.cookie.split(";")) {
    const name = cookie.split("=")[0]?.trim();
    if (name) {
      document.cookie = `${name}=; Max-Age=0; Path=/`;
    }
  }
});
