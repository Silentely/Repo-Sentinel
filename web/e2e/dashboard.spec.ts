import { expect, test } from "@playwright/test";

import { ensureAuthenticated } from "./helpers";

test.describe("Dashboard 全站运行态势验收", () => {
  test("桌面 1440x900 亮/暗主题零横向溢出，区块完整且指标跳转筛选一致", async ({ page }) => {
    const consoleErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });

    await page.setViewportSize({ width: 1440, height: 900 });
    await ensureAuthenticated(page);
    await page.goto("/");

    await expect(page.getByRole("heading", { name: "现在是否健康，今天发生了什么。" })).toBeVisible({ timeout: 15_000 });
    await expect(page.getByLabel("关键指标")).toBeVisible();
    await expect(page.getByRole("heading", { name: "Fork Sync 状态" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "后台任务与通知健康" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "最近事件" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "通知投递" })).toBeVisible();

    // 亮色模式零横向溢出
    const lightOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(lightOverflow).toBeLessThanOrEqual(0);

    // 切换到暗色模式并校验零横向溢出
    await page.evaluate(() => {
      document.documentElement.setAttribute("data-theme", "dark");
    });
    const darkOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(darkOverflow).toBeLessThanOrEqual(0);

    // 指标点击跳转带匹配筛选参数
    await page.getByRole("button", { name: /失败 Actions/ }).click();
    await expect(page).toHaveURL(/\/actions\?status=failure/);

    await page.goto("/");
    await page.getByRole("button", { name: /开放 Issue/ }).click();
    await expect(page).toHaveURL(/\/issues\?state=open/);

    await page.goto("/");
    await page.getByRole("link", { name: /投递失败/ }).click();
    await expect(page).toHaveURL(/\/notifications\/outbox\?status=dead/);

    await page.goto("/");
    await page.getByRole("link", { name: /异常任务/ }).click();
    await expect(page.getByRole("combobox", { name: "按状态筛选" })).toHaveValue("failed,partial_failed,interrupted");

    expect(
      consoleErrors.filter(
        (e) => !e.includes("Failed to load resource") && !e.includes("'script-src' was not explicitly set"),
      ),
    ).toEqual([]);
  });

  test("移动 390x844 亮/暗主题零横向溢出且核心区块可见", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await ensureAuthenticated(page);
    await page.goto("/");

    await expect(page.getByRole("heading", { name: "现在是否健康，今天发生了什么。" })).toBeVisible({ timeout: 15_000 });
    await expect(page.getByRole("heading", { name: "Fork Sync 状态" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "后台任务与通知健康" })).toBeVisible();

    const mobileLightOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(mobileLightOverflow).toBeLessThanOrEqual(0);

    await page.evaluate(() => {
      document.documentElement.setAttribute("data-theme", "dark");
    });
    const mobileDarkOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(mobileDarkOverflow).toBeLessThanOrEqual(0);
  });
});
