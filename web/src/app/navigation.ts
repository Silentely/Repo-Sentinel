import type { LucideIcon } from "lucide-react";
import {
  Activity,
  Archive,
  Bell,
  FolderGit2,
  GitFork,
  GitPullRequest,
  Info,
  ListChecks,
  ListTodo,
  Radio,
  Rocket,
  Send,
  Settings,
  Shield,
  Sparkles,
  Workflow,
} from "lucide-react";

export type NavGroupId = "overview" | "workspace" | "automation" | "system";

export type NavRoutePath =
  | "/"
  | "/repos"
  | "/fork-sync"
  | "/issues"
  | "/pull-requests"
  | "/actions"
  | "/security"
  | "/tasks"
  | "/ai"
  | "/starred-releases"
  | "/notifications"
  | "/notifications/outbox"
  | "/webhooks"
  | "/github"
  | "/settings"
  | "/about";

export type NavFeatureKey =
  | "feature.issues"
  | "feature.pull_requests"
  | "feature.actions"
  | "feature.security_alerts"
  | "feature.starred_releases";

export type NavBadgeKey =
  | "open_issues"
  | "open_pulls"
  | "failed_actions"
  | "open_security"
  | "outbox_dead";

export type NavBadgeTone = "info" | "success" | "warning" | "danger";

export interface NavItemConfig {
  id: string;
  to: NavRoutePath;
  label: string;
  subtitle: string;
  group: NavGroupId;
  groupLabel: string;
  icon: LucideIcon;
  exact?: boolean;
  featureKey?: NavFeatureKey;
  badgeKey?: NavBadgeKey;
  badgeTone?: NavBadgeTone;
  shortcut?: string;
  keywords?: readonly string[];
}

export interface NavGroupConfig {
  id: NavGroupId;
  label: string;
  items: NavItemConfig[];
}

export type NavFeatureFlags = Partial<Record<NavFeatureKey, boolean>>;

/**
 * 全站导航单一事实源：
 * 同时驱动桌面侧边栏、移动端抽屉导航与 Cmd+K 全局指令面板，
 * 确保入口清单、语义分组、图标、文案与功能门禁完全一致。
 */
export const NAV_GROUPS: readonly NavGroupConfig[] = [
  {
    id: "overview",
    label: "概览",
    items: [
      {
        id: "nav-dashboard",
        to: "/",
        label: "仪表盘",
        subtitle: "系统核心指标态势、活跃仓库与新鲜度",
        group: "overview",
        groupLabel: "概览",
        icon: Activity,
        exact: true,
        shortcut: "G D",
        keywords: ["dashboard", "overview", "home", "status", "metrics"],
      },
      {
        id: "nav-repos",
        to: "/repos",
        label: "仓库管理",
        subtitle: "已纳管的自有仓与外部公开仓",
        group: "overview",
        groupLabel: "概览",
        icon: Archive,
        keywords: ["repositories", "repos", "external"],
      },
      {
        id: "nav-fork-sync",
        to: "/fork-sync",
        label: "上游同步",
        subtitle: "Fork 仓库上游分支映射、预演与自动同步",
        group: "overview",
        groupLabel: "概览",
        icon: GitFork,
        keywords: ["fork", "upstream", "sync", "branch"],
      },
    ],
  },
  {
    id: "workspace",
    label: "工作区",
    items: [
      {
        id: "nav-issues",
        to: "/issues",
        label: "Issues",
        subtitle: "收件箱与分诊流，查看与管理未关闭/已归档 Issue",
        group: "workspace",
        groupLabel: "工作区",
        icon: ListTodo,
        featureKey: "feature.issues",
        badgeKey: "open_issues",
        badgeTone: "info",
        shortcut: "G I",
        keywords: ["issue", "triage", "inbox"],
      },
      {
        id: "nav-prs",
        to: "/pull-requests",
        label: "Pull Requests",
        subtitle: "合并请求、审核状态与自动化检查",
        group: "workspace",
        groupLabel: "工作区",
        icon: GitPullRequest,
        featureKey: "feature.pull_requests",
        badgeKey: "open_pulls",
        badgeTone: "success",
        shortcut: "G P",
        keywords: ["pr", "pull", "review", "merge"],
      },
      {
        id: "nav-actions",
        to: "/actions",
        label: "Actions",
        subtitle: "CI/CD 工作流构建状态与耗时洞察",
        group: "workspace",
        groupLabel: "工作区",
        icon: Workflow,
        featureKey: "feature.actions",
        badgeKey: "failed_actions",
        badgeTone: "warning",
        shortcut: "G R",
        keywords: ["ci", "workflow", "runs", "actions"],
      },
      {
        id: "nav-security",
        to: "/security",
        label: "安全告警",
        subtitle: "Dependabot、Code Scanning 与 Secret Scanning",
        group: "workspace",
        groupLabel: "工作区",
        icon: Shield,
        featureKey: "feature.security_alerts",
        badgeKey: "open_security",
        badgeTone: "danger",
        shortcut: "G A",
        keywords: ["security", "alert", "dependabot", "cve"],
      },
    ],
  },
  {
    id: "automation",
    label: "自动化与运维",
    items: [
      {
        id: "nav-tasks",
        to: "/tasks",
        label: "任务中心",
        subtitle: "统一观测后台任务运行状态、耗时与失败详情",
        group: "automation",
        groupLabel: "自动化与运维",
        icon: ListChecks,
        keywords: ["tasks", "jobs", "scheduler", "runs"],
      },
      {
        id: "nav-ai",
        to: "/ai",
        label: "AI 审查与配置",
        subtitle: "大模型配置、审查策略、Jev 熔断预算与审查历史",
        group: "automation",
        groupLabel: "自动化与运维",
        icon: Sparkles,
        keywords: ["ai", "llm", "jev", "review", "budget"],
      },
      {
        id: "nav-releases",
        to: "/starred-releases",
        label: "Star Release",
        subtitle: "已 Star 仓库的发布动态追踪",
        group: "automation",
        groupLabel: "自动化与运维",
        icon: Rocket,
        featureKey: "feature.starred_releases",
        keywords: ["star", "release", "tracker"],
      },
      {
        id: "nav-notifications",
        to: "/notifications",
        label: "渠道配置",
        subtitle: "Telegram、飞书、企业微信与钉钉推送及免打扰",
        group: "automation",
        groupLabel: "自动化与运维",
        icon: Bell,
        exact: true,
        shortcut: "G N",
        keywords: ["notify", "notifications", "telegram", "slack", "feishu", "webhook", "channel"],
      },
      {
        id: "nav-outbox",
        to: "/notifications/outbox",
        label: "投递记录",
        subtitle: "通知队列投递历史、重试与死信排查",
        group: "automation",
        groupLabel: "自动化与运维",
        icon: Send,
        badgeKey: "outbox_dead",
        badgeTone: "warning",
        keywords: ["outbox", "dead", "delivery", "retry"],
      },
      {
        id: "nav-webhooks",
        to: "/webhooks",
        label: "Webhook 检查",
        subtitle: "Webhook Delivery 验签状态、处理记录与事件回放",
        group: "automation",
        groupLabel: "自动化与运维",
        icon: Radio,
        keywords: ["webhook", "delivery", "inspector", "replay"],
      },
    ],
  },
  {
    id: "system",
    label: "系统",
    items: [
      {
        id: "nav-github",
        to: "/github",
        label: "GitHub App",
        subtitle: "Installation 账户授权、模块能力矩阵与值守数据治理",
        group: "system",
        groupLabel: "系统",
        icon: FolderGit2,
        keywords: ["github", "app", "installation", "manifest", "cleanup"],
      },
      {
        id: "nav-settings",
        to: "/settings",
        label: "设置",
        subtitle: "数据保留策略、全局开关与账号安全偏好",
        group: "system",
        groupLabel: "系统",
        icon: Settings,
        shortcut: "G S",
        keywords: ["settings", "2fa", "totp", "password", "retention"],
      },
      {
        id: "nav-about",
        to: "/about",
        label: "关于",
        subtitle: "系统架构、版本构建信息与文档",
        group: "system",
        groupLabel: "系统",
        icon: Info,
        keywords: ["about", "version", "docs", "update"],
      },
    ],
  },
];

export function isNavItemEnabled(item: NavItemConfig, featureFlags?: NavFeatureFlags): boolean {
  if (!item.featureKey || !featureFlags) return true;
  return featureFlags[item.featureKey] !== false;
}

export function getVisibleNavGroups(featureFlags?: NavFeatureFlags): NavGroupConfig[] {
  return NAV_GROUPS.map((group) => ({
    ...group,
    items: group.items.filter((item) => isNavItemEnabled(item, featureFlags)),
  })).filter((group) => group.items.length > 0);
}

const ORDERED_NAV_ITEMS: NavItemConfig[] = NAV_GROUPS.flatMap((group) => group.items)
  .slice()
  .sort((a, b) => b.to.length - a.to.length);

/** 根据当前 pathname 解析结构化面包屑（子路由如 /notifications/outbox 优先匹配）。 */
export function resolveBreadcrumbFor(pathname: string): {
  groupLabel: string;
  pageLabel: string;
} {
  for (const item of ORDERED_NAV_ITEMS) {
    if (item.to === "/") {
      if (pathname === "/") {
        return { groupLabel: item.groupLabel, pageLabel: item.label };
      }
      continue;
    }
    if (pathname === item.to || pathname.startsWith(`${item.to}/`)) {
      return { groupLabel: item.groupLabel, pageLabel: item.label };
    }
  }
  return { groupLabel: "概览", pageLabel: "仪表盘" };
}
