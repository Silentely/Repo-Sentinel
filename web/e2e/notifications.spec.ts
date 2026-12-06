import { expect, test, type Locator, type Page } from "@playwright/test";

import { ensureAuthenticated } from "./helpers";

async function cleanupChannels(page: Page) {
  await page.evaluate(async () => {
    const csrf = (document.cookie.match(/(?:^|; )reposentinel_csrf=([^;]+)/) || [])[1] || "";
    const headers = { "Content-Type": "application/json", "X-CSRF-Token": decodeURIComponent(csrf) };
    for (const type of ["http_webhook", "telegram", "feishu", "wecom", "dingtalk", "discord", "bark", "slack"]) {
      await fetch(`/api/v1/notifications/channels/${type}`, {
        method: "DELETE",
        credentials: "include",
        headers,
      }).catch(() => undefined);
    }
  });
}

function escapeRegExp(text: string): string {
  return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/** 定位指定渠道对应的资源卡片（精确匹配渠道标题，避免被描述中的关键词误匹配）。 */
function channelCard(page: Page, title: string): Locator {
  return page.locator("article.rs-resource-card").filter({
    has: page.locator(".notif-channel-name", { hasText: new RegExp(`^${escapeRegExp(title)}$`) }),
  });
}

/** 打开指定渠道的右侧配置抽屉并返回 dialog 定位器。 */
async function openChannelDrawer(page: Page, title: string): Promise<Locator> {
  const card = channelCard(page, title);
  await expect(card).toBeVisible({ timeout: 15_000 });
  await card.getByRole("button", { name: /^(?:启用配置|配置)$/ }).click();
  const drawer = page.getByRole("dialog", { name: `配置 ${title} 渠道` });
  await expect(drawer).toBeVisible();
  return drawer;
}

test.describe("通知渠道配置与交互", () => {
  test.afterEach(async ({ page }) => {
    await cleanupChannels(page);
  });

  test("渠道表单校验：非空拦截、URL 协议要求与 Telegram 格式反馈", async ({ page }) => {
    await ensureAuthenticated(page);
    await page.goto("/notifications");

    const webhookDrawer = await openChannelDrawer(page, "HTTP Webhook");
    const webhookInput = webhookDrawer.getByLabel("HTTPS URL");
    await expect(webhookInput).toBeVisible();

    // 1. 空 URL 提交拦截
    await webhookInput.fill("");
    await webhookDrawer.getByRole("button", { name: "保存 HTTP Webhook" }).click();
    await expect(webhookDrawer.getByText("请填写 HTTPS URL。")).toBeVisible();

    // 2. 非 HTTPS 协议即时失焦提示
    await webhookInput.fill("http://insecure-endpoint.com/hook");
    await webhookInput.blur();
    await expect(webhookDrawer.getByRole("status").filter({ hasText: "出站投递仅允许 HTTPS URL。" })).toBeVisible();

    // 3. 非法 URL 格式失焦提示
    await webhookInput.fill("not-a-valid-url");
    await webhookInput.blur();
    await expect(webhookDrawer.getByRole("status").filter({ hasText: "URL 格式无法解析，请检查是否完整。" })).toBeVisible();

    await webhookDrawer.getByRole("button", { name: "取消" }).click();
    await expect(webhookDrawer).toBeHidden();

    // 4. Telegram Chat ID 格式校验（非数字提示）
    const telegramDrawer = await openChannelDrawer(page, "Telegram");
    const telegramInput = telegramDrawer.getByLabel("Chat ID");
    await telegramInput.fill("not-a-chat-id");
    await telegramInput.blur();
    await expect(telegramDrawer.getByRole("status").filter({ hasText: "Chat ID 应为数字；群组通常以 -100 开头。" })).toBeVisible();
  });

  test("HTTP Webhook 渠道创建、刷新回读、删除二次确认取消与清理", async ({ page }) => {
    await ensureAuthenticated(page);
    await page.goto("/notifications");

    const webhookDrawer = await openChannelDrawer(page, "HTTP Webhook");
    const webhookInput = webhookDrawer.getByLabel("HTTPS URL");
    const secretInput = webhookDrawer.getByLabel("签名 Secret（可选）");

    const targetUrl = "https://example.com/e2e-alert-sink";
    await webhookInput.fill(targetUrl);
    await secretInput.fill("super-secure-e2e-secret");

    // 保存渠道后抽屉自动关闭并提示成功
    await webhookDrawer.getByRole("button", { name: "保存 HTTP Webhook" }).click();
    await expect(webhookDrawer).toBeHidden();
    await expect(page.getByRole("status").filter({ hasText: "HTTP Webhook 渠道已保存。" })).toBeVisible();

    // 在渠道卡片中断言配置已生效
    const card = channelCard(page, "HTTP Webhook");
    await expect(card).toBeVisible();
    await expect(card).toContainText("已启用");
    await expect(card).toContainText(targetUrl);
    await expect(card).toContainText("密钥已配置");

    // 页面刷新后回读一致（持久化验证）
    await page.reload();
    await expect(card).toBeVisible({ timeout: 15_000 });
    await expect(card).toContainText("已启用");
    await expect(card).toContainText(targetUrl);

    // 删除二次确认：点击取消不触发删除
    await card.getByRole("button", { name: "删除 HTTP Webhook" }).click();
    const dialog = page.getByRole("dialog", { name: "删除渠道" });
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText("确定要删除 HTTP Webhook 渠道吗？");
    await dialog.locator(".secondary-button").click();
    await expect(dialog).toBeHidden();
    await expect(card).toContainText("已启用");

    // 再次点击删除并确认
    await card.getByRole("button", { name: "删除 HTTP Webhook" }).click();
    await expect(dialog).toBeVisible();
    await dialog.locator(".primary-button--danger").click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole("status").filter({ hasText: "HTTP Webhook 渠道已删除。" })).toBeVisible();

    // 确认该渠道恢复为未配置状态，删除按钮已移除
    await expect(card).toContainText("未配置");
    await expect(card.getByRole("button", { name: "删除 HTTP Webhook" })).toHaveCount(0);
  });

  test("多渠道协同配置：企业微信、飞书、钉钉、Discord、Bark 及 Slack 的表单保存与状态呈现", async ({ page }) => {
    await ensureAuthenticated(page);
    await page.goto("/notifications");

    // 1. 飞书 / Lark 配置与生效断言
    const feishuDrawer = await openChannelDrawer(page, "飞书 / Lark");
    await feishuDrawer.getByLabel("Webhook 地址").fill("https://open.feishu.cn/open-apis/bot/v2/hook/e2e-feishu-token");
    await feishuDrawer.getByLabel("加签密钥（可选，留空保留原密钥）").fill("feishu-sign-key");
    await feishuDrawer.getByRole("button", { name: "保存 飞书 / Lark" }).click();
    await expect(feishuDrawer).toBeHidden();
    await expect(channelCard(page, "飞书 / Lark")).toContainText("已启用");

    // 2. 钉钉配置与生效断言
    const dingtalkDrawer = await openChannelDrawer(page, "钉钉");
    await dingtalkDrawer.getByLabel("Webhook 地址").fill("https://oapi.dingtalk.com/robot/send?access_token=e2e-token");
    await dingtalkDrawer.getByLabel("加签密钥（可选，留空保留原密钥）").fill("SEC-e2e-secret");
    await dingtalkDrawer.getByRole("button", { name: "保存 钉钉" }).click();
    await expect(dingtalkDrawer).toBeHidden();
    await expect(channelCard(page, "钉钉")).toContainText("已启用");

    // 3. 企业微信配置与生效断言
    const wecomDrawer = await openChannelDrawer(page, "企业微信");
    await wecomDrawer.getByLabel("Webhook 地址").fill("https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=e2e-wecom-key");
    await wecomDrawer.getByRole("button", { name: "保存 企业微信" }).click();
    await expect(wecomDrawer).toBeHidden();
    await expect(channelCard(page, "企业微信")).toContainText("已启用");

    // 4. Discord 配置与生效断言
    const discordDrawer = await openChannelDrawer(page, "Discord");
    await discordDrawer.getByLabel("Webhook 地址").fill("https://discord.com/api/webhooks/123456/abcdef");
    await discordDrawer.getByRole("button", { name: "保存 Discord" }).click();
    await expect(discordDrawer).toBeHidden();
    await expect(channelCard(page, "Discord")).toContainText("已启用");

    // 5. Bark (iOS) 配置与生效断言
    const barkDrawer = await openChannelDrawer(page, "Bark (iOS)");
    await barkDrawer.getByLabel("设备 Key 或服务器 URL").fill("https://api.day.app/e2e-device-key");
    await barkDrawer.getByRole("button", { name: "保存 Bark (iOS)" }).click();
    await expect(barkDrawer).toBeHidden();
    await expect(channelCard(page, "Bark (iOS)")).toContainText("已启用");

    // 6. Slack 配置与生效断言（Block Kit 卡片渠道）
    const slackDrawer = await openChannelDrawer(page, "Slack");
    await slackDrawer.getByLabel("Webhook URL").fill("https://hooks.slack.com/services/e2e/slack/token");
    await slackDrawer.getByRole("button", { name: "保存 Slack" }).click();
    await expect(slackDrawer).toBeHidden();
    await expect(channelCard(page, "Slack")).toContainText("已启用");

    // 综合断言：6 个渠道卡片均处于「已启用」状态
    for (const name of ["飞书 / Lark", "钉钉", "企业微信", "Discord", "Bark (iOS)", "Slack"]) {
      const card = channelCard(page, name);
      await expect(card).toBeVisible();
      await expect(card).toContainText("已启用");
    }
  });
});
