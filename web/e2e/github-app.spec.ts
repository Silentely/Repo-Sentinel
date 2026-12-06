import { expect, test } from "@playwright/test";
import { ensureAuthenticated } from "./helpers";

const MOCK_INSTALLATIONS = {
  items: [
    {
      id: "inst-user",
      installation_id: 101,
      account_id: 1001,
      account_login: "alice-personal",
      account_type: "User",
      suspended: "false",
      monitor_enabled: true,
      fork_sync_enabled: true,
      avatar_url: "https://avatars.githubusercontent.com/u/1001?v=4",
      authorized: true,
      authorization_status: "active",
      discovered_forks: 2,
      repository_count: 6,
      current_authorization: true,
    },
    {
      id: "inst-org",
      installation_id: 202,
      account_id: 2002,
      account_login: "enterprise-platform-engineering-organization-long-name",
      account_type: "Organization",
      suspended: "false",
      monitor_enabled: false,
      fork_sync_enabled: true,
      avatar_url: "https://avatars.githubusercontent.com/u/2002?v=4",
      authorized: true,
      authorization_status: "active",
      discovered_forks: 3,
      repository_count: 14,
      current_authorization: true,
    },
    {
      id: "inst-revoked",
      installation_id: 303,
      account_id: 3003,
      account_login: "former-revoked-org",
      account_type: "Organization",
      suspended: "false",
      monitor_enabled: false,
      fork_sync_enabled: false,
      avatar_url: "",
      authorized: false,
      authorization_status: "unavailable",
      discovered_forks: 0,
      repository_count: 2,
      current_authorization: false,
    },
    {
      id: "inst-reinstall",
      installation_id: 404,
      account_id: 4004,
      account_login: "reinstalled-org",
      account_type: "Organization",
      suspended: "false",
      monitor_enabled: false,
      fork_sync_enabled: false,
      avatar_url: "",
      authorized: false,
      authorization_status: "reinstall",
      discovered_forks: 0,
      repository_count: 1,
      current_authorization: true,
    },
  ],
};

test("GitHub App 页面：桌面/移动端零溢出、亮暗主题、筛选、视图切换与能力矩阵抽屉", async ({ page }) => {
  await ensureAuthenticated(page);

  const scopeUpdates: Array<{ url: string; body: unknown }> = [];
  const capUpdates: Array<{ url: string; body: unknown }> = [];

  await page.route("**/api/v1/github/installations", (route) =>
    route.fulfill({ json: MOCK_INSTALLATIONS }),
  );
  await page.route("**/api/v1/github/installations/*/scope", (route) => {
    scopeUpdates.push({ url: route.request().url(), body: route.request().postDataJSON() });
    return route.fulfill({ status: 204 });
  });
  await page.route("**/api/v1/github/installations/*/capabilities", (route) => {
    const id = Number(route.request().url().split("/").slice(-2, -1)[0]);
    if (route.request().method() === "PUT") {
      const body = route.request().postDataJSON();
      capUpdates.push({ url: route.request().url(), body });
      return route.fulfill({
        json: {
          installation_id: id,
          account_id: id * 10,
          account_login: id === 101 ? "alice-personal" : "enterprise-platform-engineering-organization-long-name",
          account_type: id === 101 ? "User" : "Organization",
          monitor_enabled: id === 101,
          fork_sync_enabled: true,
          items: [
            { module: "issues", enabled: body.module === "issues" ? Boolean(body.enabled) : true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
            { module: "pull_requests", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
            { module: "actions", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
            { module: "security", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
            { module: "fork_sync", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
            { module: "ai_review", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
          ],
        },
      });
    }
    return route.fulfill({
      json: {
        installation_id: id,
        account_id: id * 10,
        account_login: id === 101 ? "alice-personal" : "enterprise-platform-engineering-organization-long-name",
        account_type: id === 101 ? "User" : "Organization",
        monitor_enabled: id === 101,
        fork_sync_enabled: true,
        items: [
          { module: "issues", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
          { module: "pull_requests", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
          { module: "actions", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
          { module: "security", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
          { module: "fork_sync", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
          { module: "ai_review", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
        ],
      },
    });
  });

  // 桌面 1440x900 + 亮/暗主题
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/github");

  for (const theme of ["light", "dark"] as const) {
    await page.evaluate((mode) => localStorage.setItem("reposentinel-theme", mode), theme);
    await page.reload();
    await expect.poll(() => page.locator("html").evaluate((el) => el.classList.contains("dark"))).toBe(theme === "dark");
    await expect(page.getByText("alice-personal")).toBeVisible();
    await expect(page.getByText("former-revoked-org")).toBeVisible();
    await expect(page.getByText("reinstalled-org")).toBeVisible();
    await expect(page.getByText("已撤权", { exact: true })).toBeVisible();
    await expect(page.getByText("待重装", { exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)).toBe(false);
  }

  // 账户类型筛选
  await page.getByLabel("账户类型筛选").selectOption("organization");
  await expect(page.getByText("alice-personal")).toHaveCount(0);
  await expect(page.getByText("enterprise-platform-engineering-organization-long-name")).toBeVisible();
  await page.getByLabel("账户类型筛选").selectOption("all");

  // 切换卡片视图
  await page.getByRole("button", { name: "卡片" }).click();
  await expect(page.getByRole("button", { name: "配置能力矩阵" }).first()).toBeVisible();

  // 打开能力矩阵抽屉并修改模块开关
  await page.getByRole("button", { name: "配置能力矩阵" }).first().click();
  const drawer = page.getByRole("dialog", { name: "账户作用域与模块能力矩阵" });
  await expect(drawer).toBeVisible();
  await drawer.locator('[data-module="issues"]').getByLabel("启用模块").click();
  await expect.poll(() => capUpdates.length).toBe(1);
  await drawer.getByRole("button", { name: "关闭面板" }).click();

  // 清理入口可见
  await expect(page.getByRole("region", { name: "清理值守数据" })).toBeVisible();

  // 移动端 390x844 零横向溢出
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.getByText("alice-personal")).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)).toBe(false);
});
