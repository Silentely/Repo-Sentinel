import { useCallback, useEffect, useRef, useState } from "react";

const URL_STATE_EVENT = "rs:urlstate";

function readUrlValue<T extends string>(
  key: string,
  defaultValue: string,
  parse: (raw: string) => T,
): T {
  if (typeof window === "undefined" || !window.location) {
    return defaultValue as T;
  }
  const raw = new URLSearchParams(window.location.search).get(key);
  if (raw === null) return defaultValue as T;
  return parse(raw);
}

/**
 * 将筛选状态同步到 URL 查询参数（history.replaceState，不触发路由导航）：
 * 刷新 / 复制链接后保留当前筛选条件，并保留既有 history.state，同步响应前进/后退与兄弟 Hook 变更。
 * - 挂载时读取一次 URL 作为初值；值等于默认值时从 URL 移除参数，保持链接干净。
 * - 本地 state 与 URL 双向一致：set 立即更新组件状态并写回 URL（筛选点击即时生效）。
 * - T 默认为 string（普通筛选值）；受限联合类型（如 IgnoredMode）显式传泛型 + parse。
 */
export function useUrlState<T extends string = string>(
  key: string,
  defaultValue: string,
  parse: (raw: string) => T = ((raw) => raw as T),
): [T, (next: T) => void] {
  const [value, setValue] = useState<T>(() => readUrlValue(key, defaultValue, parse));
  const parseRef = useRef(parse);

  useEffect(() => {
    parseRef.current = parse;
  }, [parse]);

  useEffect(() => {
    if (typeof window === "undefined") return;
    const syncFromUrl = () => {
      const next = readUrlValue(key, defaultValue, parseRef.current);
      setValue((prev) => (prev === next ? prev : next));
    };
    window.addEventListener("popstate", syncFromUrl);
    window.addEventListener(URL_STATE_EVENT, syncFromUrl);
    return () => {
      window.removeEventListener("popstate", syncFromUrl);
      window.removeEventListener(URL_STATE_EVENT, syncFromUrl);
    };
  }, [key, defaultValue]);

  const set = useCallback(
    (next: T) => {
      setValue(next);
      if (typeof window === "undefined" || !window.location) {
        return;
      }
      const params = new URLSearchParams(window.location.search);
      if (next === defaultValue) {
        params.delete(key);
      } else {
        params.set(key, next);
      }
      const qs = params.toString();
      const url = qs ? `${window.location.pathname}?${qs}` : window.location.pathname;
      window.history.replaceState(window.history.state, "", url);
      window.dispatchEvent(new Event(URL_STATE_EVENT));
    },
    [key, defaultValue],
  );

  return [value, set];
}

/** 列表页共用：ignored 筛选参数解析（"active" | "ignored"，与 IgnoredMode 一致）。 */
export function parseIgnoredMode(raw: string): "active" | "ignored" {
  return raw === "ignored" ? "ignored" : "active";
}
