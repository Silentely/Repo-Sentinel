import { expect, test } from "@playwright/test";

import { ensureAuthenticated } from "./helpers";

const MOCK_REPOS = [
  {
    id: "repo-1",
    full_name: "acme-org/very-long-service-repository-name-alpha",
    name: "very-long-service-repository-name-alpha",
    archived: false,
    disabled: false,
  },
  {
    id: "repo-2",
    full_name: "personal-user/web-console",
    name: "web-console",
    archived: false,
    disabled: false,
  },
];

const MOCK_INSTALLATIONS = [
  { id: "inst-1", account_login: "acme-org", account_type: "Organization" },
  { id: "inst-2", account_login: "personal-user", account_type: "User" },
];

const MOCK_ALERTS = [
  {
    id: "sec-1",
    repository_id: "repo-1",
    repository_full_name: "acme-org/very-long-service-repository-name-alpha",
    alert_kind: "dependabot",
    alert_number: 101,
    state: "open",
    severity: "critical",
    rule_or_dependency: "openssl >= 3.0.0 remote code execution vulnerability_with_very_long_identifier_for_overflow_check",
    html_url: "https://github.com/acme-org/very-long-service-repository-name-alpha/security/dependabot/101",
    source_updated_at: "2026-12-06T09:00:00Z",
    ignored: false,
  },
  {
    id: "sec-2",
    repository_id: "repo-1",
    repository_full_name: "acme-org/very-long-service-repository-name-alpha",
    alert_kind: "code_scanning",
    alert_number: 102,
    state: "open",
    severity: "high",
    rule_or_dependency: "go/sql-injection",
    html_url: "https://github.com/acme-org/very-long-service-repository-name-alpha/security/code-scanning/102",
    source_updated_at: "2026-12-06T08:00:00Z",
    ignored: false,
  },
  {
    id: "sec-3",
    repository_id: "repo-2",
    repository_full_name: "personal-user/web-console",
    alert_kind: "secret_scanning",
    alert_number: 103,
    state: "open",
    severity: "medium",
    rule_or_dependency: "github_personal_access_token",
    html_url: "https://github.com/personal-user/web-console/security/secret-scanning/103",
    source_updated_at: "2026-12-05T08:00:00Z",
    ignored: false,
  },
];

async function mockSecurityApi(page: import("@playwright/test").Page) {
  await page.route("**/api/v1/security-alerts**", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ items: MOCK_ALERTS, total: MOCK_ALERTS.length, page: 1, per_page: 100 }),
    });
  });
  await page.route("**/api/v1/repositories**", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ items: MOCK_REPOS, total: MOCK_REPOS.length, page: 1, per_page: 100 }),
    });
  });
  await page.route("**/api/v1/installations**", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ items: MOCK_INSTALLATIONS }),
    });
  });
}

test.describe("Security 模块重构验收", () => {
  test("桌面端 1440x900：总览指标联动、筛选、URL 恢复、展开行、详情抽屉、亮暗主题与零横向溢出", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await ensureAuthenticated(page);
    await mockSecurityApi(page);

    await page.goto("/security");
    await expect(page.getByRole("heading", { name: "安全告警" })).toBeVisible();
    await expect(page.getByText("go/sql-injection")).toBeVisible();

    // 验证桌面端零横向溢出
    const desktopOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth > window.innerWidth,
    );
    expect(desktopOverflow).toBe(false);

    // 点击「严重 / 高危」总览指标，列表严格联动为 2 条
    await page.getByText("严重 / 高危").click();
    await expect(page.getByText("github_personal_access_token")).toBeHidden();
    await expect(page.getByText("go/sql-injection")).toBeVisible();
    expect(page.url()).toContain("severity=critical_high");

    // 刷新页面验证 URL 筛选恢复
    await page.reload();
    await expect(page.getByText("go/sql-injection")).toBeVisible();
    await expect(page.getByText("github_personal_access_token")).toBeHidden();

    // 展开行与打开详情抽屉
    await page.getByRole("button", { name: "展开告警详情" }).first().click();
    await expect(page.getByRole("button", { name: "查看完整详情" })).toBeVisible();
    await page.getByRole("button", { name: "查看完整详情" }).click();
    const drawer = page.getByRole("dialog", { name: /安全告警 #101 详情/ });
    await expect(drawer).toBeVisible();
    await expect(drawer.getByText("无数据").first()).toBeVisible();
    await page.getByRole("button", { name: "关闭面板" }).click();
    await expect(drawer).toBeHidden();

    // 暗色主题切换验证零横向溢出
    await page.evaluate(() => document.documentElement.setAttribute("data-theme", "dark"));
    const darkOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth > window.innerWidth,
    );
    expect(darkOverflow).toBe(false);
  });

  test("移动端 390x844：响应式布局与零横向溢出", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await ensureAuthenticated(page);
    await mockSecurityApi(page);

    await page.goto("/security");
    await expect(page.getByRole("heading", { name: "安全告警" })).toBeVisible();
    await expect(page.getByText("go/sql-injection")).toBeVisible();

    const mobileOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth > window.innerWidth,
    );
    expect(mobileOverflow).toBe(false);
  });
});
