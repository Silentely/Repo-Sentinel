import { expect, test, type Page } from "@playwright/test";

const now = Date.now();
const isoAgo = (hours: number) => new Date(now - hours * 3600_000).toISOString();

async function setupStarredMocks(page: Page) {
  let configState = {
    username: "octocat",
    star_sync_interval: "6h0m0s",
    release_poll_interval: "10m0s",
    max_trackers: 500,
    notify_prerelease: false,
    enabled: true,
    ai_release_summary_enabled: true,
    last_star_sync_at: isoAgo(1),
    counts: { tracking: 2, inactive: 0, disabled: 1, unavailable: 0 },
  };

  let trackersState = [
    {
      id: "tk-1",
      full_name: "vercel/next.js",
      state: "tracking",
      last_release_tag: "v15.2.0",
      last_release_published_at: isoAgo(4),
      last_poll_at: isoAgo(0.5),
      first_seen_at: isoAgo(720),
    },
    {
      id: "tk-2",
      full_name: "extremely-long-organization-name/super-long-repository-name-for-overflow-check",
      state: "tracking",
      last_release_tag: "v2026.12.0-rc.1-very-long-tag",
      last_release_published_at: isoAgo(48),
      last_poll_at: isoAgo(1),
      first_seen_at: isoAgo(400),
    },
    {
      id: "tk-3",
      full_name: "golang/go",
      state: "disabled",
      last_release_tag: "go1.24.0",
      last_release_published_at: isoAgo(240),
      first_seen_at: isoAgo(900),
    },
  ];

  const eventsState = [
    {
      id: "ev-2",
      kind: "release",
      action: "published",
      title: "v15.2.0",
      actor: "vercel-bot",
      severity: "high",
      occurred_at: isoAgo(4),
      html_url: "https://github.com/vercel/next.js/releases/tag/v15.2.0",
      payload_summary: {
        repository: "vercel/next.js",
        tag_name: "v15.2.0",
        prerelease: false,
        ai_summary: "新增 Turbopack 构建缓存优化并修复路由边界问题。",
        has_breaking_changes: true,
        impacted_repos: ["acme/web-portal"],
        upgrade_guidance: "请先升级 React 至 19.1。",
      },
    },
    {
      id: "ev-1",
      kind: "release",
      action: "published",
      title: "v15.1.0",
      actor: "vercel-bot",
      severity: "low",
      occurred_at: isoAgo(500),
      html_url: "https://github.com/vercel/next.js/releases/tag/v15.1.0",
      payload_summary: {
        repository: "vercel/next.js",
        tag_name: "v15.1.0",
        prerelease: false,
      },
    },
  ];

  await page.route("**/api/v1/**", (route) => route.fulfill({ json: {} }));
  await page.route("**/api/v1/setup/status", (route) =>
    route.fulfill({ json: { initialized: true, needs_setup: false } }),
  );
  await page.route("**/api/v1/auth/session", (route) =>
    route.fulfill({
      json: {
        authenticated: true,
        user: { id: "admin-1", username: "admin", role: "admin" },
        admin: { id: "admin-1", username: "admin" },
        csrf_token: "test-csrf",
      },
    }),
  );
  await page.route("**/api/v1/settings", (route) =>
    route.fulfill({
      json: { "feature.starred_releases": true },
    }),
  );
  await page.route("**/api/v1/starred-releases/config", async (route) => {
    if (route.request().method() === "PUT") {
      const body = route.request().postDataJSON() as Record<string, unknown>;
      configState = { ...configState, ...body };
      await route.fulfill({ json: configState });
      return;
    }
    await route.fulfill({ json: configState });
  });
  await page.route(/\/api\/v1\/starred-releases\/trackers/, async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (req.method() === "POST" && url.pathname.endsWith("/state")) {
      const parts = url.pathname.split("/");
      const id = parts[parts.length - 2];
      const body = req.postDataJSON() as { state: string };
      trackersState = trackersState.map((it) =>
        it.id === id ? { ...it, state: body.state } : it,
      );
      await route.fulfill({ json: { ok: true } });
      return;
    }
    const state = url.searchParams.get("state");
    const items = state
      ? trackersState.filter((it) => it.state === state)
      : trackersState;
    await route.fulfill({
      json: { items, page: 1, per_page: 20, total: items.length },
    });
  });
  await page.route(/\/api\/v1\/events/, (route) =>
    route.fulfill({
      json: { items: eventsState, page: 1, per_page: 100, total: eventsState.length },
    }),
  );
}

test.describe("Star Release 模块重构浏览器验收", () => {
  test("桌面端 1440x900：视图切换持久化、启停、配置抽屉、版本历史、亮暗主题与零溢出", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await setupStarredMocks(page);

    await page.goto("/starred-releases");
    await expect(page.getByRole("heading", { name: "Star Release" })).toBeVisible();
    await expect(page.getByText("vercel/next.js")).toBeVisible();
    await expect(page.getByText("v15.1.0 → v15.2.0")).toBeVisible();

    // 1. 零横向溢出（亮色）
    const lightOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(lightOverflow).toBeLessThanOrEqual(1);

    // 2. 展开版本历史
    await page.getByRole("button", { name: "展开 vercel/next.js 版本历史" }).click();
    await expect(page.getByTestId("starred-expanded-tk-1")).toBeVisible();
    await expect(page.getByText(/请先升级 React 至 19\.1/)).toBeVisible();

    // 3. 快捷启停
    await page.getByRole("button", { name: "停用追踪 vercel/next.js" }).click();
    await expect(page.getByText("已停用该仓库追踪。")).toBeVisible();

    // 4. 配置抽屉打开与保存关闭
    await page.getByRole("button", { name: /追踪配置/ }).click();
    const dialog = page.getByRole("dialog", { name: "Star Release 追踪配置" });
    await expect(dialog).toBeVisible();
    const userInput = dialog.getByLabel("GitHub 用户名");
    await userInput.fill("torvalds");
    await dialog.getByRole("button", { name: "保存配置" }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByText("Star Release 追踪配置已保存。")).toBeVisible();

    // 5. 切换卡片视图并刷新验证持久化
    await page.getByRole("button", { name: "卡片" }).click();
    await expect(page.getByLabel("Star Release 追踪仓库卡片视图")).toBeVisible();
    await page.reload();
    await expect(page.getByLabel("Star Release 追踪仓库卡片视图")).toBeVisible();

    // 6. 切换暗色主题并验证零横向溢出
    await page.evaluate(() => {
      document.documentElement.setAttribute("data-theme", "dark");
    });
    const darkOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(darkOverflow).toBeLessThanOrEqual(1);
  });

  test("移动端 390x844：卡片与表格零横向溢出且交互正常", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await setupStarredMocks(page);

    await page.goto("/starred-releases");
    await expect(page.getByRole("heading", { name: "Star Release" })).toBeVisible();
    await expect(page.getByText("vercel/next.js")).toBeVisible();

    const mobileListOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(mobileListOverflow).toBeLessThanOrEqual(1);

    await page.getByRole("button", { name: "卡片" }).click();
    await expect(page.getByLabel("Star Release 追踪仓库卡片视图")).toBeVisible();

    const mobileCardOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(mobileCardOverflow).toBeLessThanOrEqual(1);
  });
});
