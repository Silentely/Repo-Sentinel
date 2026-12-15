import { renderHook } from "@testing-library/react";
import { act } from "react";
import { afterEach, describe, expect, it } from "vitest";

import { parseIgnoredMode, useUrlState } from "./use-url-state";

afterEach(() => {
  window.history.replaceState(null, "", "/");
});

describe("useUrlState", () => {
  it("URL 无参数时使用默认值", () => {
    const { result } = renderHook(() => useUrlState("state", "open"));
    expect(result.current[0]).toBe("open");
  });

  it("URL 有参数时以参数为初值", () => {
    window.history.replaceState(null, "", "/issues?state=closed");
    const { result } = renderHook(() => useUrlState("state", "open"));
    expect(result.current[0]).toBe("closed");
  });

  it("设置值写入 URL，值等于默认值时移除参数", () => {
    window.history.replaceState(null, "", "/issues?state=closed&repo=acme%2Fdemo");
    const { result } = renderHook(() => useUrlState("state", "open"));
    act(() => result.current[1]("open"));
    const params = new URLSearchParams(window.location.search);
    expect(params.has("state")).toBe(false);
    // 其它参数保留，不被覆盖。
    expect(params.get("repo")).toBe("acme/demo");
  });

  it("set 同时更新本地状态（筛选点击即时生效），而不只是改 URL", () => {
    const { result } = renderHook(() => useUrlState("conclusion", ""));
    act(() => result.current[1]("failure"));
    expect(result.current[0]).toBe("failure");
    expect(new URLSearchParams(window.location.search).get("conclusion")).toBe("failure");
    // 恢复默认值：状态回退且 URL 参数被移除。
    act(() => result.current[1](""));
    expect(result.current[0]).toBe("");
    expect(new URLSearchParams(window.location.search).has("conclusion")).toBe(false);
  });

  it("在 window.location 缺失或受限环境安全回退到默认值", () => {
    const originalLocation = window.location;
    try {
      Object.defineProperty(window, "location", {
        value: undefined,
        writable: true,
        configurable: true,
      });
      const { result } = renderHook(() => useUrlState("state", "fallback"));
      expect(result.current[0]).toBe("fallback");
      act(() => result.current[1]("other"));
      expect(result.current[0]).toBe("other");
    } finally {
      Object.defineProperty(window, "location", {
        value: originalLocation,
        writable: true,
        configurable: true,
      });
    }
  });

  it("更新 URL 时保留既有 history.state，并响应 popstate 与同页面兄弟 Hook 同步", () => {
    window.history.replaceState({ __routerKey: "abc" }, "", "/fork-sync");
    const first = renderHook(() => useUrlState("tab", "overview"));
    const second = renderHook(() => useUrlState("tab", "overview"));

    act(() => first.result.current[1]("history"));
    expect(window.history.state).toEqual({ __routerKey: "abc" });
    expect(second.result.current[0]).toBe("history");

    window.history.replaceState({ __routerKey: "def" }, "", "/fork-sync?tab=settings");
    act(() => {
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
    expect(first.result.current[0]).toBe("settings");
    expect(second.result.current[0]).toBe("settings");
  });
});

describe("parseIgnoredMode", () => {
  it("仅接受 active/ignored，其余回退 active", () => {
    expect(parseIgnoredMode("ignored")).toBe("ignored");
    expect(parseIgnoredMode("active")).toBe("active");
    expect(parseIgnoredMode("all")).toBe("active");
    expect(parseIgnoredMode("whatever")).toBe("active");
  });
});
