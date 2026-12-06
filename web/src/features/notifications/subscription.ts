import type { ChannelType, SystemSettings } from "./api";

export type SubscribableFeatureKey =
  | "feature.issues"
  | "feature.pull_requests"
  | "feature.actions"
  | "feature.security_alerts"
  | "feature.stars"
  | "feature.watches"
  | "feature.starred_releases";

export interface SubscribableKindSpec {
  value: string;
  label: string;
  featureKey?: SubscribableFeatureKey;
}

/**
 * 渠道可订阅的实时通知类型单一事实来源。
 * 必须与后端 internal/store/domain.go 中的 subscribableKinds 白名单完全一致；
 * 由 subscription-contract.test.ts 自动做前后端一致性校验。
 */
export const SUBSCRIBABLE_KINDS: SubscribableKindSpec[] = [
  { value: "issue", label: "Issue", featureKey: "feature.issues" },
  { value: "pull_request", label: "PR", featureKey: "feature.pull_requests" },
  { value: "workflow_run", label: "Actions", featureKey: "feature.actions" },
  { value: "dependabot", label: "Dependabot", featureKey: "feature.security_alerts" },
  { value: "code_scanning", label: "Code Scanning", featureKey: "feature.security_alerts" },
  { value: "secret_scanning", label: "Secret Scanning", featureKey: "feature.security_alerts" },
  { value: "star", label: "Star", featureKey: "feature.stars" },
  { value: "watch", label: "Watch", featureKey: "feature.watches" },
  { value: "release", label: "Release", featureKey: "feature.starred_releases" },
  { value: "push", label: "Push" },
  { value: "fork_sync", label: "上游同步" },
];

export function kindGloballyEnabled(
  settings: SystemSettings | undefined,
  featureKey: SubscribableFeatureKey | undefined,
): boolean {
  return featureKey === undefined || settings?.[featureKey] !== false;
}

/** 将后端的 event_kinds（null/undefined=订阅全部）映射为 UI 勾选态数组。 */
export function uiCheckedKinds(eventKinds: string[] | null | undefined): string[] {
  if (eventKinds === null || eventKinds === undefined) {
    return SUBSCRIBABLE_KINDS.map((k) => k.value);
  }
  return eventKinds;
}

/** 渠道列表/卡片的订阅摘要展示。 */
export function subscriptionSummary(eventKinds: string[] | null | undefined, digestEnabled: boolean): string {
  let kindsText: string;
  if (eventKinds === null || eventKinds === undefined || eventKinds.length === SUBSCRIBABLE_KINDS.length) {
    kindsText = "全部类型";
  } else if (eventKinds.length === 0) {
    kindsText = "不接收实时通知";
  } else {
    kindsText = SUBSCRIBABLE_KINDS.filter((k) => eventKinds.includes(k.value))
      .map((k) => k.label)
      .join("、");
  }
  return `订阅：${kindsText} · 定期汇总：${digestEnabled ? "开" : "关"}`;
}

export interface ChannelMeta {
  type: ChannelType;
  title: string;
  shortDesc: string;
  hint: string;
  targetLabel: string;
  targetPlaceholder: string;
  statusTargetLabel: string;
  showSecret: boolean;
  secretLabel: string;
  secretPlaceholder: string;
  emptyTargetError: string;
  successMessage: string;
}

export const CHANNEL_CATALOG: ChannelMeta[] = [
  {
    type: "telegram",
    title: "Telegram",
    shortDesc: "Bot 私聊或群组推送，支持 Mini App 与 ChatOps",
    hint: "与 Bot 私聊或把 Bot 拉进群；Chat ID 可用 @userinfobot 获取（群 ID 常为负数）。Bot Token 加密入库，也可通过 REPOSENTINEL_TELEGRAM_TOKEN 初始化。",
    targetLabel: "Chat ID",
    targetPlaceholder: "-100...",
    statusTargetLabel: "Chat ID",
    showSecret: true,
    secretLabel: "Bot Token（留空则保留原密钥）",
    secretPlaceholder: "123456:ABC...",
    emptyTargetError: "请填写 Telegram Chat ID。",
    successMessage: "Telegram 渠道已保存。",
  },
  {
    type: "http_webhook",
    title: "HTTP Webhook",
    shortDesc: "向自定义 HTTPS 端点推送带签名的 JSON 告警负载",
    hint: "向指定的 HTTPS 端点推送实时告警负载。可选配置签名密钥，将在请求头附带 X-GitHub-Monitor-Signature-256 用于接收端验签。",
    targetLabel: "HTTPS URL",
    targetPlaceholder: "https://hooks.example.com/notify",
    statusTargetLabel: "URL",
    showSecret: true,
    secretLabel: "签名 Secret（可选）",
    secretPlaceholder: "留空则不签名；已配置时留空保留原值",
    emptyTargetError: "请填写 HTTPS URL。",
    successMessage: "HTTP Webhook 渠道已保存。",
  },
  {
    type: "feishu",
    title: "飞书 / Lark",
    shortDesc: "飞书群自定义机器人卡片通知",
    hint: "在飞书群中添加「自定义机器人」，复制 Webhook 地址填入。若开启了「安全设置 - 签名校验」，请填写加签密钥。",
    targetLabel: "Webhook 地址",
    targetPlaceholder: "https://open.feishu.cn/open-apis/bot/v2/hook/...",
    statusTargetLabel: "Webhook URL",
    showSecret: true,
    secretLabel: "加签密钥（可选，留空保留原密钥）",
    secretPlaceholder: "签名校验 Secret",
    emptyTargetError: "请填写飞书机器人 Webhook 地址。",
    successMessage: "飞书 / Lark 渠道已保存。",
  },
  {
    type: "wecom",
    title: "企业微信",
    shortDesc: "企业微信群机器人 Markdown 告警卡片",
    hint: "在企业微信群添加群机器人，将提供的 Webhook 地址填入。支持 Markdown 告警卡片。",
    targetLabel: "Webhook 地址",
    targetPlaceholder: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...",
    statusTargetLabel: "Webhook URL",
    showSecret: false,
    secretLabel: "",
    secretPlaceholder: "",
    emptyTargetError: "请填写企业微信 Webhook 地址。",
    successMessage: "企业微信渠道已保存。",
  },
  {
    type: "dingtalk",
    title: "钉钉",
    shortDesc: "钉钉群自定义机器人通知（支持加签校验）",
    hint: "在钉钉群添加自定义机器人，填入 Webhook 地址。如开启了安全设置中的「加签」，请填写密钥。",
    targetLabel: "Webhook 地址",
    targetPlaceholder: "https://oapi.dingtalk.com/robot/send?access_token=...",
    statusTargetLabel: "Webhook URL",
    showSecret: true,
    secretLabel: "加签密钥（可选，留空保留原密钥）",
    secretPlaceholder: "SEC...",
    emptyTargetError: "请填写钉钉 Webhook 地址。",
    successMessage: "钉钉渠道已保存。",
  },
  {
    type: "discord",
    title: "Discord",
    shortDesc: "Discord 频道 Webhook Embed 卡片通知",
    hint: "在 Discord 服务器频道的「整合 → Webhook」中创建 Webhook，复制 URL 填入。",
    targetLabel: "Webhook 地址",
    targetPlaceholder: "https://discord.com/api/webhooks/...",
    statusTargetLabel: "Webhook URL",
    showSecret: false,
    secretLabel: "",
    secretPlaceholder: "",
    emptyTargetError: "请填写 Discord Webhook 地址。",
    successMessage: "Discord 渠道已保存。",
  },
  {
    type: "bark",
    title: "Bark (iOS)",
    shortDesc: "iOS 端即时推送与点击直达 GitHub",
    hint: "输入 Bark 设备 Key 或自建 Bark 服务器完整 URL。支持通知分组与点击跳转 GitHub 事件。",
    targetLabel: "设备 Key 或服务器 URL",
    targetPlaceholder: "https://api.day.app/your_key 或直接输入 key",
    statusTargetLabel: "Target / Key",
    showSecret: true,
    secretLabel: "备用密钥 / 设备 Key（可选）",
    secretPlaceholder: "your_device_key",
    emptyTargetError: "请填写 Bark 设备 Key 或 URL。",
    successMessage: "Bark 渠道已保存。",
  },
  {
    type: "slack",
    title: "Slack",
    shortDesc: "Slack Incoming Webhook Block Kit 富文本卡片",
    hint: "在 Slack App 或工作区中创建 Incoming Webhook，将 Webhook URL 填入。支持 Block Kit 富文本卡片与免打扰静默调度。",
    targetLabel: "Webhook URL",
    targetPlaceholder: "https://hooks.slack.com/services/...",
    statusTargetLabel: "Webhook URL",
    showSecret: false,
    secretLabel: "",
    secretPlaceholder: "",
    emptyTargetError: "请填写 Slack Webhook URL。",
    successMessage: "Slack 渠道已保存。",
  },
];

export const CHANNEL_META_BY_TYPE: Record<ChannelType, ChannelMeta> = Object.fromEntries(
  CHANNEL_CATALOG.map((meta) => [meta.type, meta]),
) as Record<ChannelType, ChannelMeta>;

export function validateChannelTarget(type: ChannelType, value: string): string {
  const v = value.trim();
  if (v === "") return "";
  if (type === "telegram") {
    if (!/^-?\d+$/.test(v)) {
      return "Chat ID 应为数字；群组通常以 -100 开头。";
    }
    return "";
  }
  if (type === "bark" && !v.includes("://")) {
    return "";
  }
  try {
    const u = new URL(v);
    if (u.protocol !== "https:") {
      return "出站投递仅允许 HTTPS URL。";
    }
  } catch {
    return "URL 格式无法解析，请检查是否完整。";
  }
  return "";
}
