import { describe, expect, it } from "vitest";

import domainGoSource from "../../../../internal/store/domain.go?raw";
import { SUBSCRIBABLE_KINDS } from "./subscription";

/**
 * 前后端通知事件类型白名单契约测试：
 * 直接解析后端 internal/store/domain.go 中的 subscribableKinds 映射及其常量值，
 * 确保前端 SUBSCRIBABLE_KINDS 与后端白名单严格一致（无遗漏、无多余、无漂移）。
 */
function parseBackendSubscribableKinds(source: string): string[] {
  const constMap = new Map<string, string>();
  const constRe = /^\s*([A-Za-z0-9_]+)\s*=\s*"([^"]+)"/gm;
  let m: RegExpExecArray | null;
  while ((m = constRe.exec(source)) !== null) {
    const key = m[1];
    const val = m[2];
    if (key && val) {
      constMap.set(key, val);
    }
  }

  const blockMatch = source.match(
    /var\s+subscribableKinds\s*=\s*map\[string\]struct\{\}\{([\s\S]*?)\n\}/,
  );
  if (!blockMatch?.[1]) {
    throw new Error("未能在 internal/store/domain.go 中找到 subscribableKinds 定义");
  }

  const kinds: string[] = [];
  const entryRe = /^\s*([A-Za-z0-9_]+)\s*:/gm;
  while ((m = entryRe.exec(blockMatch[1])) !== null) {
    const constName = m[1];
    if (!constName) continue;
    const value = constMap.get(constName);
    if (!value) {
      throw new Error(`未能在 internal/store/domain.go 中找到常量 ${constName} 的字符串值`);
    }
    kinds.push(value);
  }
  return kinds.sort();
}

describe("通知事件类型前后端契约", () => {
  it("前端 SUBSCRIBABLE_KINDS 与后端 store.subscribableKinds 完全一致", () => {
    const backendKinds = parseBackendSubscribableKinds(domainGoSource);
    const frontendKinds = SUBSCRIBABLE_KINDS.map((k) => k.value).sort();

    expect(backendKinds.length).toBeGreaterThan(0);
    expect(frontendKinds).toEqual(backendKinds);
  });

  it("前端 SUBSCRIBABLE_KINDS 不包含重复项或空标签", () => {
    const values = SUBSCRIBABLE_KINDS.map((k) => k.value);
    expect(new Set(values).size).toBe(values.length);
    for (const item of SUBSCRIBABLE_KINDS) {
      expect(item.label.trim().length).toBeGreaterThan(0);
    }
  });
});
