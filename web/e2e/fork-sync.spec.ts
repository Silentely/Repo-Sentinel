import { expect, test } from "@playwright/test";

import { ensureAuthenticated } from "./helpers";

test("按账户筛选并管理自定义分支映射", async ({ page }, testInfo) => {
  await ensureAuthenticated(page);
  await page.route("**/api/v1/github/installations", (route) => route.fulfill({ json: { items: [
    { installation_id: 1, account_login: "personal", account_type: "User" },
    { installation_id: 2, account_login: "team", account_type: "Organization" },
  ] } }));
  const repository = { github_repo_id: 42, installation_id: 2, full_name: "team/widget", authorized: true,
    default_branch: "main", parent_default_branch: "trunk", strategy: "monitor", status: "behind" };
  const empty = { items: [], page: 1, page_size: 20, total: 0 };
  type Mapping = { id: string; config_version: string; source_branch: string; target_branch: string; enabled: boolean };
  let mappings: Mapping[] = [];
  let submittedRun: unknown;
  let version = 0;
  let conflict = false;
  const latestSync = {
    id: "sync-fixture", mode: "sync", status: "partial_success", finished_at: "2026-12-05T00:00:00Z",
    total: 4, processed: 4, succeeded: 3, failed: 1, skipped: 0, cancelled: 0, disabled: 2,
  };
  await page.route("**/api/v1/fork-sync/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    if (path.endsWith("/settings")) return route.fulfill({ json: { enabled: false } });
    if (path.endsWith("/overview")) return route.fulfill({ json: { total: 2, latest_finished_sync: latestSync } });
    if (path.endsWith("/repositories")) return route.fulfill({ json: { ...empty, total: 2, items: [
      { ...repository, github_repo_id: 41, installation_id: 1, full_name: "personal/widget" },
      { ...repository, has_pending_pr: mappings.some((mapping) => mapping.enabled), mappings: mappings.map((mapping) => ({
        ...mapping,
        open_pr: mapping.enabled ? { number: 7, url: "https://github.com/team/widget/pull/7" } : undefined,
        last_result: { status: "failed", ahead: 1, behind: 3, error_code: "target_branch_unavailable", error_message: "目标分支不存在" },
      })) },
    ] } });
    if (path.endsWith("/mappings")) {
      if (request.method() === "PUT") {
        if (request.postDataJSON().revision !== String(version)) {
          conflict = true;
          return route.fulfill({ status: 409, json: { error_code: "fork_sync_mapping_conflict", message: "分支映射配置已被修改，请刷新后重新编辑。" } });
        }
        version++;
        mappings = request.postDataJSON().mappings.map((mapping: Mapping, index: number) => ({ ...mapping, id: mapping.id || `mapping-${index}`, config_version: String(version) }));
      }
      return route.fulfill({ json: { mappings, revision: String(version) } });
    }
    if (path.endsWith("/branches")) {
      const branches = url.searchParams.get("side") === "source" ? ["dev", "release/next"] : ["dev", "upstream/next"];
      const q = url.searchParams.get("q") ?? "";
      const firstPage = url.searchParams.get("page") === "1";
      return route.fulfill({ json: { items: branches.slice(firstPage ? 0 : 1, firstPage ? 1 : 2).filter((branch) => branch.includes(q)), next_page: firstPage ? 2 : 0 } });
    }
    if (path.endsWith("/history")) return route.fulfill({ json: { ...empty, total: 1, items: [{ id: "history-1", status: "synced" }] } });
    if (path.endsWith("/runs") && request.method() === "POST") {
      submittedRun = request.postDataJSON();
      return route.fulfill({ status: 202, json: { id: "run-42" } });
    }
    if (path.endsWith("/runs")) return route.fulfill({ json: empty });
    if (path.endsWith("/run-42")) return route.fulfill({ json: { id: "run-42", status: "queued", total: 1, items: [] } });
    return route.fulfill({ status: 404 });
  });

  await page.goto("/fork-sync");
  await expect(page.getByText("75%", { exact: true })).toBeVisible();
  const openRepositories = () => page.getByRole("button", { name: "Fork 仓库", exact: true }).click();
  await openRepositories();
  await page.getByLabel("所属账户", { exact: true }).selectOption("2");
  await expect(page.getByText("personal/widget", { exact: true })).toHaveCount(0);
  const row = page.getByRole("row").filter({ hasText: "team/widget" });
  await expect(row.getByText("默认 · trunk → main")).toBeVisible();
  await row.getByRole("button", { name: "策略", exact: true }).click();
  const editor = page.getByRole("region", { name: "分支同步配置" });
  await editor.getByLabel("同步分支模式").selectOption("custom");
  await editor.getByRole("button", { name: "添加映射" }).click();
  const first = editor.getByRole("group", { name: "映射 1" });
  await first.getByRole("textbox", { name: "上游源分支", exact: true }).fill("release/next");
  await first.getByRole("textbox", { name: "Fork 目标分支", exact: true }).fill("upstream/next");
  await first.getByLabel("策略覆盖").selectOption("pr");
  await editor.getByRole("button", { name: "添加映射" }).click();
  const second = editor.getByRole("group", { name: "映射 2" });
  await second.getByRole("textbox", { name: "上游源分支", exact: true }).fill("dev");
  await second.getByRole("textbox", { name: "Fork 目标分支", exact: true }).fill("upstream/next");
  await expect(editor.getByText("同一目标分支只能启用一条映射。")).toBeVisible();
  await second.getByLabel("启用映射").uncheck();
  await editor.getByRole("button", { name: "保存分支配置" }).click();
  await expect(editor).toHaveCount(0);
  await expect(row.getByText("release/next → upstream/next", { exact: true })).toBeVisible();
  await expect.poll(() => mappings.map(({ enabled }) => enabled)).toEqual([true, false]);
  await row.getByRole("button", { name: "策略", exact: true }).click();
  await second.getByRole("button", { name: "删除映射" }).click();
  version++;
  await editor.getByRole("button", { name: "保存分支配置" }).click();
  await expect(editor.getByText("分支映射配置已被修改，请刷新后重新编辑。")).toBeVisible();
  expect(conflict).toBe(true);
  await editor.getByRole("button", { name: "刷新映射并重新编辑" }).click();
  await second.getByRole("button", { name: "删除映射" }).click();
  await editor.getByRole("button", { name: "保存分支配置" }).click();
  await expect.poll(() => mappings.length).toBe(1);

  for (const theme of ["light", "dark"]) {
    await page.evaluate((mode) => localStorage.setItem("reposentinel-theme", mode), theme);
    await page.reload();
    await openRepositories();
    await expect.poll(() => page.locator("html").evaluate((el) => el.classList.contains("dark"))).toBe(theme === "dark");
    await row.getByText("release/next → upstream/next", { exact: true }).click();
    const panel = page.getByLabel("team/widget 分支映射详情");
    await expect(panel.getByText("目标分支不存在")).toBeVisible();
    await expect(panel.getByRole("link", { name: "PR #7" })).toBeVisible();
    await panel.getByRole("button", { name: "映射历史" }).click();
    await expect(panel.getByText("已同步", { exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    await page.screenshot({ path: testInfo.outputPath(`branch-mapping-${theme}.png`), fullPage: true });
  }
  await page.getByLabel("team/widget 分支映射详情").getByRole("button", { name: "预演映射" }).click();
  await expect.poll(() => submittedRun).toEqual({ mode: "dry_run", repository_ids: [42], mapping_id: "mapping-0" });
  await expect(page.getByText("运行详情")).toBeVisible();
  await openRepositories();
  await row.getByRole("button", { name: "策略", exact: true }).click();
  await editor.getByRole("combobox", { name: "同步分支模式" }).selectOption("default");
  await editor.getByRole("button", { name: "保存分支配置" }).click();
  await expect(row.getByText("默认 · trunk → main")).toBeVisible();
  await expect(row.getByText("待审核 PR", { exact: true })).toHaveCount(0);
  await expect(row.getByRole("link", { name: "PR #7" })).toHaveCount(0);
});

test("停用和恢复 Fork 后更新仓库状态", async ({ page }) => {
  await ensureAuthenticated(page);
  let disabled = false;
  let branchReadsAfterPause = 0;
  const emptyPage = { items: [], page: 1, page_size: 20, total: 0 };
  await page.route("**/api/v1/fork-sync/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (/\/(branches|mappings)$/.test(path) && disabled) branchReadsAfterPause++;
    if (path.endsWith("/mappings")) return route.fulfill({ json: { mappings: [], revision: "initial" } });
    if (path.endsWith("/branches")) return route.fulfill({ json: { items: ["main"], next_page: 0 } });
    if (path.endsWith("/history")) return route.fulfill({ json: { ...emptyPage, total: 1, items: [{ id: "past-run", status: "synced" }] } });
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
  await row.getByRole("button", { name: "策略", exact: true }).click();
  const editor = page.getByRole("region", { name: "分支同步配置" });
  await editor.getByRole("combobox", { name: "同步分支模式" }).selectOption("custom");
  await editor.getByRole("button", { name: "添加映射" }).click();
  await expect(editor.getByRole("textbox", { name: "上游源分支", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "关闭策略面板" }).click();
  await expect(editor).toHaveCount(0);
  await row.getByRole("button", { name: "停用", exact: true }).click();
  await row.getByRole("button", { name: "默认分支历史" }).click();
  await expect(page.getByLabel("example/widget 默认分支历史").getByText("已同步", { exact: true })).toBeVisible();
  await expect(row.getByText("已停用", { exact: true }).first()).toBeVisible();
  await expect(row.getByRole("button", { name: "恢复", exact: true })).toBeVisible();
  await row.getByRole("button", { name: "恢复", exact: true }).click();
  await expect(row.getByText("通过 PR", { exact: true })).toBeVisible();
  await row.getByRole("checkbox").check();
  await page.getByRole("button", { name: "批量停用", exact: true }).click();
  await expect(row.getByRole("button", { name: "恢复", exact: true })).toBeVisible();
  await row.getByRole("checkbox").check();
  await page.getByRole("button", { name: "批量恢复", exact: true }).click();
  await expect(row.getByRole("button", { name: "检查", exact: true })).toBeEnabled();
  expect(branchReadsAfterPause).toBe(0);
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
