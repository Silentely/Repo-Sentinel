import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "../../lib/api/errors";
import {
  computeDashboardTasksSummary,
  computeForkSyncHealth,
  computeNotificationHealth,
  resolveFreshnessView,
} from "./display";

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
  const rootRoute = createRootRoute();
  const dashboardRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: "/",
    component: DashboardPage,
  });
  const targets = ["/actions", "/issues", "/security", "/tasks", "/notifications/outbox"] as const;
  const routeTree = rootRoute.addChildren([
    dashboardRoute,
    ...targets.map((path) => createRoute({ getParentRoute: () => rootRoute, path })),
  ]);
  const router = createRouter({ routeTree, history: createMemoryHistory({ initialEntries: ["/"] }) });
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return router;
}

describe("dashboard display helpers", () => {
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
    vi.spyOn(window, "scrollTo").mockImplementation(() => {});
    fixtures.dashboardError = null;
    window.localStorage.clear();
  });

  it.each([
    [/失败 Actions/, "/actions", { status: "failure" }],
    [/开放 Issue/, "/issues", { state: "open" }],
    [/开放安全告警/, "/security", { state: "open" }],
  ])("点击 %s 时通过路由传递列表筛选", async (name, pathname, search) => {
    const router = renderPage();

    fireEvent.click(await screen.findByRole("button", { name }));

    await waitFor(() => expect(router.state.location).toMatchObject({ pathname, search }));
  });

  it.each([
    [/运行中任务/, { status: "running,queued" }],
    [/异常任务/, { status: "failed,partial_failed,interrupted" }],
  ])("点击 %s 时覆盖指标统计的全部任务状态", async (name, search) => {
    const router = renderPage();

    fireEvent.click(await screen.findByRole("link", { name }));

    await waitFor(() => expect(router.state.location).toMatchObject({ pathname: "/tasks", search }));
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

  it("支持从 localStorage 恢复拖拽面板顺序并可一键恢复默认顺序", async () => {
    window.localStorage.setItem(
      "reposentinel-dashboard-panel-order",
      JSON.stringify(["outbox", "events", "stars"]),
    );
    renderPage();

    expect(await screen.findByRole("button", { name: "拖拽调整「最近事件」顺序" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "拖拽调整「通知投递」顺序" })).toBeInTheDocument();

    await waitFor(() => {
      const orderedKeys = Array.from(document.querySelectorAll(".rs-sortable-panel")).map((el) =>
        el.getAttribute("data-panel-key"),
      );
      expect(orderedKeys).toEqual(["outbox", "events"]);
    });

    const resetBtn = screen.getByRole("button", { name: "恢复默认顺序" });
    fireEvent.click(resetBtn);

    await waitFor(() => {
      const nextKeys = Array.from(document.querySelectorAll(".rs-sortable-panel")).map((el) =>
        el.getAttribute("data-panel-key"),
      );
      expect(nextKeys).toEqual(["events", "outbox"]);
    });
    expect(screen.queryByRole("button", { name: "恢复默认顺序" })).toBeNull();
  });

  it("刷新全部时若有接口返回 500，按钮展示失败态而非已刷新", async () => {
    renderPage();
    expect(await screen.findByTestId("dashboard-refresh-btn")).toBeInTheDocument();

    fixtures.dashboardError = new ApiError({ status: 500, errorCode: "internal_error", message: "boom" });
    fireEvent.click(screen.getByTestId("dashboard-refresh-btn"));

    await waitFor(
      () => {
        const btn = screen.getByTestId("dashboard-refresh-btn");
        expect(btn).toHaveAttribute("data-status", "error");
        expect(btn).toHaveTextContent("刷新失败");
      },
      { timeout: 4000 },
    );
  });
});
