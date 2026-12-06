import { expect, test } from "@playwright/test";

import { ensureAuthenticated } from "./helpers";

const MOCK_DELIVERIES = [
  {
    id: "del-1",
    delivery_id: "gh-del-20261206-very-long-identifier-0001",
    event_type: "workflow_run",
    action: "completed",
    repository_full_name: "Silentely/Repo-Sentinel",
    status: "processed",
    received_at: new Date(Date.now() - 60 * 60 * 1000).toISOString(),
    processed_at: new Date(Date.now() - 59 * 60 * 1000).toISOString(),
    attempt_count: 1,
  },
  {
    id: "del-2",
    delivery_id: "gh-del-20261206-failed-0002-replay-1733460000",
    event_type: "pull_request_review_comment",
    action: "created",
    repository_full_name: "Silentely/Repo-Sentinel",
    status: "failed",
    error_code: "webhook_processing_timeout_exceeded_limit",
    received_at: new Date(Date.now() - 2 * 60 * 60 * 1000).toISOString(),
    attempt_count: 3,
  },
];

async function mockWebhooksApi(page: import("@playwright/test").Page) {
  await page.route(/\/api\/v1\/repositories/, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        items: [
          {
            id: "repo-1",
            full_name: "Silentely/Repo-Sentinel",
            installation_id: "inst-1",
          },
        ],
        page: 1,
        per_page: 100,
        total: 1,
      }),
    });
  });

  await page.route(/\/api\/v1\/github\/installations/, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        items: [
          {
            id: "inst-1",
            account_login: "Silentely",
            account_type: "User",
          },
        ],
      }),
    });
  });

  await page.route(/\/api\/v1\/webhook-deliveries/, async (route) => {
    const url = new URL(route.request().url());
    if (route.request().method() === "POST" && url.pathname.endsWith("/replay")) {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          status: "replayed",
          id: "del-replay-new",
          delivery_id: "gh-del-replayed-999",
        }),
      });
      return;
    }

    if (url.pathname.includes("/del-1")) {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          delivery: MOCK_DELIVERIES[0],
          payload_json: {
            action: "completed",
            workflow_run: { id: 12345, conclusion: "success" },
            access_token: "ghs_must_be_redacted",
          },
        }),
      });
      return;
    }

    const status = url.searchParams.get("status") ?? "";
    const filtered = status
      ? MOCK_DELIVERIES.filter((d) => d.status === status)
      : MOCK_DELIVERIES;

    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        items: filtered,
        page: 1,
        per_page: 20,
        total: filtered.length,
      }),
    });
  });
}

test.describe("Webhooks 模块重构验收", () => {
  test("桌面端 1440x900：筛选、展开行、脱敏详情抽屉、回放、亮暗主题与零横向溢出", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await mockWebhooksApi(page);
    await ensureAuthenticated(page);
    await page.goto("/webhooks");

    await expect(page.getByRole("heading", { name: "Webhook 投递检查与回放" })).toBeVisible({
      timeout: 15_000,
    });

    // 检查零横向溢出（亮色）
    const lightOverflow = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
    }));
    expect(lightOverflow.scrollWidth).toBeLessThanOrEqual(lightOverflow.innerWidth);

    // 展开行
    const firstRow = page.locator("table tbody tr").first();
    await firstRow.getByRole("button", { name: "展开详情" }).click();
    await expect(page.getByText("完整 Delivery ID")).toBeVisible();

    // 详情抽屉与敏感字段脱敏
    await firstRow.getByRole("button", { name: "检查" }).click();
    const drawer = page.getByRole("dialog", { name: "Webhook 载荷检查 (Inspector)" });
    await expect(drawer).toBeVisible();
    await expect(drawer).toContainText("[REDACTED]");
    await expect(drawer).not.toContainText("ghs_must_be_redacted");
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();

    // 筛选状态并验证 URL 同步
    await page.getByRole("button", { name: "处理失败", exact: true }).click();
    await expect(page).toHaveURL(/status=failed/);
    await expect(page.locator("table tbody tr")).toHaveCount(1);

    // 重放入口
    await page.locator("table tbody tr").first().getByRole("button", { name: "重放" }).click();
    await expect(
      page.getByRole("status").filter({ hasText: "gh-del-replayed-999" }),
    ).toBeVisible();

    // 切换暗色主题并验证零横向溢出
    await page.evaluate(() => {
      document.documentElement.setAttribute("data-theme", "dark");
    });
    const darkOverflow = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
    }));
    expect(darkOverflow.scrollWidth).toBeLessThanOrEqual(darkOverflow.innerWidth);
  });

  test("移动端 390x844：亮暗主题零横向溢出与交互可用", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await mockWebhooksApi(page);
    await ensureAuthenticated(page);
    await page.goto("/webhooks");

    await expect(page.getByRole("heading", { name: "Webhook 投递检查与回放" })).toBeVisible({
      timeout: 15_000,
    });

    const mobileLight = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
    }));
    expect(mobileLight.scrollWidth).toBeLessThanOrEqual(mobileLight.innerWidth);

    await page.evaluate(() => {
      document.documentElement.setAttribute("data-theme", "dark");
    });
    const mobileDark = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
    }));
    expect(mobileDark.scrollWidth).toBeLessThanOrEqual(mobileDark.innerWidth);
  });
});
