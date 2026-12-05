import { expect, test } from "@playwright/test";

import { ensureAuthenticated } from "./helpers";

test("停用和恢复 Fork 后更新仓库状态", async ({ page }) => {
  await ensureAuthenticated(page);
  let disabled = false;
  const emptyPage = { items: [], page: 1, page_size: 20, total: 0 };
  await page.route("**/api/v1/fork-sync/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("/settings")) return route.fulfill({ json: { enabled: false } });
    if (path.endsWith("/runs")) return route.fulfill({ json: emptyPage });
    if (path.endsWith("/overview")) return route.fulfill({ json: { disabled: Number(disabled) } });
    if (path.endsWith("/disable") || path.endsWith("/restore")) {
      expect(route.request().method()).toBe("PUT");
      expect(route.request().postDataJSON().repository_ids).toEqual([42]);
      disabled = path.endsWith("/disable");
      return route.fulfill({ json: { repository_ids: [42], disabled } });
    }
    if (path.endsWith("/repositories")) {
      return route.fulfill({ json: { ...emptyPage, total: 1, items: [{
        github_repo_id: 42, full_name: "example/widget", authorized: true,
        user_disabled: disabled, strategy: disabled ? "disabled" : "pr",
        status: disabled ? "user_disabled" : "behind",
      }] } });
    }
    return route.fulfill({ status: 404 });
  });
  await page.goto("/fork-sync");
  await page.getByRole("button", { name: "Fork 仓库", exact: true }).click();
  const row = page.getByRole("row").filter({ hasText: "example/widget" });
  await row.getByRole("button", { name: "停用", exact: true }).click();
  await expect(row.getByText("已停用", { exact: true }).first()).toBeVisible();
  await expect(row.getByRole("button", { name: "检查", exact: true })).toBeDisabled();
  await row.getByRole("button", { name: "恢复", exact: true }).click();
  await expect(row.getByText("通过 PR", { exact: true })).toBeVisible();
  await row.getByRole("checkbox").check();
  await page.getByRole("button", { name: "批量停用", exact: true }).click();
  await expect(row.getByRole("button", { name: "恢复", exact: true })).toBeVisible();
  await row.getByRole("checkbox").check();
  await page.getByRole("button", { name: "批量恢复", exact: true }).click();
  await expect(row.getByRole("button", { name: "检查", exact: true })).toBeEnabled();
});

test("预演选定的 Fork 并在刷新后恢复运行进度", async ({ page }) => {
  await ensureAuthenticated(page);
  let status = "";
  let requestBody: unknown;
  const repository = {
    github_repo_id: 42, full_name: "example/widget", parent_full_name: "upstream/widget",
    default_branch: "main", parent_default_branch: "trunk", authorized: true, archived: false,
    disabled: false, visibility: "public", ahead: 0, behind: 4, strategy: "monitor", status: "behind",
  };
  const run = {
    id: "fork-run-fixture", trigger: "manual", mode: "dry_run", total: 1, processed: 0,
    failed: 0, pending_pr: 0, created_at: "2026-12-05T00:00:00Z",
  };

  await page.route("**/api/v1/fork-sync/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("/overview")) return route.fulfill({ json: { total: 1, current: 0, behind: 1, diverged: 0, pending_pr: 0, failed: 0 } });
    if (path.endsWith("/settings")) return route.fulfill({ json: { enabled: false } });
    if (path.endsWith("/repositories")) return route.fulfill({ json: { items: [repository], page: 1, page_size: 20, total: 1 } });
    if (path.endsWith("/runs") && route.request().method() === "POST") {
      requestBody = route.request().postDataJSON();
      status = "running";
      return route.fulfill({ status: 202, json: { id: run.id } });
    }
    if (path.endsWith("/runs")) {
      return route.fulfill({ json: { items: status ? [{ ...run, status }] : [], page: 1, page_size: 20, total: status ? 1 : 0 } });
    }
    if (path.endsWith("/cancel")) {
      status = "cancelled";
      return route.fulfill({ status: 204 });
    }
    if (path.endsWith(run.id)) {
      return route.fulfill({
        json: {
          ...run, status,
          items: [{
            id: "item-fixture", github_repo_id: 42, repository: "example/widget", parent_full_name: "upstream/widget",
            strategy: "monitor", status: "failed", attempts: 2, error_code: "parent_unavailable", error_message: "无法读取上游",
            attempt_history: [
              { number: 1, started_at: "2026-12-05T00:00:00Z", finished_at: "2026-12-05T00:00:01Z", duration_ms: 1000, result: "failed", error_code: "github_rate_limited" },
              { number: 2, started_at: "2026-12-05T00:00:02Z", finished_at: "2026-12-05T00:00:03Z", duration_ms: 1000, result: "failed", error_code: "parent_unavailable" },
            ],
          }],
        },
      });
    }
    return route.fulfill({ status: 404 });
  });

  await page.goto("/fork-sync");
  await expect(page.getByRole("heading", { name: "上游同步" })).toBeVisible();
  await expect(page.getByText("自动同步已关闭，手动操作仍可用")).toBeVisible();
  await expect(page.getByRole("button", { name: "同步已启用仓库" })).toBeEnabled();
  await page.getByRole("button", { name: "Fork 仓库", exact: true }).click();
  await page.getByRole("checkbox", { name: "选择 example/widget", exact: true }).check();
  await expect(page.getByRole("button", { name: "同步所选" })).toBeEnabled();
  await expect(page.getByRole("button", { name: "同步", exact: true })).toBeEnabled();
  await expect(page.getByText("上游 upstream/widget · trunk")).toBeVisible();
  await page.getByRole("button", { name: "预演所选" }).click();
  await expect(page.getByText("无法读取上游")).toBeVisible();
  expect(requestBody).toEqual({ mode: "dry_run", repository_ids: [42] });

  await page.reload();
  await expect(page.getByRole("progressbar", { name: "当前任务进度" })).toBeVisible();
  await page.getByRole("button", { name: "查看进度" }).click();
  await expect(page.getByText("parent_unavailable").first()).toBeVisible();
  await page.getByText("尝试记录（2）").click();
  const history = page.getByRole("list", { name: "重试记录" });
  await expect(history.getByRole("listitem")).toHaveCount(2);
  await expect(history.getByRole("listitem").first()).toContainText("1000 ms");
  await expect(history.getByRole("listitem").first()).toContainText("github_rate_limited");
  await page.getByRole("button", { name: "取消本次运行" }).click();
  await page.getByRole("dialog", { name: "取消同步任务" }).getByRole("button", { name: "确认取消" }).click();
  await expect(page.getByText("已取消", { exact: true })).toBeVisible();
  await expect(page.getByRole("progressbar", { name: "当前任务进度" })).toHaveCount(0);
});
