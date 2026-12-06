import { expect, test, type Page } from "@playwright/test";

import { ensureAuthenticated } from "./helpers";

const now = Date.now();
const isoAgo = (minutes: number) => new Date(now - minutes * 60_000).toISOString();

const MOCK_REPOS = [
  {
    id: "repo-1",
    owner: "octo",
    name: "core-platform-service",
    full_name: "octo/core-platform-service",
    type: "github_app",
    installation_id: "101",
    is_archived: false,
    enabled: true,
    html_url: "https://github.com/octo/core-platform-service",
  },
  {
    id: "repo-2",
    owner: "acme-org",
    name: "frontend-design-system-monorepo",
    full_name: "acme-org/frontend-design-system-monorepo",
    type: "github_app",
    installation_id: "202",
    is_archived: false,
    enabled: true,
    html_url: "https://github.com/acme-org/frontend-design-system-monorepo",
  },
];

const MOCK_INSTALLATIONS = [
  {
    installation_id: 101,
    account_login: "octo",
    account_type: "User",
    monitor_enabled: true,
    fork_sync_enabled: true,
  },
  {
    installation_id: 202,
    account_login: "acme-org",
    account_type: "Organization",
    monitor_enabled: true,
    fork_sync_enabled: false,
  },
];

const MOCK_RUNS = [
  {
    id: "run-1",
    workflow_name: "CI Build & Integration Test Pipeline (Go + Node)",
    run_number: 420,
    head_branch: "main",
    conclusion: "failure",
    status: "completed",
    html_url: "https://github.com/octo/core-platform-service/actions/runs/420",
    repository_id: "repo-1",
    repository_full_name: "octo/core-platform-service",
    actor: "alice",
    event: "push",
    run_attempt: 2,
    run_started_at: isoAgo(35),
    run_completed_at: isoAgo(30),
    ignored: false,
  },
  {
    id: "run-2",
    workflow_name: "Frontend Lint & Production Build",
    run_number: 188,
    head_branch: "feat/actions-redesign",
    conclusion: "success",
    status: "completed",
    html_url: "https://github.com/acme-org/frontend-design-system-monorepo/actions/runs/188",
    repository_id: "repo-2",
    repository_full_name: "acme-org/frontend-design-system-monorepo",
    actor: "bob",
    event: "pull_request",
    run_attempt: 1,
    run_started_at: isoAgo(20),
    run_completed_at: isoAgo(18),
    ignored: false,
  },
  {
    id: "run-3",
    workflow_name: "Nightly E2E Regression Suite",
    run_number: 77,
    head_branch: "main",
    conclusion: "timed_out",
    status: "completed",
    html_url: "https://github.com/octo/core-platform-service/actions/runs/77",
    repository_id: "repo-1",
    repository_full_name: "octo/core-platform-service",
    actor: "ci-bot",
    event: "schedule",
    run_attempt: 1,
    run_started_at: isoAgo(90),
    ignored: false,
  },
  {
    id: "run-4",
    workflow_name: "Deploy Staging Environment",
    run_number: 12,
    head_branch: "main",
    conclusion: null,
    status: "in_progress",
    html_url: "https://github.com/octo/core-platform-service/actions/runs/12",
    repository_id: "repo-1",
    repository_full_name: "octo/core-platform-service",
    actor: "alice",
    event: "workflow_dispatch",
    run_attempt: 1,
    run_started_at: isoAgo(5),
    ignored: false,
  },
];

async function mockActionsApi(page: Page) {
  await page.route("**/api/v1/repositories**", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ items: MOCK_REPOS, total: MOCK_REPOS.length }),
    });
  });

  await page.route("**/api/v1/github/installations**", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ items: MOCK_INSTALLATIONS, total: MOCK_INSTALLATIONS.length }),
    });
  });

  await page.route("**/api/v1/actions/insights**", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        total_runs: 4,
        success_runs: 1,
        failed_runs: 2,
        cancelled_runs: 0,
        success_rate: 33.3,
        avg_duration_seconds: 210,
        median_duration_seconds: 180,
        p95_duration_seconds: 300,
        top_failing_workflows: [],
        failure_clusters: [],
      }),
    });
  });

  await page.route("**/api/v1/workflow-runs**", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ items: MOCK_RUNS, total: MOCK_RUNS.length }),
    });
  });
}

test.describe("Actions 模块浏览器验收", () => {
  test("桌面端 1440x900：指标联动、筛选、展开行、详情抽屉、亮暗主题与无横向溢出", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await ensureAuthenticated(page);
    await mockActionsApi(page);

    const consoleErrors: string[] = [];
    page.on("pageerror", (err) => consoleErrors.push(err.message));
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });

    await page.goto("/actions");
    await expect(page.getByRole("heading", { name: "Actions", exact: true })).toBeVisible();
    await expect(page.locator("table.actions-table tbody tr")).toHaveCount(4);

    // 验证桌面端无横向溢出
    const desktopOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(desktopOverflow).toBeLessThanOrEqual(0);

    // 指标联动筛选：点击「失败运行」指标卡 -> 表格过滤为 2 行
    await page.getByRole("button", { name: /失败运行/ }).click();
    await expect(page.locator("table.actions-table tbody tr")).toHaveCount(2);
    await expect(page).toHaveURL(/status=failure/);

    // 刷新页面验证 URL 状态恢复
    await page.reload();
    await expect(page.locator("table.actions-table tbody tr")).toHaveCount(2);

    // 展开第一行查看失败归因与重试记录
    await page.getByRole("button", { name: "展开运行详情" }).first().click();
    await expect(page.getByText(/失败归因：构建或测试失败/)).toBeVisible();

    // 打开右侧详情抽屉
    await page.getByRole("button", { name: "查看完整详情" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText(/CI Build & Integration Test Pipeline/)).toBeVisible();
    await page.getByRole("button", { name: "关闭面板" }).click();
    await expect(dialog).toBeHidden();

    // 切换暗色/亮色主题并检查无横向溢出
    await page.evaluate(() => {
      document.documentElement.dataset.theme = "dark";
    });
    const darkOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(darkOverflow).toBeLessThanOrEqual(0);

    await page.evaluate(() => {
      document.documentElement.dataset.theme = "light";
    });
    expect(consoleErrors).toEqual([]);
  });

  test("移动端 390x844：布局自适应且无横向溢出", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await ensureAuthenticated(page);
    await mockActionsApi(page);

    await page.goto("/actions");
    await expect(page.getByRole("heading", { name: "Actions", exact: true })).toBeVisible();
    await expect(page.locator("table.actions-table")).toBeVisible();

    const mobileOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(mobileOverflow).toBeLessThanOrEqual(0);
  });
});
