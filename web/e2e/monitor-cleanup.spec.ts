import { expect, test } from "@playwright/test";
import { ensureAuthenticated } from "./helpers";

test("组织历史清理支持预览、二次确认和范围冲突恢复", async ({ page }, testInfo) => {
  await ensureAuthenticated(page);
  const requests: unknown[] = [];
  let rejectOnce = true;
  await page.route("**/api/v1/github/monitor-cleanup", (route) => route.fulfill({
    json: {
      organizations: [{ installation_id: 861, account_login: "former-organization", revoked: true }],
      unconfirmed: [{ id: "unknown", full_name: "unknown/history", sync_status: "baseline_sync" }],
    },
  }));
  await page.route("**/api/v1/github/monitor-cleanup/861", (route) => {
    const body = route.request().postDataJSON();
    requests.push(body);
    if (!body.confirmation) {
      return route.fulfill({ json: {
        mode: body.mode, installation_id: 861, confirmation: `preview-${requests.length}`,
        repositories: [{ id: "confirmed", full_name: "former-organization/long-repository-name-with-retained-fork-history", sync_status: "baseline_sync" }],
        counts: { repositories: 1, work_items: 2, events: 3 },
      } });
    }
    if (rejectOnce) {
      rejectOnce = false;
      return route.fulfill({ status: 409, json: { error: { code: "conflict" } } });
    }
    return route.fulfill({ status: 204 });
  });

  await page.goto("/github");
  const cleanup = page.getByRole("region", { name: "清理值守数据" });
  for (const theme of ["light", "dark"] as const) {
    await page.evaluate((mode) => localStorage.setItem("reposentinel-theme", mode), theme);
    await page.reload();
    await expect.poll(() => page.locator("html").evaluate((el) => el.classList.contains("dark"))).toBe(theme === "dark");
    await cleanup.getByRole("button", { name: "管理组织历史数据" }).click();
    await expect(cleanup.getByRole("option", { name: "former-organization · 861（历史安装）" })).toBeAttached();
    await cleanup.getByLabel("组织 Installation").selectOption("861");
    await cleanup.getByRole("combobox", { name: "操作", exact: true }).selectOption("baseline");
    await cleanup.getByRole("button", { name: "预览影响范围" }).click();
    await expect(cleanup.getByText("请先备份数据库", { exact: false })).toBeVisible();
    await expect(cleanup.getByRole("button", { name: "确认永久删除" })).toBeDisabled();
    await cleanup.getByText("查看仓库清单（1）", { exact: true }).click();
    await cleanup.getByText("归属未确认（1）", { exact: true }).click();
    await expect(cleanup.getByText("unknown/history", { exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)).toBe(false);
    const fullName = cleanup.getByText("former-organization/long-repository-name-with-retained-fork-history", { exact: true });
    await expect(fullName).toHaveCSS("white-space", "normal");
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.screenshot({ path: testInfo.outputPath(`monitor-cleanup-${theme}.png`), fullPage: true });
    await cleanup.getByRole("textbox", { name: /输入 Installation ID 861/ }).fill("861");
    await cleanup.getByRole("button", { name: "确认永久删除" }).click();
    if (theme === "light") {
      await expect(cleanup.getByText("清理未提交，请重新预览", { exact: true })).toBeVisible();
    } else {
      await expect(cleanup.getByText("值守数据治理已提交。", { exact: true })).toBeVisible();
    }
  }
  expect(requests).toEqual([
    { mode: "baseline" },
    { mode: "baseline", confirmation: "preview-1", confirm_installation: "861" },
    { mode: "baseline" },
    { mode: "baseline", confirmation: "preview-3", confirm_installation: "861" },
  ]);
});
