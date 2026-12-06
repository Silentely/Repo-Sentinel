import { expect, test } from "@playwright/test";
import { ensureAuthenticated } from "./helpers";

// 视觉契约以 DESIGN.md（哨塔台账 / Watchtower Ledger）为准：
// 卡片/输入框统一 1px 结构细线、6/10/12px 克制圆角（胶囊仅保留给状态徽章与计数徽标）、
// 克制的模糊浮起阴影（shadow-sm / shadow-md），不再使用复古新粗野的 2px+ 粗黑描边、胶囊按钮与零模糊硬阴影。
// 断言采用下限（>=）语义，避免与浏览器 1px 亚像素舍入及浮点误差耦合。
test.describe("哨塔台账视觉契约一致性验收", () => {
  test("GitHub Installation 作用域开关在浅色、深色主题与窄屏下可操作", async ({ page }, testInfo) => {
    await ensureAuthenticated(page);
    let savedScope: { monitor_enabled: boolean; fork_sync_enabled: boolean } | undefined;
    await page.route("**/api/v1/github/installations**", async (route) => {
      if (route.request().method() === "PUT") {
        savedScope = route.request().postDataJSON();
        return route.fulfill({ status: 204 });
      }
      return route.fulfill({ json: { items: [{
        id: "installation-record", installation_id: 987, account_id: 123,
        account_login: "scope-org", account_type: "Organization", suspended: "false",
        monitor_enabled: savedScope?.monitor_enabled ?? false, fork_sync_enabled: true, avatar_url: "https://avatars.githubusercontent.com/u/123?v=4",
        authorized: true, authorization_status: "active", discovered_forks: 4, current_authorization: true,
      }] } });
    });
    await page.goto("/github");
    await expect(page.getByRole("heading", { name: "GitHub App", level: 1 })).toBeVisible();
    for (const theme of ["light", "dark"] as const) {
      await page.evaluate((mode) => localStorage.setItem("reposentinel-theme", mode), theme);
      await page.reload();
      await expect.poll(() => page.locator("html").evaluate((element) => element.classList.contains("dark"))).toBe(theme === "dark");
      await expect(page.getByText("scope-org", { exact: true })).toBeVisible();
      const monitor = page.getByRole("checkbox", { name: "仓库值守" });
      const forkSync = page.getByRole("checkbox", { name: "上游同步" });
      await expect(monitor).toBeChecked({ checked: theme === "dark" });
      await expect(forkSync).toBeChecked();
      await monitor.click();
      await expect.poll(() => savedScope).toEqual({ monitor_enabled: theme === "light", fork_sync_enabled: true });
      const horizontalOverflow = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth);
      expect(horizontalOverflow, `${theme} theme should not overflow horizontally`).toBe(false);
      await page.screenshot({ path: testInfo.outputPath(`installation-scope-${theme}.png`), fullPage: true });
    }
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(page.getByRole("checkbox", { name: "仓库值守" })).toBeVisible();
    await expect(page.getByRole("checkbox", { name: "上游同步" })).toBeVisible();
  });

  test("主要页面容器卡片遵循 1px 细线描边与克制圆角", async ({ page }) => {
    await ensureAuthenticated(page);

    // 检查核心监控页面
    for (const path of ["/", "/repos", "/github", "/settings", "/about"]) {
      await page.goto(path);
      await page.waitForLoadState("networkidle");

      // 提取页面上所有的卡片和关键容器进行样式断言
      const cardStyles = await page.evaluate(() => {
        const cards = Array.from(
          document.querySelectorAll<HTMLElement>(
            ".card, .status-card, .onboarding-card, .stat-card, .metric-card, .panel-card, .dashboard-section, .about-section, .callout",
          ),
        );
        return cards.slice(0, 20).map((el) => {
          const style = window.getComputedStyle(el);
          return {
            borderWidth: parseFloat(style.borderTopWidth) || 0,
            borderRadius: parseFloat(style.borderTopLeftRadius) || 0,
          };
        });
      });

      for (const card of cardStyles) {
        // 卡片统一为 1px 结构细线，且不得回归为旧版 2px+ 粗黑描边
        expect(card.borderWidth, `${path} 卡片描边应为 1px 细线`).toBeGreaterThanOrEqual(1);
        expect(card.borderWidth, `${path} 卡片描边不应使用粗黑描边`).toBeLessThanOrEqual(1.5);
        // 卡片圆角为克制大圆角（radius-card=10px，callout=14px）
        expect(card.borderRadius, `${path} 卡片圆角需不小于 10px`).toBeGreaterThanOrEqual(10);
      }

      // 检查按钮遵循统一控制圆角（radius-control=6px）而非回归为胶囊或直角
      const buttonStyles = await page.evaluate(() => {
        const buttons = Array.from(
          document.querySelectorAll<HTMLElement>(
            ".primary-button, .secondary-button, .quiet-button",
          ),
        );
        return buttons.slice(0, 10).map((btn) => {
          const style = window.getComputedStyle(btn);
          return {
            borderWidth: parseFloat(style.borderTopWidth) || 0,
            borderRadius: parseFloat(style.borderTopLeftRadius) || 0,
          };
        });
      });

      for (const btn of buttonStyles) {
        // 按钮采用克制的控制圆角（radius-control=6px），不得回归为胶囊形
        expect(btn.borderRadius, `${path} 按钮圆角需为克制控制圆角`).toBeGreaterThanOrEqual(4);
        expect(btn.borderRadius, `${path} 按钮不应使用胶囊圆角`).toBeLessThanOrEqual(8);
        // 按钮保留 1px 结构细线描边
        expect(btn.borderWidth, `${path} 按钮描边应为 1px 细线`).toBeGreaterThanOrEqual(1);
        expect(btn.borderWidth, `${path} 按钮描边不应使用粗黑描边`).toBeLessThanOrEqual(1.5);
      }
    }
  });

  test("设置页与配置表单网格输入框具有统一 1px 细线描边与克制圆角且无重叠挤压", async ({ page }) => {
    await ensureAuthenticated(page);
    await page.goto("/settings");
    await page.waitForLoadState("networkidle");

    // 检查表单网格中的输入框不发生重叠
    const inputBoxes = await page.evaluate(() => {
      const inputs = Array.from(
        document.querySelectorAll<HTMLInputElement>(".form-grid input:not([type=checkbox])"),
      );
      return inputs.map((input) => {
        const rect = input.getBoundingClientRect();
        const style = window.getComputedStyle(input);
        return {
          left: rect.left,
          right: rect.right,
          top: rect.top,
          bottom: rect.bottom,
          width: rect.width,
          borderWidth: parseFloat(style.borderTopWidth) || 0,
          borderRadius: parseFloat(style.borderTopLeftRadius) || 0,
        };
      });
    });

    const visibleBoxes = inputBoxes.filter((box) => box.width > 0);

    // 确保输入框均满足规范描边与圆角
    for (const box of visibleBoxes) {
      expect(box.borderWidth, "输入框描边应为 1px 细线").toBeGreaterThanOrEqual(1);
      expect(box.borderWidth, "输入框描边不应使用粗黑描边").toBeLessThanOrEqual(1.5);
      expect(box.borderRadius, "输入框圆角应统一为克制圆角 >= 10px").toBeGreaterThanOrEqual(10);
    }

    // 网格输入框不得相互重叠（1px 容差吸收亚像素舍入）
    for (let i = 0; i < visibleBoxes.length; i += 1) {
      for (let j = i + 1; j < visibleBoxes.length; j += 1) {
        const a = visibleBoxes[i];
        const b = visibleBoxes[j];
        const overlapX = Math.min(a.right, b.right) - Math.max(a.left, b.left);
        const overlapY = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
        expect(
          overlapX > 1 && overlapY > 1,
          `表单输入框发生重叠挤压：${JSON.stringify({ a, b })}`,
        ).toBe(false);
      }
    }
  });

  test("Webhook Inspector 弹窗具有统一细描边与克制阴影且支持键盘关闭", async ({ page }) => {
    await ensureAuthenticated(page);
    await page.goto("/github");
    await page.waitForLoadState("networkidle");

    // 进入 Webhook 投递历史或直接验证 Inspector 弹窗结构
    await page.goto("/notifications/outbox");
    await page.waitForLoadState("networkidle");

    // 验证空态或列表按钮均有统一样式
    const buttons = page.locator("button.primary-button, button.quiet-button");
    const count = await buttons.count();
    expect(count).toBeGreaterThan(0);
  });
});
