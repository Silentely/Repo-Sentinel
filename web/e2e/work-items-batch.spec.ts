import { expect, test } from "@playwright/test";

import { ensureAuthenticated } from "./helpers";

test.describe("工作项批量操作与实时事件流", () => {
  test("工作项列表多选、悬浮操作栏展示、取消选择与批量归档", async ({ page }) => {
    await ensureAuthenticated(page);

    // Mock work items 数据
    await page.route("**/api/v1/work-items?*", async (route) => {
      const url = new URL(route.request().url());
      if (url.searchParams.get("kind") === "issue") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            items: [
              {
                id: "wi-issue-101",
                kind: "issue",
                number: 101,
                title: "bug: memory leak in worker goroutine",
                state: "open",
                html_url: "https://github.com/Silentely/Repo-Sentinel/issues/101",
                author: "alice",
                source_updated_at: new Date().toISOString(),
                ignored: false,
              },
              {
                id: "wi-issue-102",
                kind: "issue",
                number: 102,
                title: "feature: support batch ignore",
                state: "open",
                html_url: "https://github.com/Silentely/Repo-Sentinel/issues/102",
                author: "bob",
                source_updated_at: new Date().toISOString(),
                ignored: false,
              },
            ],
            total: 2,
            page: 1,
            per_page: 50,
          }),
        });
        return;
      }
      await route.continue();
    });

    let batchIgnoreCalled = false;
    let batchIgnorePayload: unknown = null;
    await page.route("**/api/v1/work-items/batch-ignore", async (route) => {
      batchIgnoreCalled = true;
      batchIgnorePayload = route.request().postDataJSON();
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ updated_count: 2, ignored: true }),
      });
    });

    await page.goto("/issues");

    // 1. 验证工作项渲染（Issues 页面已重构为 DataTable，编号与标题分列于同一行内）
    const row101 = page.locator("table.issues-table tbody tr").filter({ hasText: "#101" });
    const row102 = page.locator("table.issues-table tbody tr").filter({ hasText: "#102" });
    await expect(row101.getByText("bug: memory leak in worker goroutine")).toBeVisible({ timeout: 15_000 });
    await expect(row102.getByText("feature: support batch ignore")).toBeVisible();

    // 2. 初始状态下无批量操作栏（重构后复用公共 BatchActionBar：.rs-batch-bar）
    const actionBar = page.locator(".rs-batch-bar");
    await expect(actionBar).not.toBeVisible();

    // 3. 勾选第 1 个工作项
    const checkbox1 = page.getByRole("checkbox", { name: "选择 #101" });
    await checkbox1.click();
    await expect(actionBar).toBeVisible();
    await expect(actionBar.getByText("已选 1 项")).toBeVisible();

    // 4. 勾选第 2 个工作项
    const checkbox2 = page.getByRole("checkbox", { name: "选择 #102" });
    await checkbox2.click();
    await expect(actionBar.getByText("已选 2 项")).toBeVisible();

    // 5. 点击取消选择：操作栏消失且勾选框复位
    await actionBar.getByRole("button", { name: "取消选择" }).click();
    await expect(actionBar).not.toBeVisible();
    await expect(checkbox1).not.toBeChecked();
    await expect(checkbox2).not.toBeChecked();

    // 6. 重新勾选并触发批量归档（收件箱分诊流：Ignored 对用户呈现为「归档」）
    await checkbox1.click();
    await checkbox2.click();
    await expect(actionBar.getByText("已选 2 项")).toBeVisible();

    await actionBar.getByRole("button", { name: "批量归档" }).click();

    await expect(async () => {
      expect(batchIgnoreCalled).toBe(true);
    }).toPass({ timeout: 5_000 });

    expect(batchIgnorePayload).toEqual({
      ids: ["wi-issue-101", "wi-issue-102"],
      ignored: true,
    });
  });

  test("登录态下页面加载时自动连接 SSE 实时事件流", async ({ page }) => {
    await ensureAuthenticated(page);

    const sseRequestPromise = page.waitForRequest(
      (req) => req.url().includes("/api/v1/events/stream"),
      { timeout: 15_000 },
    );

    await page.reload();
    const req = await sseRequestPromise;
    expect(req.url()).toContain("/api/v1/events/stream");
  });

  test("SSE 长连接在真实浏览器中可读到首字节（防 flush 链回归）", async ({ page }) => {
    await ensureAuthenticated(page);

    // 真实服务端 + 完整中间件链（chi Compress / accessLog / recovery）：
    // 曾经因包装层缺失 Flush 导致连接建立但永不产出字节，这里直接断言首块可达。
    const firstChunk = await page.evaluate(async () => {
      const controller = new AbortController();
      const timeout = setTimeout(() => controller.abort(), 8_000);
      try {
        const res = await fetch("/api/v1/events/stream", {
          credentials: "include",
          signal: controller.signal,
        });
        if (res.status !== 200) return `status:${res.status}`;
        const reader = res.body?.getReader();
        if (!reader) return "no-body";
        const { value } = await reader.read();
        reader.cancel().catch(() => {});
        return new TextDecoder().decode(value ?? new Uint8Array());
      } catch (err) {
        return `error:${String(err)}`;
      } finally {
        clearTimeout(timeout);
      }
    });

    expect(firstChunk).toContain(": ok");
  });
});
