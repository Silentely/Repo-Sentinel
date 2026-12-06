import { expect, test } from "@playwright/test";

import { ensureAuthenticated } from "./helpers";

test.describe("AI 审查与配置模块 (/ai)", () => {
  test("桌面端 1440x900 与移动端 390x844、亮暗主题、配置保存/掩码、分区导航、审查历史与零横向溢出", async ({
    page,
  }) => {
    await ensureAuthenticated(page);

    // 1. 验证 /settings 兼容入口指向 /ai
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto("/settings");
    const aiLink = page.getByRole("link", { name: "前往 AI 审查与配置" });
    await expect(aiLink).toBeVisible({ timeout: 15_000 });
    await aiLink.click();
    await page.waitForURL("**/ai**", { timeout: 15_000 });

    // 2. 验证 /ai 页头与分区导航
    await expect(page.getByRole("heading", { name: "AI 审查与配置" })).toBeVisible({ timeout: 15_000 });
    await expect(page.getByRole("button", { name: "总览与状态" })).toHaveAttribute("aria-pressed", "true");

    // 验证 API Key 掩码输入（password 类型，不回显明文）
    const apiKeyInput = page.locator('input[type="password"][autocomplete="off"]').first();
    await expect(apiKeyInput).toBeVisible();
    await expect(apiKeyInput).toHaveValue("");

    // 验证配置保存（保存当前配置）
    await page.getByRole("button", { name: "保存配置" }).click();
    await expect(page.getByRole("status").filter({ hasText: "AI 模型与策略配置已保存。" })).toBeVisible({
      timeout: 15_000,
    });

    // 3. 桌面端 1440x900 亮色模式零横向溢出
    const desktopOverflowLight = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(desktopOverflowLight).toBeLessThanOrEqual(0);

    // 切换暗色主题并验证零横向溢出
    const themeToggle = page.getByRole("button", { name: /切换.*主题|深色|浅色|暗色|亮色/ }).first();
    if (await themeToggle.isVisible()) {
      await themeToggle.click();
    }
    const desktopOverflowDark = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(desktopOverflowDark).toBeLessThanOrEqual(0);

    // 4. 分区导航：切换到「决策引擎与熔断」
    await page.getByRole("button", { name: "决策引擎与熔断" }).click();
    await expect(page.getByText("请求状态、缓存与熔断态势")).toBeVisible();
    await expect(page.getByText("通知平面 (Notification)")).toBeVisible();

    // 5. 分区导航：切换到「审查历史」
    await page.getByRole("button", { name: "审查历史" }).click();
    await expect(page.getByText("PR AI 审查历史（只读）")).toBeVisible();
    // 真实无数据时显示「无数据」，有数据时显示表格
    const hasEmpty = await page.getByText("无数据").isVisible().catch(() => false);
    const hasTable = await page.getByRole("table").isVisible().catch(() => false);
    expect(hasEmpty || hasTable).toBe(true);

    // 6. 移动端 390x844 零横向溢出
    await page.setViewportSize({ width: 390, height: 844 });
    await page.getByRole("button", { name: "总览与状态" }).click();
    await expect(page.getByRole("heading", { name: "AI 审查与配置" })).toBeVisible();
    const mobileOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(mobileOverflow).toBeLessThanOrEqual(0);
  });
});
