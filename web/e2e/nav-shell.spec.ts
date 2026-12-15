import { expect, test } from "@playwright/test";

import { ensureAuthenticated } from "./helpers";

const EXPECTED_GROUPS = ["概览", "工作区", "自动化与运维", "系统"];

test.describe("全站导航壳层：桌面端 (1440x900)", () => {
  test.skip(({ isMobile }) => isMobile, "仅校验桌面端视口");

  test("侧边栏分组、激活态、亮暗切换、Cmd+K 与零横向溢出", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await ensureAuthenticated(page);

    // 1. 侧边栏语义分组与激活态
    const groupLabels = await page.locator("#app-sidebar .app-nav__label").allTextContents();
    expect(groupLabels.map((t) => t.trim())).toEqual(EXPECTED_GROUPS);

    await expect(page.locator('#app-sidebar a[aria-current="page"]')).toHaveText("仪表盘");

    await page.locator("#app-sidebar").getByRole("link", { name: "任务中心" }).click();
    await expect(page).toHaveURL(/\/tasks$/);
    await expect(page.locator('#app-sidebar a[aria-current="page"]')).toHaveText("任务中心");

    // 2. 亮暗主题切换
    const themeSelect = page.getByLabel("主题");
    await expect(themeSelect).toBeVisible();
    await themeSelect.selectOption("dark");
    expect(await page.evaluate(() => document.documentElement.classList.contains("dark"))).toBe(true);
    await themeSelect.selectOption("light");
    expect(await page.evaluate(() => document.documentElement.classList.contains("dark"))).toBe(false);

    // 3. Cmd+K 命令面板：分组与侧边栏一致 + 搜索跳转
    await page.getByRole("button", { name: "打开全局指令面板" }).click();
    const dialog = page.getByRole("dialog", { name: "全局指令面板" });
    await expect(dialog).toBeVisible();

    const paletteGroups = await dialog.locator(".command-palette-group__label").allTextContents();
    expect(paletteGroups.map((t) => t.trim())).toEqual([...EXPECTED_GROUPS, "快捷操作", "危险动作"]);

    await dialog.getByPlaceholder(/输入指令或搜索/).fill("上游同步");
    await dialog.locator(".command-palette-item", { hasText: "上游同步" }).click();
    await expect(page).toHaveURL(/\/fork-sync$/);
    await expect(dialog).toBeHidden();
    await expect(page.locator('#app-sidebar a[aria-current="page"]')).toHaveText("上游同步");

    // 4. 零横向溢出
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(overflow, "桌面端 1440x900 不应出现横向滚动条").toBeLessThanOrEqual(1);
  });
});

test.describe("全站导航壳层：移动端 (390x844)", () => {
  test.skip(({ isMobile }) => !isMobile, "仅校验移动端视口");

  test("抽屉分组、跳转收起、Cmd+K、亮暗切换与零横向溢出", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await ensureAuthenticated(page);

    const sidebar = page.locator("#app-sidebar");
    const menuButton = page.getByRole("button", { name: "打开导航菜单" });
    await expect(menuButton).toBeVisible({ timeout: 15_000 });
    await expect(sidebar).toBeHidden();

    // 1. 打开抽屉并校验四大分组
    await menuButton.click();
    await expect(sidebar).toBeVisible();
    const groupLabels = await sidebar.locator(".app-nav__label").allTextContents();
    expect(groupLabels.map((t) => t.trim())).toEqual(EXPECTED_GROUPS);

    // 2. 点击入口跳转并自动收起，顶栏标题同步更新
    await sidebar.getByRole("link", { name: "AI 审查与配置" }).click();
    await expect(page).toHaveURL(/\/ai$/);
    await expect(sidebar).toBeHidden();
    await expect(page.locator(".app-topbar__title--mobile")).toHaveText("AI 审查与配置");

    // 3. 移动端 Cmd+K 入口与分组
    await page.getByRole("button", { name: "打开全局指令面板" }).click();
    const dialog = page.getByRole("dialog", { name: "全局指令面板" });
    await expect(dialog).toBeVisible();
    const paletteGroups = await dialog.locator(".command-palette-group__label").allTextContents();
    expect(paletteGroups.map((t) => t.trim())).toEqual([...EXPECTED_GROUPS, "快捷操作", "危险动作"]);
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();

    // 4. 移动端暗色与亮色模式下均零横向溢出
    await page.emulateMedia({ colorScheme: "dark" });
    const darkOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(darkOverflow, "移动端 390x844 暗色模式不应出现横向滚动条").toBeLessThanOrEqual(1);

    await page.emulateMedia({ colorScheme: "light" });
    const lightOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(lightOverflow, "移动端 390x844 亮色模式不应出现横向滚动条").toBeLessThanOrEqual(1);
  });
});
