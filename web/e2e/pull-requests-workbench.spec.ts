import { expect, test } from "@playwright/test";
import path from "node:path";

import { ensureAuthenticated } from "./helpers";

const MOCK_REPOS = [
  { id: "repo-1", full_name: "acme/alpha", name: "alpha", archived: false, disabled: false },
  { id: "repo-2", full_name: "beta-org/service", name: "service", archived: false, disabled: false },
];

const MOCK_PRS = [
  {
    id: "pr-ready-1",
    kind: "pull_request",
    number: 201,
    title: "feat: unify pull requests workbench with fork sync design system",
    state: "open",
    html_url: "https://github.com/acme/alpha/pull/201",
    author: "alice",
    repository_id: "repo-1",
    repository_full_name: "acme/alpha",
    review_decision: "approved",
    reviewers: ["bob"],
    check_status: "success",
    checks_total: 5,
    checks_passed: 5,
    labels: ["enhancement", "frontend"],
    source_updated_at: "2026-12-06T08:00:00Z",
  },
  {
    id: "pr-blocked-2",
    kind: "pull_request",
    number: 202,
    title: "fix: resolve flaky integration test on long_branch_name_without_spaces_for_overflow_check",
    state: "open",
    html_url: "https://github.com/beta-org/service/pull/202",
    author: "dependabot[bot]",
    author_is_bot: true,
    repository_id: "repo-2",
    repository_full_name: "beta-org/service",
    review_decision: "changes_requested",
    reviewers: ["carol"],
    check_status: "failure",
    checks_total: 4,
    checks_passed: 2,
    labels: ["bug", "ci"],
    source_updated_at: "2026-12-06T09:00:00Z",
  },
  {
    id: "pr-pending-3",
    kind: "pull_request",
    number: 203,
    title: "chore: upgrade dependencies and refresh lockfile",
    state: "open",
    html_url: "https://github.com/acme/alpha/pull/203",
    author: "dave",
    repository_id: "repo-1",
    repository_full_name: "acme/alpha",
    review_decision: "pending",
    reviewers: ["alice"],
    check_status: "pending",
    checks_total: 3,
    checks_passed: 1,
    source_updated_at: "2026-12-06T09:30:00Z",
  },
];

async function setupPRRoutes(page: import("@playwright/test").Page) {
  await page.route("**/api/v1/repositories*", async (route) => {
    if (route.request().method() === "GET") {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ items: MOCK_REPOS, total: MOCK_REPOS.length }),
      });
      return;
    }
    await route.continue();
  });

  await page.route("**/api/v1/work-items?*", async (route) => {
    const url = new URL(route.request().url());
    if (url.searchParams.get("kind") !== "pull_request") {
      await route.continue();
      return;
    }
    let items = [...MOCK_PRS];
    const state = url.searchParams.get("state");
    if (state) items = items.filter((it) => it.state === state);
    const review = url.searchParams.get("review");
    if (review) items = items.filter((it) => it.review_decision === review);
    const check = url.searchParams.get("check");
    if (check === "passed") items = items.filter((it) => it.check_status === "success");
    if (check === "failed") items = items.filter((it) => it.check_status === "failure");
    if (check === "pending") items = items.filter((it) => it.check_status === "pending");

    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ items, total: items.length, page: 1, per_page: 20 }),
    });
  });

  await page.route("**/api/v1/work-items/pr-ready-1/ai-review", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        summary: "代码结构清晰，测试覆盖充分，可安全合入。",
        score: 92,
        confidence: 5,
        category: "Feature",
        merge_risk: "Minimal",
        maintainer_verdict: "Ready to Merge",
        reviewed_at: "2026-12-06T08:30:00Z",
        head_sha: "abc1234",
      }),
    });
  });
}

test.describe("Pull Requests 工作台视觉与交互验收", () => {
  test("桌面 1440x900 亮暗主题、筛选、指标联动、展开行、抽屉、AI 审查与批量操作", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await ensureAuthenticated(page);
    await setupPRRoutes(page);

    const consoleErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => consoleErrors.push(err.message));

    await page.goto("/pull-requests");
    await expect(page.getByRole("heading", { name: "Pull Requests" })).toBeVisible();
    await expect(page.getByText("feat: unify pull requests workbench")).toBeVisible();

    // 亮色模式无横向溢出 + 截图
    const lightOverflow = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
    }));
    expect(lightOverflow.scrollWidth).toBeLessThanOrEqual(lightOverflow.innerWidth);
    await page.screenshot({
      path: path.resolve("..", ".test-run-data", "pr-desktop-1440-light.png"),
      fullPage: true,
    });

    // 指标点击联动筛选：点击「受阻 / 需关注」(1) -> 表格数据行应为 1 行
    await page.getByRole("button", { name: /受阻 \/ 需关注/ }).click();
    await expect(page.locator("table.pr-table tbody tr")).toHaveCount(1);
    await expect(page.getByText("#202")).toBeVisible();

    // 恢复全部
    await page.getByRole("button", { name: /当前视图 PR/ }).click();
    await expect(page.locator("table.pr-table tbody tr")).toHaveCount(3);

    // 筛选：Review / Checks / Merge Readiness
    await page.getByLabel("审核状态").selectOption("approved");
    await expect(page.locator("table.pr-table tbody tr")).toHaveCount(1);
    await page.getByLabel("审核状态").selectOption("");
    await expect(page.locator("table.pr-table tbody tr")).toHaveCount(3);

    await page.getByLabel("检查状态").selectOption("failed");
    await expect(page.locator("table.pr-table tbody tr")).toHaveCount(1);
    await page.getByLabel("检查状态").selectOption("");

    await page.getByLabel("Merge Readiness").selectOption("pending");
    await expect(page.locator("table.pr-table tbody tr")).toHaveCount(1);
    await page.getByLabel("Merge Readiness").selectOption("");
    await expect(page.locator("table.pr-table tbody tr")).toHaveCount(3);

    // 展开行 + AI 审查入口
    await page.getByRole("button", { name: "展开 #201 详情" }).click();
    await expect(page.getByText("CI Checks 汇总")).toBeVisible();
    await page.getByRole("button", { name: "AI 代码审查报告" }).first().click();
    await expect(page.getByText("代码结构清晰，测试覆盖充分，可安全合入。")).toBeVisible();

    // 右侧详情抽屉
    await page.getByRole("button", { name: "详情", exact: true }).first().click();
    await expect(page.getByRole("dialog", { name: "PR #201 详情" })).toBeVisible();
    await page.getByRole("button", { name: "关闭面板" }).click();
    await expect(page.getByRole("dialog", { name: "PR #201 详情" })).toBeHidden();

    // 批量操作栏
    await page.getByLabel("选择 #201").check();
    await expect(page.getByText("已选择 1 条 PR")).toBeVisible();
    await expect(page.getByRole("button", { name: "批量归档" })).toBeVisible();
    await page.getByRole("button", { name: "取消选择" }).click();

    // 暗色主题无横向溢出 + 截图
    await page.evaluate(() => {
      document.documentElement.setAttribute("data-theme", "dark");
    });
    const darkOverflow = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
    }));
    expect(darkOverflow.scrollWidth).toBeLessThanOrEqual(darkOverflow.innerWidth);
    await page.screenshot({
      path: path.resolve("..", ".test-run-data", "pr-desktop-1440-dark.png"),
      fullPage: true,
    });

    expect(consoleErrors).toEqual([]);
  });

  test("移动端 390x844 亮暗主题无横向溢出", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await ensureAuthenticated(page);
    await setupPRRoutes(page);

    const consoleErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => consoleErrors.push(err.message));

    await page.goto("/pull-requests");
    await expect(page.getByRole("heading", { name: "Pull Requests" })).toBeVisible();
    await expect(page.getByText("feat: unify pull requests workbench")).toBeVisible();

    const lightOverflow = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
    }));
    expect(lightOverflow.scrollWidth).toBeLessThanOrEqual(lightOverflow.innerWidth);
    await page.screenshot({
      path: path.resolve("..", ".test-run-data", "pr-mobile-390-light.png"),
      fullPage: true,
    });

    await page.evaluate(() => {
      document.documentElement.setAttribute("data-theme", "dark");
    });
    const darkOverflow = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
    }));
    expect(darkOverflow.scrollWidth).toBeLessThanOrEqual(darkOverflow.innerWidth);
    await page.screenshot({
      path: path.resolve("..", ".test-run-data", "pr-mobile-390-dark.png"),
      fullPage: true,
    });

    expect(consoleErrors).toEqual([]);
  });
});
