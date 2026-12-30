import { expect, test } from "@playwright/test";

import { ensureAuthenticated } from "./helpers";

const NUMBER_FLOW_STYLE_HASH = "'sha256-HR6/MuuYfB8aijiNP5MPm3YOR8WqVmL7UkE3Q8OslTs='";

test.skip(({ isMobile }) => isMobile, "动效与生产 CSP 交互用例仅在桌面端运行");

test.describe("动效原语与生产 CSP 端到端验证", () => {
  test("生产 CSP 下无违规，NumberFlow 与指令面板液态玻璃行为正常且渠道筛选保持信号条", async ({ page }) => {
    await page.addInitScript(() => {
      const violations: Array<{ directive: string; effectiveDirective: string; sample: string }> = [];
      (window as unknown as { __cspViolations: typeof violations }).__cspViolations = violations;
      document.addEventListener("securitypolicyviolation", (event) => {
        violations.push({
          directive: event.violatedDirective,
          effectiveDirective: event.effectiveDirective,
          sample: event.sample,
        });
      });
    });

    const pageErrors: string[] = [];
    page.on("pageerror", (err) => pageErrors.push(err.message));

    await page.setViewportSize({ width: 1440, height: 900 });
    await ensureAuthenticated(page);

    const response = await page.goto("/");
    expect(response).not.toBeNull();
    const csp = response?.headers()["content-security-policy"] ?? "";
    expect(csp).toContain(`style-src 'self' ${NUMBER_FLOW_STYLE_HASH}`);
    expect(csp).not.toContain("'unsafe-inline'");

    await expect(page.getByRole("heading", { name: "现在是否健康，今天发生了什么。" })).toBeVisible({ timeout: 15_000 });
    await page.waitForLoadState("networkidle");

    // networkidle 仅等待 500ms，可能早于 NumberFlow 480ms 滚动动画结束；
    // 轮询等到所有数字进入静止态，再断言 inert 数字位被 Shadow DOM 样式隐藏。
    await expect
      .poll(
        () =>
          page.evaluate(() => {
            const nodes = Array.from(document.querySelectorAll("number-flow-react"));
            if (nodes.length === 0) return false;
            return nodes.every((node) => !node.shadowRoot?.querySelector(".digit.is-spinning"));
          }),
        { timeout: 10_000 },
      )
      .toBe(true);

    // 校验 NumberFlow Shadow DOM 样式表已成功加载，未被 CSP 拦截
    const numberFlowCheck = await page.evaluate(() => {
      const nodes = Array.from(document.querySelectorAll("number-flow-react"));
      return nodes.map((node) => {
        const sr = node.shadowRoot;
        const styleEl = sr?.querySelector("style") ?? null;
        const inertEl = sr?.querySelector(".digit__num[inert]") ?? null;
        return {
          hasShadowRoot: Boolean(sr),
          hasStyleEl: Boolean(styleEl),
          ruleCount: styleEl?.sheet?.cssRules.length ?? 0,
          inertDisplay: inertEl ? getComputedStyle(inertEl).display : null,
        };
      });
    });
    expect(numberFlowCheck.length).toBeGreaterThan(0);
    for (const item of numberFlowCheck) {
      expect(item.hasShadowRoot).toBe(true);
      expect(item.hasStyleEl).toBe(true);
      expect(item.ruleCount).toBeGreaterThan(0);
      if (item.inertDisplay !== null) {
        expect(item.inertDisplay).toBe("none");
      }
    }

    // 触发刷新按钮状态切换（验证移除 popLayout 后无样式注入违规）
    await page.getByTestId("dashboard-refresh-btn").click();
    await expect(page.getByTestId("dashboard-refresh-btn")).toBeVisible();

    // 打开全局指令面板：外层遮罩不再自带 backdrop-filter，内部液态玻璃直接采样底层页面
    await page.getByRole("button", { name: "打开全局指令面板" }).click();
    const paletteDialog = page.getByRole("dialog", { name: "全局指令面板" });
    await expect(paletteDialog).toBeVisible();
    const backdropInfo = await page.evaluate(() => {
      const overlay = document.querySelector(".command-palette-overlay");
      const dialog = document.querySelector(".command-palette-dialog");
      return {
        overlayFilter: overlay ? getComputedStyle(overlay).backdropFilter : null,
        dialogFilter: dialog ? getComputedStyle(dialog).backdropFilter : null,
      };
    });
    expect(backdropInfo.overlayFilter).toBe("none");
    expect(backdropInfo.dialogFilter).not.toBe("none");
    await page.keyboard.press("Escape");
    await expect(paletteDialog).toBeHidden();

    // 带查询参数进入渠道页，侧栏链接仍保留 aria-current="page" 与信号条
    await page.goto("/notifications?status=disabled");
    await expect(page.getByRole("heading", { name: "通知渠道" })).toBeVisible();
    const navLink = page.locator('.app-nav a[href^="/notifications"]').filter({ hasText: "渠道配置" });
    await expect(navLink).toHaveAttribute("aria-current", "page");
    await expect(navLink.locator(".app-nav__active-rail")).toHaveCount(1);

    const violations = await page.evaluate(
      () => (window as unknown as { __cspViolations: unknown[] }).__cspViolations,
    );
    expect(violations).toEqual([]);
    expect(pageErrors).toEqual([]);
  });

  test("仪表盘面板支持键盘拖拽取消、重排持久化、Star 开关切换与恢复默认顺序", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await ensureAuthenticated(page);
    await page.evaluate(() => window.localStorage.removeItem("reposentinel-dashboard-panel-order"));
    await page.goto("/");
    await expect(page.getByRole("heading", { name: "现在是否健康，今天发生了什么。" })).toBeVisible({ timeout: 15_000 });

    const getOrder = () =>
      page.evaluate(() =>
        Array.from(document.querySelectorAll(".rs-sortable-panel")).map((el) =>
          el.getAttribute("data-panel-key"),
        ),
      );

    const initialOrder = await getOrder();
    expect(initialOrder.length).toBeGreaterThanOrEqual(2);

    const hasStars = initialOrder.includes("stars");
    const dragIdx = hasStars ? initialOrder.indexOf("events") : 0;
    const targetIdx = hasStars ? initialOrder.indexOf("outbox") : 1;
    const dragKey = initialOrder[dragIdx];
    const targetKey = initialOrder[targetIdx];
    const dragHandle = page.locator(`.rs-sortable-panel[data-panel-key="${dragKey}"] .rs-drag-handle`);
    const dragOverlay = page.locator(".rs-drag-overlay-card");
    const liveRegion = page.locator('[id^="DndLiveRegion"]');

    // 取消拖拽不应改变顺序
    await dragHandle.scrollIntoViewIfNeeded();
    await dragHandle.focus();
    await page.keyboard.press("Space");
    await expect(dragOverlay).toBeVisible();
    await page.keyboard.press("ArrowDown");
    await expect(liveRegion).toContainText(`moved over droppable area ${targetKey}`);
    await page.keyboard.press("Escape");
    await expect(dragOverlay).toBeHidden();
    await expect.poll(getOrder).toEqual(initialOrder);

    // 确认拖拽交换目标面板并写入 localStorage
    await dragHandle.scrollIntoViewIfNeeded();
    await dragHandle.focus();
    await page.keyboard.press("Space");
    await expect(dragOverlay).toBeVisible();
    await page.keyboard.press("ArrowDown");
    await expect(liveRegion).toContainText(`moved over droppable area ${targetKey}`);
    await page.keyboard.press("Space");
    await expect(dragOverlay).toBeHidden();
    const expectedSwapped = [...initialOrder];
    [expectedSwapped[dragIdx], expectedSwapped[targetIdx]] = [
      expectedSwapped[targetIdx],
      expectedSwapped[dragIdx],
    ];
    await expect.poll(getOrder).toEqual(expectedSwapped);

    const storedOrder = await page.evaluate(() =>
      JSON.parse(window.localStorage.getItem("reposentinel-dashboard-panel-order") || "[]"),
    );
    expect(storedOrder[dragIdx]).toBe(expectedSwapped[dragIdx]);
    expect(storedOrder[targetIdx]).toBe(expectedSwapped[targetIdx]);

    // 刷新页面后仍保持重排顺序
    await page.reload({ waitUntil: "networkidle" });
    await expect.poll(getOrder).toEqual(expectedSwapped);

    // 关闭 feature.stars 时仅过滤可见列表，不丢失其余面板的自定义顺序；重新开启后完整恢复
    if (hasStars) {
      const settingsRoute = "**/api/v1/system/settings";
      await page.route(settingsRoute, async (route) => {
        const res = await route.fetch();
        const json = await res.json();
        await route.fulfill({
          response: res,
          json: { ...json, "feature.stars": false },
        });
      });
      await page.reload({ waitUntil: "networkidle" });
      await expect.poll(getOrder).toEqual(expectedSwapped.filter((k) => k !== "stars"));
      await page.unroute(settingsRoute);
      await page.reload({ waitUntil: "networkidle" });
      await expect.poll(getOrder).toEqual(expectedSwapped);
    }

    // 点击恢复默认顺序并确认刷新后回到初始顺序
    await page.getByRole("button", { name: "恢复默认顺序" }).click();
    await expect.poll(getOrder).toEqual(initialOrder);
    await page.reload({ waitUntil: "networkidle" });
    await expect.poll(getOrder).toEqual(initialOrder);
  });

  test("运行中切换 prefers-reduced-motion 可即时关闭顶栏液态玻璃折射", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await ensureAuthenticated(page);
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await page.goto("/");
    await expect(page.getByRole("heading", { name: "现在是否健康，今天发生了什么。" })).toBeVisible({ timeout: 15_000 });

    const topbar = page.locator(".app-topbar");
    await expect(topbar).toHaveAttribute("data-liquid-glass", "refract");

    await page.emulateMedia({ reducedMotion: "reduce" });
    await expect(topbar).toHaveAttribute("data-liquid-glass", "fallback");
    await expect
      .poll(() =>
        page.evaluate(() => {
          const el = document.querySelector(".app-topbar");
          return el ? getComputedStyle(el).backdropFilter : null;
        }),
      )
      .toBe("none");
  });
});
