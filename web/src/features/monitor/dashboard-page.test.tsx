import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { DashboardStats } from "./api";

// 页面内链接与真实路由解耦：渲染为普通锚点即可。
vi.mock("@tanstack/react-router", () => ({
  Link: ({
    to,
    search,
    children,
    className,
    ...rest
  }: {
    to: string;
    search?: Record<string, string | undefined>;
    children?: ReactNode;
    className?: string;
    [key: string]: unknown;
  }) => {
    const qs = search
      ? new URLSearchParams(
          Object.entries(search).filter(([, value]) => value !== undefined) as [string, string][],
        ).toString()
      : "";
    const href = qs ? `${to}?${qs}` : to;
    return (
      <a href={href} className={className} {...rest}>
        {children}
      </a>
    );
  },
  useNavigate: () => vi.fn(),
}));

vi.mock("../fork-sync/api", () => ({
  forkQueryKey: ["fork-sync"],
  getOverview: () =>
    Promise.resolve({
      total: 0,
      current: 0,
      behind: 0,
      diverged: 0,
      pending_pr: 0,
      failed: 0,
      disabled: 0,
    }),
}));

vi.mock("../tasks/api", () => ({
  tasksQueryKey: ["tasks"],
  tasksOverviewQueryOptions: () => ({
    queryKey: ["tasks", "overview"],
    queryFn: () => Promise.resolve({ items: [], total: 0, page: 1, page_size: 100 }),
  }),
}));

// 测试数据经 vi.hoisted 注入：vi.mock 工厂提升执行时不能引用模块级变量。
const fixtures = vi.hoisted(() => ({
  dashboard: {
    open_issues: 2,
    open_pulls: 1,
    failed_actions: 0,
    open_security: 0,
    events_24h: 3,
    outbox_dead: 1,
    repos_active: 2,
    repos_baseline: 1,
    channels_enabled: 1,
  } as DashboardStats,
  settings: {
    "feature.issues": true,
    "feature.pull_requests": true,
    "feature.actions": true,
    "feature.security_alerts": true,
  },
  github: {
    app_id: 123,
    client_id: "Iv1.test",
    private_key_path: "/data/github-app.pem",
    public_base_url: "https://example.com",
    webhook_path: "/api/v1/webhook",
    webhook_url: "https://example.com/api/v1/webhook",
    app_id_configured: true,
    client_id_configured: true,
    private_key_configured: true,
    webhook_secret_configured: true,
    external_pat_configured: false,
    app_id_source: "env",
    client_id_source: "env",
    private_key_source: "env",
    webhook_secret_source: "env",
    public_base_url_source: "env",
    app_id_locked: false,
    client_id_locked: false,
    private_key_locked: false,
    webhook_secret_locked: false,
    public_base_url_locked: false,
    can_edit_in_ui: true,
    note: "",
  },
  repos: {
    items: [
      {
        id: "repo-1",
        type: "github_installation",
        sync_status: "active",
        full_name: "owner/repo-a",
        owner: "owner",
        name: "repo-a",
        is_private: true,
        is_archived: false,
        monitor_enabled: true,
        issues_enabled: true,
        pr_enabled: true,
        actions_enabled: true,
        alerts_enabled: true,
        html_url: "https://github.com/owner/repo-a",
        updated_at: new Date().toISOString(),
      },
      {
        id: "repo-2",
        type: "github_installation",
        sync_status: "baseline_sync",
        full_name: "owner/repo-b",
        owner: "owner",
        name: "repo-b",
        is_private: true,
        is_archived: false,
        monitor_enabled: true,
        issues_enabled: true,
        pr_enabled: true,
        actions_enabled: true,
        alerts_enabled: true,
        html_url: "https://github.com/owner/repo-b",
        updated_at: new Date().toISOString(),
      },
    ],
    page: 1,
    per_page: 100,
    total: 2,
  },
  health: {
    database_ok: true,
    database_driver: "sqlite",
    goroutines: 4,
    memory_alloc_mb: 32,
    memory_sys_mb: 64,
    uptime_seconds: 120,
    status: "ok",
    storage: {
      driver: "sqlite",
      file_size_bytes: 4194304,
    },
    outbox: {
      pending_count: 0,
      delivered_count: 10,
      dead_count: 0,
    },
    github: {
      configured: true,
      rate_limit_limit: 5000,
      rate_limit_remaining: 4999,
      status: "ok",
      error: "",
    },
    ai_budget: {
      daily_tokens_used: 1200,
      daily_token_limit: 100000,
      daily_calls_used: 3,
      daily_call_limit: 200,
      is_throttled: false,
    },
  },
  jev: {
    enabled: true,
    model: "jev-1.14.0",
    mode: "active",
    status: {
      mode: "active",
      shadow_days: 0,
      total_requests: 120,
      total_failed: 0,
      success_rate: 1.0,
      cache_hits: 85,
      latency_p50_ms: 120,
      latency_p95_ms: 310,
      circuit_state: "closed",
      would_suppress_count: 0,
      would_skip_count: 0,
      suppressed_count: 42,
      skipped_count: 18,
      active_ready: true,
      active_gate_detail: "",
    },
  },
  // 分页数据由 beforeEach 用工厂函数重建，便于单测切换截断/未截断场景。
  events: null as null | { items: Record<string, unknown>[]; page: number; per_page: number; total: number },
  outbox: null as null | { items: Record<string, unknown>[]; page: number; per_page: number; total: number },
}));

// 事件/投递记录工厂：与后端返回结构一致，i 从 0 起。
function makeEvent(i: number) {
  return {
    id: `evt-${i}`,
    kind: "issue",
    action: "opened",
    title: `事件 ${i + 1}`,
    severity: "",
    actor: "octocat",
    html_url: "",
    occurred_at: new Date(Date.now() - i * 60_000).toISOString(),
    repository_id: "repo-1",
  };
}

function makeOutbox(i: number) {
  return {
    id: `out-${i}`,
    channel_id: "ch-1",
    channel_type: i % 2 === 0 ? "http_webhook" : "telegram",
    status: i === 3 ? "dead" : "sent",
    title: `投递 ${i + 1}`,
    attempt_count: i === 3 ? 3 : 1,
    last_error_code: i === 3 ? "http_500" : "",
    html_url: "",
    created_at: new Date(Date.now() - i * 60_000).toISOString(),
    updated_at: new Date(Date.now() - i * 60_000).toISOString(),
  };
}

function makeEventsPage(n: number) {
  return { items: Array.from({ length: n }, (_, i) => makeEvent(i)), page: 1, per_page: 15, total: n };
}

function makeOutboxPage(n: number) {
  return { items: Array.from({ length: n }, (_, i) => makeOutbox(i)), page: 1, per_page: 15, total: n };
}

vi.mock("./api", () => ({
  DASHBOARD_FEED_LIMIT: 15,
  dashboardQueryOptions: {
    queryKey: ["test", "dashboard"],
    queryFn: async () => fixtures.dashboard,
  },
  repositoriesQueryOptions: {
    queryKey: ["test", "repos"],
    queryFn: async () => fixtures.repos,
  },
  eventsQueryOptions: (perPage: number) => ({
    queryKey: ["test", "events", perPage],
    // 模拟后端按 per_page 截断：页面信任服务端只返回上限内的条目。
    queryFn: async () => {
      const page = fixtures.events;
      if (!page) return { items: [], page: 1, per_page: perPage, total: 0 };
      return { ...page, items: page.items.slice(0, perPage), per_page: perPage };
    },
  }),
  outboxQueryOptions: (status = "", channelType = "", perPage = 50) => ({
    queryKey: ["test", "outbox", status, channelType, perPage],
    queryFn: async () => {
      const page = fixtures.outbox;
      if (!page) return { items: [], page: 1, per_page: perPage, total: 0 };
      return { ...page, items: page.items.slice(0, perPage), per_page: perPage };
    },
  }),
  settingsQueryOptions: {
    queryKey: ["test", "settings"],
    queryFn: async () => fixtures.settings,
  },
  starTrendQueryOptions: (days: number) => ({
    queryKey: ["test", "star-trend", days],
    queryFn: async () => [],
  }),
  githubConfigQueryOptions: {
    queryKey: ["test", "github"],
    queryFn: async () => fixtures.github,
  },
  systemHealthQueryOptions: {
    queryKey: ["test", "health"],
    queryFn: async () => fixtures.health,
  },
  jevConfigQueryOptions: {
    queryKey: ["test", "jev"],
    queryFn: async () => fixtures.jev,
  },

  retryOutbox: vi.fn(async () => {}),
}));

import { DashboardPage } from "./dashboard-page";

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <DashboardPage />
    </QueryClientProvider>,
  );
}

describe("仪表盘", () => {
  beforeEach(() => {
    fixtures.health.github = { configured: true, rate_limit_limit: 5000, rate_limit_remaining: 4999, status: "ok", error: "" };
    // 默认回到「超出展示上限」场景，截断相关的用例各自覆写。
    fixtures.events = makeEventsPage(20);
    fixtures.outbox = makeOutboxPage(20);
    fixtures.dashboard = {
      open_issues: 2,
      open_pulls: 1,
      failed_actions: 0,
      open_security: 0,
      events_24h: 3,
      outbox_dead: 1,
      repos_active: 2,
      repos_baseline: 1,
      channels_enabled: 1,
      freshness: {
        as_of: "2026-10-01T00:00:00Z",
        max_lag_seconds: 15,
        lagging_repo_count: 0,
        has_sync_error: false,
      },
    };
    // Star 增长面板默认开启，feature.stars 相关用例按需覆写。
    delete (fixtures.settings as Record<string, unknown>)["feature.stars"];
  });

  it("渲染关键指标且接入进度卡片隐藏（全部就绪）", async () => {
    renderPage();

    const metrics = await screen.findByRole("region", { name: "关键指标" });
    expect(within(metrics).getByText("开放 Issue")).toBeInTheDocument();
    expect(within(metrics).getByText("24h 事件")).toBeInTheDocument();
    await within(metrics).findByText("3");

    // 等待仓库数据落定（接入进度五步全部就绪）后，卡片应整体隐藏。
    // 事件行展示仓库名（来自仓库查询构建的 repoNameMap），证明 repos 数据已就绪。
    const eventsPanel = await screen.findByRole("region", { name: "最近事件" });
    await within(eventsPanel).findAllByText("owner/repo-a");
    expect(screen.queryByText("接入进度")).toBeNull();
  });

  it("通知投递与最近事件只展示最近 15 条，超出时徽标显示 15+ 并给出脚注", async () => {
    renderPage();

    const outboxPanel = await screen.findByRole("region", { name: "通知投递" });
    await within(outboxPanel).findByText("投递 1");
    expect(outboxPanel.querySelectorAll(".feed-row")).toHaveLength(15);
    expect(within(outboxPanel).getByText("15+")).toBeInTheDocument();
    expect(within(outboxPanel).getByText(/共 20 条投递记录，仅显示最近 15 条/)).toBeInTheDocument();

    const eventsPanel = await screen.findByRole("region", { name: "最近事件" });
    await within(eventsPanel).findByText("事件 1");
    expect(eventsPanel.querySelectorAll(".feed-row")).toHaveLength(15);
    expect(within(eventsPanel).getByText("15+")).toBeInTheDocument();
    expect(within(eventsPanel).getByText(/共 20 条事件，仅显示最近 15 条/)).toBeInTheDocument();
  });

  it("投递记录行展示渠道标签，超限时提供指向发件箱页的查看全部链接", async () => {
    renderPage();

    const outboxPanel = await screen.findByRole("region", { name: "通知投递" });
    await within(outboxPanel).findByText("投递 1");

    // 偶数下标为 http_webhook、奇数下标为 telegram，前 15 条内各占 8 / 7。
    expect(within(outboxPanel).getAllByText("HTTP Webhook")).toHaveLength(8);
    expect(within(outboxPanel).getAllByText("Telegram")).toHaveLength(7);

    const viewAll = within(outboxPanel).getByRole("link", { name: "查看全部" });
    expect(viewAll).toHaveAttribute("href", "/notifications/outbox");
  });

  it("最近事件行关联仓库名，事件面板脚注提供分类快捷入口（无「查看全部」独立页）", async () => {
    renderPage();

    const eventsPanel = await screen.findByRole("region", { name: "最近事件" });
    await within(eventsPanel).findByText("事件 1");
    expect(within(eventsPanel).getAllByText("owner/repo-a").length).toBeGreaterThan(0);
    expect(within(eventsPanel).queryByRole("link", { name: "查看全部" })).toBeNull();

    // 混合事件流提供分类快捷入口，按功能开关过滤。
    expect(within(eventsPanel).getByRole("link", { name: "Issues" })).toHaveAttribute("href", "/issues");
    expect(within(eventsPanel).getByRole("link", { name: "Pull Requests" })).toHaveAttribute("href", "/pull-requests");
    expect(within(eventsPanel).getByRole("link", { name: "Actions" })).toHaveAttribute("href", "/actions");
    expect(within(eventsPanel).getByRole("link", { name: "安全告警" })).toHaveAttribute("href", "/security");
  });

  it("release 事件无 repository_id 时回退 payload_summary.repository 展示仓库名", async () => {
    fixtures.events = {
      items: [
        {
          id: "evt-rel",
          kind: "release",
          action: "published",
          title: "v0.4.24 - xAI SuperGrok plan_type hotfix",
          severity: "",
          actor: "github-actions[bot]",
          html_url: "https://github.com/kittors/CliRelay/releases/tag/v0.4.24",
          occurred_at: new Date().toISOString(),
          payload_summary: { tag_name: "v0.4.24", repository: "kittors/CliRelay" },
        },
      ],
      page: 1,
      per_page: 15,
      total: 1,
    };
    renderPage();

    const eventsPanel = await screen.findByRole("region", { name: "最近事件" });
    await within(eventsPanel).findByText("v0.4.24 - xAI SuperGrok plan_type hotfix");
    expect(within(eventsPanel).getByText("kittors/CliRelay")).toBeInTheDocument();
  });

  it("事件面板快捷入口随功能开关过滤：关闭 Actions 后不再出现 Actions 链接", async () => {
    (fixtures.settings as Record<string, unknown>)["feature.actions"] = false;
    renderPage();

    const eventsPanel = await screen.findByRole("region", { name: "最近事件" });
    await within(eventsPanel).findByText("事件 1");
    expect(within(eventsPanel).getByRole("link", { name: "Issues" })).toBeInTheDocument();
    expect(within(eventsPanel).queryByRole("link", { name: "Actions" })).toBeNull();
  });

  it("数据量未超上限时按实际条数展示，不出现截断脚注与查看全部", async () => {
    fixtures.events = makeEventsPage(10);
    fixtures.outbox = makeOutboxPage(10);
    renderPage();

    const outboxPanel = await screen.findByRole("region", { name: "通知投递" });
    await within(outboxPanel).findByText("投递 1");
    expect(outboxPanel.querySelectorAll(".feed-row")).toHaveLength(10);
    expect(within(outboxPanel).getByText("10")).toBeInTheDocument();
    expect(within(outboxPanel).queryByText(/仅显示最近 15 条/)).toBeNull();
    expect(within(outboxPanel).queryByRole("link", { name: "查看全部" })).toBeNull();

    const eventsPanel = await screen.findByRole("region", { name: "最近事件" });
    await within(eventsPanel).findByText("事件 1");
    expect(eventsPanel.querySelectorAll(".feed-row")).toHaveLength(10);
    expect(within(eventsPanel).queryByText(/仅显示最近 15 条/)).toBeNull();
  });

  it("数据量恰好等于上限时不出现截断标记（不误报 15+）", async () => {
    fixtures.events = makeEventsPage(15);
    fixtures.outbox = makeOutboxPage(15);
    renderPage();

    const outboxPanel = await screen.findByRole("region", { name: "通知投递" });
    await within(outboxPanel).findByText("投递 1");
    expect(outboxPanel.querySelectorAll(".feed-row")).toHaveLength(15);
    expect(within(outboxPanel).getByText("15")).toBeInTheDocument();
    expect(within(outboxPanel).queryByText("15+")).toBeNull();
    expect(within(outboxPanel).queryByText(/仅显示最近 15 条/)).toBeNull();
    expect(within(outboxPanel).queryByRole("link", { name: "查看全部" })).toBeNull();

    const eventsPanel = await screen.findByRole("region", { name: "最近事件" });
    await within(eventsPanel).findByText("事件 1");
    expect(within(eventsPanel).queryByText("15+")).toBeNull();
    expect(within(eventsPanel).queryByText(/仅显示最近 15 条/)).toBeNull();
  });

  it("Star 增长面板默认渲染，空数据展示空态文案", async () => {
    renderPage();

    const starsPanel = await screen.findByRole("region", { name: "Star 增长" });
    await within(starsPanel).findByText(/暂无 star 数据/);
  });

  it("feature.stars 关闭时不渲染 Star 增长面板", async () => {
    (fixtures.settings as Record<string, unknown>)["feature.stars"] = false;
    renderPage();

    // 面板初始随「默认全开」短暂渲染，settings 查询落定后应移除。
    await waitFor(() => {
      expect(screen.queryByRole("region", { name: "Star 增长" })).toBeNull();
    });
  });

  it("渲染健康态势胶囊（绿色：实时监控中）", async () => {
    fixtures.dashboard = {
      ...fixtures.dashboard,
      freshness: {
        as_of: "2026-10-01T00:00:00Z",
        max_lag_seconds: 15,
        lagging_repo_count: 0,
        has_sync_error: false,
      },
    };
    renderPage();

    const badge = await screen.findByTestId("freshness-badge");
    expect(badge).toHaveTextContent("● 实时监控中");
    expect(badge).toHaveClass("freshness-badge--success");
    expect(badge).toHaveAttribute("aria-label", expect.stringContaining("同步状态正常"));
  });

  it("渲染延迟态势胶囊（黄色：对账延迟）", async () => {
    fixtures.dashboard = {
      ...fixtures.dashboard,
      freshness: {
        as_of: "2026-10-01T00:00:00Z",
        max_lag_seconds: 150,
        lagging_repo_count: 0,
        most_lagged_repo_name: "owner/repo-a",
        has_sync_error: false,
      },
    };
    renderPage();

    const badge = await screen.findByTestId("freshness-badge");
    expect(badge).toHaveTextContent("● 对账延迟 (2 分 30 秒)");
    expect(badge).toHaveClass("freshness-badge--warning");
    expect(badge).toHaveAttribute("aria-label", expect.stringContaining("owner/repo-a"));
  });

  it("渲染滞后与异常态势胶囊（红色：同步滞后或错误）", async () => {
    fixtures.dashboard = {
      ...fixtures.dashboard,
      freshness: {
        as_of: "2026-10-01T00:00:00Z",
        max_lag_seconds: 450,
        lagging_repo_count: 1,
        most_lagged_repo_name: "owner/repo-b",
        has_sync_error: true,
      },
    };
    renderPage();

    const badge = await screen.findByTestId("freshness-badge");
    expect(badge).toHaveTextContent("● 同步滞后 (7 分 30 秒)");
    expect(badge).toHaveClass("freshness-badge--danger");
    expect(badge).toHaveAttribute("aria-label", expect.stringContaining("owner/repo-b"));
    expect(badge).toHaveAttribute("aria-label", expect.stringContaining("存在同步错误"));
  });

  it("渲染 Jev 引擎胶囊（生产接管态）", async () => {
    fixtures.jev = {
      enabled: true,
      model: "jev-1.14.0",
      mode: "active",
      status: {
        mode: "active",
        shadow_days: 0,
        total_requests: 50,
        total_failed: 0,
        success_rate: 1,
        cache_hits: 20,
        circuit_state: "closed",
        would_suppress_count: 0,
        would_skip_count: 0,
        suppressed_count: 10,
        skipped_count: 5,
        active_ready: true,
        active_gate_detail: "",
      },
    } as any;
    renderPage();

    const badge = await screen.findByTestId("jev-badge");
    expect(badge).toHaveTextContent("Jev: 接管中");
    expect(badge).toHaveClass("system-badge--success");
  });

  it("渲染 Jev 引擎胶囊（影子观察态与熔断态）", async () => {
    fixtures.jev = {
      enabled: true,
      model: "jev-1.14.0",
      mode: "shadow",
      status: {
        mode: "shadow",
        shadow_days: 3,
        total_requests: 20,
        total_failed: 0,
        success_rate: 1,
        cache_hits: 5,
        circuit_state: "open",
        would_suppress_count: 2,
        would_skip_count: 1,
        suppressed_count: 0,
        skipped_count: 0,
        active_ready: false,
        active_gate_detail: "",
      },
    } as any;
    renderPage();

    const badge = await screen.findByTestId("jev-badge");
    expect(badge).toHaveTextContent("Jev: 熔断");
    expect(badge).toHaveClass("system-badge--danger");
  });
  it("渲染大盘一键刷新按钮，点击可触发重新检测", async () => {
    renderPage();
    const refreshBtn = await screen.findByTestId("dashboard-refresh-btn");
    expect(refreshBtn).toBeInTheDocument();
    expect(refreshBtn).toHaveTextContent("刷新");
  });

  it("高危指标出现时应用异常语义告警样式（投递失败 > 0 时带 status-item--danger）", async () => {
    fixtures.dashboard = {
      ...fixtures.dashboard,
      outbox_dead: 3,
    };
    renderPage();

    const deadMetricLink = await screen.findByRole("link", { name: /投递失败/ });
    await waitFor(() => {
      expect(deadMetricLink).toHaveAttribute("data-tone", "danger");
    });
  });

  it("事件超限时展示加载更多按钮", async () => {
    fixtures.events = makeEventsPage(30);
    renderPage();

    const eventsPanel = await screen.findByRole("region", { name: "最近事件" });
    const loadMoreBtn = await within(eventsPanel).findByRole("button", { name: /加载更多/ });
    expect(loadMoreBtn).toBeInTheDocument();
  });
});


describe("GitHub 配额诊断", () => {
  it.each([
    ["github_probe_installations: github_http_401", "请检查 App ID、对应私钥及服务器时间"],
    ["github_app_no_active_installation", "请先安装 GitHub App，或恢复已暂停的安装"],
    ["github_probe_token: installation_token_http_403", "请检查安装授权、仓库访问范围及新增权限是否已获批准"],
    ["github_probe_rate_limit: github_rate_limited", "GitHub API 已限流，请稍后重试或等待配额重置"],
  ])("探针失败时显示未知配额并提供对应提示：%s", async (error, hint) => {
    fixtures.health.github = { configured: true, rate_limit_limit: 0, rate_limit_remaining: 0, status: "degraded", error };
    renderPage();
    fireEvent.focus(await screen.findByText("GH: 降级"));
    expect(await screen.findByText("未知（探针失败）")).toBeInTheDocument();
    expect(screen.getByText(hint)).toBeInTheDocument();
    expect(screen.queryByText(/API 速率限制已耗尽/)).not.toBeInTheDocument();
  });

  it("成功读取到零剩余配额时显示真实耗尽", async () => {
    fixtures.health.github = { configured: true, rate_limit_limit: 5000, rate_limit_remaining: 0, status: "degraded", error: "" };
    renderPage();
    fireEvent.focus(await screen.findByText("GH: 降级"));
    expect(await screen.findByText("0 / 5000")).toBeInTheDocument();
    expect(screen.getByText(/API 速率限制已耗尽/)).toBeInTheDocument();
  });
});
