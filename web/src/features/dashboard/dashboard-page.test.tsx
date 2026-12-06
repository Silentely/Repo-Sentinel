import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "../../lib/api/errors";
import {
  DASHBOARD_METRIC_LINKS,
  buildHref,
  computeDashboardTasksSummary,
  computeForkSyncHealth,
  computeNotificationHealth,
  resolveFreshnessView,
} from "./display";

const navigateSpy = vi.hoisted(() => vi.fn());

vi.mock("@tanstack/react-router", () => ({
  Link: ({
    to,
    children,
    className,
    ...rest
  }: {
    to: string;
    children?: ReactNode;
    className?: string;
    [key: string]: unknown;
  }) => (
    <a href={to} className={className} {...rest}>
      {children}
    </a>
  ),
  useNavigate: () => navigateSpy,
}));

const fixtures = vi.hoisted(() => ({
  dashboardError: null as Error | null,
  dashboard: {
    open_issues: 4,
    open_pulls: 2,
    failed_actions: 3,
    open_security: 1,
    events_24h: 12,
    outbox_dead: 2,
    repos_active: 5,
    repos_baseline: 1,
    channels_enabled: 2,
  },
  forkOverview: {
    total: 6,
    current: 3,
    behind: 1,
    diverged: 0,
    pending_pr: 1,
    failed: 1,
    disabled: 1,
  },
  tasks: {
    items: [
      {
        module: "fork_sync",
        run_id: "run-1",
        status: "running",
        total: 6,
        processed: 2,
        started_at: "2026-12-06T12:00:00Z",
        capabilities: { cancel: true, retry: false },
        drilldown: { module: "fork_sync", path: "/fork-sync" },
      },
      {
        module: "reconcile",
        run_id: "run-2",
        status: "failed",
        total: 5,
        processed: 5,
        failed: 1,
        started_at: "2026-12-06T11:50:00Z",
        capabilities: { cancel: false, retry: false },
        drilldown: { module: "reconcile", path: "/repos" },
      },
    ],
    total: 2,
    page: 1,
    page_size: 100,
  },
}));

vi.mock("../monitor/api", async () => {
  const actual = await vi.importActual<typeof import("../monitor/api")>("../monitor/api");
  return {
    ...actual,
    dashboardQueryOptions: {
      queryKey: ["dashboard"],
      queryFn: () =>
        fixtures.dashboardError
          ? Promise.reject(fixtures.dashboardError)
          : Promise.resolve(fixtures.dashboard),
    },
    settingsQueryOptions: {
      queryKey: ["settings"],
      queryFn: () =>
        Promise.resolve({
          "feature.issues": true,
          "feature.pull_requests": true,
          "feature.actions": true,
          "feature.security_alerts": true,
          "feature.stars": false,
        }),
    },
    githubConfigQueryOptions: {
      queryKey: ["github-config"],
      queryFn: () =>
        Promise.resolve({
          webhook_secret_configured: true,
          app_id_configured: true,
          private_key_configured: true,
        }),
    },
    repositoriesQueryOptions: {
      queryKey: ["repositories"],
      queryFn: () =>
        Promise.resolve({
          items: [
            {
              id: "r1",
              owner: "acme",
              name: "very-long-repository-name-for-layout-check",
              full_name: "acme/very-long-repository-name-for-layout-check",
              sync_status: "active",
              is_archived: false,
            },
          ],
          page: 1,
          per_page: 100,
          total: 1,
        }),
    },
    eventsQueryOptions: (limit = 15) => ({
      queryKey: ["events", limit],
      queryFn: () => Promise.resolve({ items: [], total: 0, page: 1, per_page: limit }),
    }),
    outboxQueryOptions: (status = "", channel = "", limit = 15) => ({
      queryKey: ["outbox", status, channel, limit],
      queryFn: () => Promise.resolve({ items: [], total: 0, page: 1, per_page: limit }),
    }),
    systemHealthQueryOptions: {
      queryKey: ["system-health"],
      queryFn: () =>
        Promise.resolve({
          status: "ok",
          database_ok: true,
          database_driver: "sqlite",
          uptime_seconds: 3600,
          goroutines: 20,
          memory_alloc_mb: 32,
          outbox: { pending_count: 1, delivered_count: 25, dead_count: 2 },
        }),
    },
    jevConfigQueryOptions: {
      queryKey: ["system", "jev"],
      queryFn: () => Promise.resolve({ enabled: false, mode: "disabled" }),
    },
  };
});

vi.mock("../fork-sync/api", () => ({
  forkQueryKey: ["fork-sync"],
  getOverview: () => Promise.resolve(fixtures.forkOverview),
}));

vi.mock("../tasks/api", () => ({
  tasksQueryKey: ["tasks"],
  tasksOverviewQueryOptions: () => ({
    queryKey: ["tasks", "overview"],
    queryFn: () => Promise.resolve(fixtures.tasks),
  }),
}));

import { DashboardPage } from "./dashboard-page";

function renderPage() {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={qc}>
      <DashboardPage />
    </QueryClientProvider>,
  );
}

describe("dashboard display helpers", () => {
  it("buildHref 正确拼接目标模块筛选参数", () => {
    expect(buildHref(DASHBOARD_METRIC_LINKS.failedActions)).toBe("/actions?status=failure");
    expect(buildHref(DASHBOARD_METRIC_LINKS.openIssues)).toBe("/issues?status=open");
    expect(buildHref(DASHBOARD_METRIC_LINKS.openPulls)).toBe("/pull-requests?state=open");
    expect(buildHref(DASHBOARD_METRIC_LINKS.openSecurity)).toBe("/security?state=open");
    expect(buildHref(DASHBOARD_METRIC_LINKS.outboxDead)).toBe("/notifications/outbox?status=dead");
    expect(buildHref(DASHBOARD_METRIC_LINKS.reposActive)).toBe("/repos");
  });

  it("resolveFreshnessView 区分正常/延迟/滞后", () => {
    const asOf = "2026-12-06T12:00:00Z";
    expect(resolveFreshnessView({ max_lag_seconds: 12, lagging_repo_count: 0, has_sync_error: false, as_of: asOf })?.tone).toBe("success");
    expect(resolveFreshnessView({ max_lag_seconds: 120, lagging_repo_count: 0, has_sync_error: false, as_of: asOf })?.tone).toBe("warning");
    expect(resolveFreshnessView({ max_lag_seconds: 600, lagging_repo_count: 1, has_sync_error: false, as_of: asOf })?.tone).toBe("danger");
  });

  it("computeForkSyncHealth / computeNotificationHealth / computeDashboardTasksSummary 正确聚合状态", () => {
    expect(computeForkSyncHealth(fixtures.forkOverview).tone).toBe("danger");
    expect(computeNotificationHealth(fixtures.dashboard as never).tone).toBe("danger");
    expect(computeDashboardTasksSummary(fixtures.tasks.items).tone).toBe("danger");
  });
});

describe("DashboardPage (新模块)", () => {
  beforeEach(() => {
    navigateSpy.mockReset();
    fixtures.dashboardError = null;
    window.localStorage.clear();
  });

  it("点击指标卡片跳转到对应模块并带入匹配筛选参数", async () => {
    renderPage();

    const failedActionsBtn = await screen.findByRole("button", { name: /失败 Actions/ });
    fireEvent.click(failedActionsBtn);
    expect(navigateSpy).toHaveBeenCalledWith({ to: "/actions?status=failure" });

    const openIssuesBtn = screen.getByRole("button", { name: /开放 Issue/ });
    fireEvent.click(openIssuesBtn);
    expect(navigateSpy).toHaveBeenCalledWith({ to: "/issues?status=open" });

    const openSecurityBtn = screen.getByRole("button", { name: /开放安全告警/ });
    fireEvent.click(openSecurityBtn);
    expect(navigateSpy).toHaveBeenCalledWith({ to: "/security?state=open" });
  });

  it("渲染 Fork Sync 状态与后台任务/通知健康双栏面板", async () => {
    renderPage();

    expect(await screen.findByRole("heading", { name: "Fork Sync 状态" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "后台任务与通知健康" })).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByText("1 个同步失败")).toBeInTheDocument();
      expect(screen.getByText("任务: 1 个任务异常")).toBeInTheDocument();
      expect(screen.getByText("通知: 2 条死信失败")).toBeInTheDocument();
    });
  });

  it("仪表盘接口返回 403 时渲染权限不足提示", async () => {
    fixtures.dashboardError = new ApiError({ status: 403, errorCode: "forbidden", message: "无权访问" });
    renderPage();

    expect(await screen.findByText(/当前账号无权查看值守概览统计/)).toBeInTheDocument();
  });
});
