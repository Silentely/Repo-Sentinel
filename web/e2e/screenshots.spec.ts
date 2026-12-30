import { expect, test } from "@playwright/test";
import path from "node:path";
import { ensureAuthenticated } from "./helpers";

test.skip(({ isMobile }) => isMobile, "截图仅在桌面端生成");

// 文档截图是发布素材而非回归断言：默认跳过，普通 e2e 运行不得改写仓库内的跟踪文件
// （浏览器重新编码会带来字节级差异，令工作区出现"怎么会变了"的噪声）。
// 需要重做 docs/public/images 下的界面截图时显式执行：
//   REPOSENTINEL_UPDATE_DOC_SCREENSHOTS=1 pnpm e2e
// 临时验证生成结果时可通过 REPOSENTINEL_SCREENSHOTS_OUT_DIR 指定输出目录。
test.skip(
  () => process.env.REPOSENTINEL_UPDATE_DOC_SCREENSHOTS !== "1",
  "仅在显式设置 REPOSENTINEL_UPDATE_DOC_SCREENSHOTS=1 时更新文档截图",
);

test("生成文档界面截图 (Watchtower Ledger Screenshots)", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });

  // 1. 登录页截图
  await page.goto("/login");
  await page.waitForTimeout(500);
  const docsImgDir = process.env.REPOSENTINEL_SCREENSHOTS_OUT_DIR
    ? path.resolve(process.env.REPOSENTINEL_SCREENSHOTS_OUT_DIR)
    : path.resolve(process.cwd(), "../docs/public/images");
  await page.screenshot({
    path: path.join(docsImgDir, "login-preview.png"),
    fullPage: false,
  });

  // 2. 登录并捕获仪表盘（浅色主题 + 全局指令面板 + 深色主题）
  await ensureAuthenticated(page);
  await page.evaluate(() => localStorage.setItem("reposentinel-theme", "light"));
  await page.goto("/");
  await page.waitForLoadState("networkidle");
  await expect(page.getByRole("heading", { name: "现在是否健康，今天发生了什么。" })).toBeVisible();
  await expect
    .poll(() => page.evaluate(() => document.documentElement.classList.contains("dark")))
    .toBe(false);
  await page.screenshot({
    path: path.join(docsImgDir, "dashboard-preview.png"),
    fullPage: false,
  });

  await page.getByRole("button", { name: "打开全局指令面板" }).click();
  const paletteDialog = page.getByRole("dialog", { name: "全局指令面板" });
  await expect(paletteDialog).toBeVisible();
  await expect
    .poll(() =>
      page.evaluate(() => {
        const shell = document.querySelector(".command-palette-shell");
        return shell ? parseFloat(getComputedStyle(shell).opacity) : 0;
      }),
    )
    .toBeCloseTo(1, 2);
  await page.screenshot({
    path: path.join(docsImgDir, "command-palette-preview.png"),
    fullPage: false,
  });
  await page.keyboard.press("Escape");
  await expect(paletteDialog).toBeHidden();

  await page.evaluate(() => localStorage.setItem("reposentinel-theme", "dark"));
  await page.reload({ waitUntil: "networkidle" });
  await expect(page.getByRole("heading", { name: "现在是否健康，今天发生了什么。" })).toBeVisible();
  await expect
    .poll(() => page.evaluate(() => document.documentElement.classList.contains("dark")))
    .toBe(true);
  await page.screenshot({
    path: path.join(docsImgDir, "dashboard-dark-preview.png"),
    fullPage: false,
  });
  await page.evaluate(() => localStorage.setItem("reposentinel-theme", "light"));
  await page.reload({ waitUntil: "networkidle" });
  await expect
    .poll(() => page.evaluate(() => document.documentElement.classList.contains("dark")))
    .toBe(false);

  // 2.5 Fork Sync 上游同步（注入进行中的同步批次以展示进度环与进度条）
  const forkSettingsPattern = "**/api/v1/fork-sync/settings";
  const forkOverviewPattern = "**/api/v1/fork-sync/overview";
  const forkRunsPattern = "**/api/v1/fork-sync/runs?*";
  const nowIso = new Date().toISOString();
  await page.route(forkSettingsPattern, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        enabled: true,
        default_strategy: "pr",
        period_minutes: 60,
        workers: 3,
        run_timeout_seconds: 1800,
        repo_timeout_seconds: 180,
        max_retries: 3,
        retry_base_seconds: 5,
        retry_max_seconds: 60,
        retention_days: 30,
        notify_failure: true,
        notify_conflict: true,
        notify_summary: false,
        notify_pr: true,
      }),
    });
  });
  await page.route(forkOverviewPattern, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        total: 8,
        disabled: 0,
        current: 4,
        behind: 2,
        diverged: 1,
        pending_pr: 1,
        failed: 0,
        latest_finished_sync: {
          id: "run-demo-prev",
          trigger: "schedule",
          mode: "sync",
          status: "succeeded",
          created_at: nowIso,
          started_at: nowIso,
          finished_at: nowIso,
          total: 8,
          processed: 8,
          succeeded: 6,
          already_current: 2,
          skipped: 0,
          cancelled: 0,
          failed: 0,
          pending_pr: 0,
        },
      }),
    });
  });
  await page.route(forkRunsPattern, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        items: [
          {
            id: "run-demo-1",
            trigger: "manual",
            mode: "sync",
            status: "running",
            created_at: nowIso,
            started_at: nowIso,
            total: 8,
            processed: 5,
            succeeded: 4,
            already_current: 1,
            skipped: 0,
            cancelled: 0,
            failed: 0,
            pending_pr: 0,
          },
        ],
        total: 1,
        page: 1,
        page_size: 20,
      }),
    });
  });
  await page.goto("/fork-sync");
  await page.waitForLoadState("networkidle");
  await expect(page.getByRole("region", { name: "当前任务" }).getByText("5 / 8")).toBeVisible();
  await expect(page.getByRole("progressbar", { name: "当前任务进度" })).toBeVisible();
  await page.screenshot({
    path: path.join(docsImgDir, "fork-sync-preview.png"),
    fullPage: false,
  });
  await page.unroute(forkSettingsPattern);
  await page.unroute(forkOverviewPattern);
  await page.unroute(forkRunsPattern);

  // 3. 仓库监控列表
  await page.goto("/repos");
  await page.waitForLoadState("networkidle");
  await expect(page.getByRole("heading", { name: "仓库管理", exact: true, level: 1 })).toBeVisible();
  await page.screenshot({
    path: path.join(docsImgDir, "repos-preview.png"),
    fullPage: false,
  });

  // 4. GitHub 配置与外部仓
  await page.goto("/github");
  await page.waitForLoadState("networkidle");
  await expect(page.getByRole("heading", { name: "GitHub App", exact: true, level: 1 })).toBeVisible();
  await page.screenshot({
    path: path.join(docsImgDir, "github-preview.png"),
    fullPage: false,
  });

  // 5. 系统设置与智能值守
  await page.goto("/settings");
  await page.waitForLoadState("networkidle");
  await expect(page.getByRole("heading", { name: "系统设置", exact: true, level: 1 })).toBeVisible();
  await page.screenshot({
    path: path.join(docsImgDir, "settings-preview.png"),
    fullPage: false,
  });

  // 6. Pull Requests 与 AI 代码审查详情
  const workItemsPattern = "**/api/v1/work-items?*";
  const aiReviewPattern = "**/api/v1/work-items/wi-pr-101/ai-review";
  await page.route(workItemsPattern, async (route) => {
    const url = new URL(route.request().url());
    if (url.searchParams.get("kind") === "pull_request") {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          items: [
            {
              id: "wi-pr-101",
              kind: "pull_request",
              number: 101,
              title: "feat(auth): add hardware security key & WebAuthn support",
              state: "open",
              draft: false,
              merged: false,
              repository_full_name: "Silentely/Repo-Sentinel",
              html_url: "https://github.com/Silentely/Repo-Sentinel/pull/101",
              author: "alex-developer",
              source_updated_at: new Date().toISOString(),
              review_decision: "approved",
              check_status: "passed",
              checks_total: 6,
              checks_passed: 6,
            },
            {
              id: "wi-pr-102",
              kind: "pull_request",
              number: 102,
              title: "fix(engine): optimize event deduplication & fingerprint caching",
              state: "open",
              draft: false,
              merged: false,
              repository_full_name: "Silentely/Repo-Sentinel",
              html_url: "https://github.com/Silentely/Repo-Sentinel/pull/102",
              author: "senior-maintainer",
              source_updated_at: new Date().toISOString(),
              review_decision: "pending",
              reviewers: ["maintainer-bot"],
              check_status: "passed",
              checks_total: 4,
              checks_passed: 4,
            },
          ],
          total: 2,
          page: 1,
          per_page: 50,
        }),
      });
      return;
    }
    await route.continue();
  });

  await page.route(aiReviewPattern, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        summary: "引入 WebAuthn 硬件密钥认证扩展。代码结构健全，已包含完整的错误处理与时序攻击防护，建议合入。",
        score: 92,
        confidence: 5,
        category: "Security Enhancement",
        merge_risk: "Low",
        maintainer_verdict: "Ready to Merge",
        sensitive_assets: [
          "🔑 configs/auth.yaml (身份验证密钥策略配置)",
        ],
        security_risks: [],
        breaking_risks: [],
        code_smells: [],
        missing_tests: [],
        suggestions: [
          {
            title: "补充超时与用户取消测试用例",
            file_path: "web/src/features/auth/webauthn.ts",
            description: "建议模拟浏览器取消硬件触控时的优雅回退体验。",
          },
        ],
        reviewed_at: new Date().toISOString(),
        commented_on_pr: false,
        diff_truncated: false,
        head_sha: "commit-sha-101",
      }),
    });
  });

  await page.goto("/pull-requests");
  await page.waitForLoadState("networkidle");
  // 展开第一条 PR 行及其 AI 代码审查报告，并断言报告内容真实可见后再截图
  const expandPrBtn = page.getByRole("button", { name: /展开 #101 详情/ }).first();
  await expect(expandPrBtn).toBeVisible();
  await expandPrBtn.click();
  const aiReportBtn = page.getByRole("button", { name: /AI 代码审查报告/ }).first();
  await expect(aiReportBtn).toBeVisible();
  if ((await aiReportBtn.getAttribute("aria-expanded")) !== "true") {
    await aiReportBtn.click();
  }
  await expect(page.getByText(/引入 WebAuthn 硬件密钥认证扩展/)).toBeVisible();
  await page.screenshot({
    path: path.join(docsImgDir, "pull-requests-ai-preview.png"),
    fullPage: false,
  });
  await page.unroute(workItemsPattern);
  await page.unroute(aiReviewPattern);

  // 7. 通知渠道配置中心
  await page.goto("/notifications");
  await page.waitForLoadState("networkidle");
  await expect(page.getByRole("heading", { name: "通知渠道", exact: true, level: 1 })).toBeVisible();
  await page.screenshot({
    path: path.join(docsImgDir, "notifications-preview.png"),
    fullPage: false,
  });

  // 8. 通知投递记录 (Outbox) 与实时监控
  await page.goto("/notifications/outbox");
  await page.waitForLoadState("networkidle");
  await expect(page.getByRole("heading", { name: "投递记录", exact: true, level: 1 })).toBeVisible();
  await page.screenshot({
    path: path.join(docsImgDir, "outbox-preview.png"),
    fullPage: false,
  });

  // 9. Webhook 检查与实时回放 (Inspector)
  await page.goto("/webhooks");
  await page.waitForLoadState("networkidle");
  await expect(page.getByRole("heading", { name: "Webhook 投递检查与回放", exact: true, level: 1 })).toBeVisible();
  await page.screenshot({
    path: path.join(docsImgDir, "webhooks-preview.png"),
    fullPage: false,
  });

  // 10. Star Release 追踪管理
  await page.goto("/starred-releases");
  await page.waitForLoadState("networkidle");
  await expect(page.getByRole("heading", { name: "Star Release", exact: true, level: 1 })).toBeVisible();
  await page.screenshot({
    path: path.join(docsImgDir, "starred-releases-preview.png"),
    fullPage: false,
  });

  // 11. 移动端视图 (Mobile Drawer & Watchtower Ledger UI，深色主题并打开抽屉)
  await page.setViewportSize({ width: 390, height: 844 });
  await page.evaluate(() => localStorage.setItem("reposentinel-theme", "dark"));
  await page.goto("/");
  await page.waitForLoadState("networkidle");
  await expect
    .poll(() => page.evaluate(() => document.documentElement.classList.contains("dark")))
    .toBe(true);
  await page.getByRole("button", { name: "打开导航菜单" }).click();
  await expect(page.locator("#app-sidebar.is-open")).toBeVisible();
  await expect
    .poll(() =>
      page.evaluate(() => {
        const sidebar = document.getElementById("app-sidebar");
        return sidebar ? Math.round(sidebar.getBoundingClientRect().left) : -1;
      }),
    )
    .toBe(0);
  await page.screenshot({
    path: path.join(docsImgDir, "mobile-dashboard-preview.png"),
    fullPage: false,
  });
});
