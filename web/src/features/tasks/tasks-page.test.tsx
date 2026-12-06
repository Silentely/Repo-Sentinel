import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "../../lib/api/errors";
import type { TaskListParams, TaskListResponse, TaskRunSummary } from "./api";
import {
  computeTaskMetrics,
  formatDurationMs,
  resolveDrilldownTarget,
} from "./display";
import { TasksPage } from "./tasks-page";

const navigateMock = vi.fn(async () => undefined);
const apiRequestMock = vi.fn();

vi.mock("@tanstack/react-router", () => ({
  Link: ({ to, children, className }: { to: string; children?: ReactNode; className?: string }) => (
    <a href={to} className={className} onClick={(e) => e.preventDefault()}>
      {children}
    </a>
  ),
  useNavigate: () => navigateMock,
}));

vi.mock("../../lib/api/client", () => ({
  apiRequest: (...args: unknown[]) => apiRequestMock(...args),
}));

const sampleTasks: TaskRunSummary[] = [
  {
    module: "fork_sync",
    run_id: "run-running-1",
    status: "running",
    trigger: "manual",
    started_at: "2026-12-06T10:00:00Z",
    duration_ms: 4200,
    total: 5,
    processed: 2,
    succeeded: 2,
    failed: 0,
    capabilities: { cancel: true, retry: true },
    drilldown: { module: "fork_sync", path: "/fork-sync", tab: "runs", run_id: "run-running-1" },
  },
  {
    module: "fork_sync",
    run_id: "run-failed-1",
    status: "failed",
    trigger: "scheduled",
    started_at: "2026-12-06T09:00:00Z",
    finished_at: "2026-12-06T09:01:05Z",
    duration_ms: 65000,
    total: 3,
    processed: 3,
    succeeded: 2,
    failed: 1,
    error_code: "upstream_conflict",
    error_message: "fast-forward failed due to diverged commits on main branch",
    capabilities: { cancel: true, retry: true },
    drilldown: { module: "fork_sync", path: "/fork-sync", tab: "runs", run_id: "run-failed-1" },
  },
  {
    module: "reconcile",
    status: "succeeded",
    trigger: "scheduled",
    started_at: "2026-12-06T08:00:00Z",
    finished_at: "2026-12-06T08:00:02Z",
    duration_ms: 2000,
    total: 10,
    processed: 10,
    capabilities: { cancel: false, retry: false },
    drilldown: { module: "reconcile", path: "/repositories" },
  },
  {
    module: "release_poll",
    status: "never_run",
    total: 0,
    processed: 0,
    capabilities: { cancel: false, retry: false },
    drilldown: { module: "release_poll", path: "/starred-releases" },
  },
];

function parseParamsFromUrl(url: string): TaskListParams {
  const parsed = new URL(url, "http://localhost");
  return {
    module: parsed.searchParams.get("module") ?? undefined,
    status: parsed.searchParams.get("status") ?? undefined,
    page: Number(parsed.searchParams.get("page") ?? "1") || 1,
    pageSize: Number(parsed.searchParams.get("page_size") ?? "25") || 25,
  };
}

function filterItems(params: TaskListParams): TaskListResponse {
  let list = [...sampleTasks];
  if (params.module) {
    list = list.filter((item) => item.module === params.module);
  }
  if (params.status) {
    const allowed = new Set(params.status.split(","));
    list = list.filter((item) => allowed.has(item.status));
  }
  return {
    items: list,
    total: list.length,
    page: params.page ?? 1,
    page_size: params.pageSize ?? 25,
  };
}

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <TasksPage />
    </QueryClientProvider>,
  );
}

describe("TasksPage display helpers", () => {
  it("formats duration and computes overview metrics accurately", () => {
    expect(formatDurationMs(undefined)).toBe("—");
    expect(formatDurationMs(450)).toBe("450 ms");
    expect(formatDurationMs(4200)).toBe("4.2s");
    expect(formatDurationMs(65000)).toBe("1m 5s");

    const metrics = computeTaskMetrics(sampleTasks);
    expect(metrics.total).toBe(4);
    expect(metrics.running).toBe(1);
    expect(metrics.failed).toBe(1);
    expect(metrics.succeeded).toBe(1);
    expect(metrics.neverRun).toBe(1);
  });

  it("maps drilldown paths to frontend routes", () => {
    expect(resolveDrilldownTarget({ module: "reconcile", path: "/repositories" }).to).toBe("/repos");
    expect(
      resolveDrilldownTarget({ module: "notification_delivery", path: "/notifications", tab: "outbox" }).to,
    ).toBe("/notifications/outbox");
    expect(
      resolveDrilldownTarget({ module: "fork_sync", path: "/fork-sync", tab: "runs", run_id: "run-failed-1" }),
    ).toEqual({
      to: "/fork-sync",
      search: { tab: "history", run_id: "run-failed-1" },
      label: "前往上游同步",
    });
  });
});

describe("TasksPage", () => {
  beforeEach(() => {
    window.history.replaceState(null, "", "/tasks");
    navigateMock.mockClear();
    apiRequestMock.mockReset();
    apiRequestMock.mockImplementation(async (url: string) => {
      if (url.startsWith("/api/v1/tasks")) {
        return filterItems(parseParamsFromUrl(url));
      }
      return { id: "ok" };
    });
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("renders overview metrics, never_run status, and capability-gated controls", async () => {
    renderPage();

    expect(await screen.findByText("任务中心")).toBeInTheDocument();
    expect(await screen.findByText("未运行")).toBeInTheDocument();

    // 仅 fork_sync 运行中项有取消按钮、失败项有重试按钮，其余模块无取消/重试按钮
    expect(screen.getAllByRole("button", { name: "取消" })).toHaveLength(1);
    expect(screen.getAllByRole("button", { name: "重试" })).toHaveLength(1);
  });

  it("filters list consistently when clicking overview metric cards", async () => {
    const user = userEvent.setup();

    renderPage();
    await screen.findByText("未运行");

    await user.click(screen.getByRole("button", { name: /失败/ }));

    await waitFor(() => {
      expect(screen.queryByText("run-running-1")).not.toBeInTheDocument();
      expect(screen.getByText("fast-forward failed due to diverged commits on main branch")).toBeInTheDocument();
    });
  });

  it("expands failure details and opens detail drawer", async () => {
    const user = userEvent.setup();

    renderPage();
    await screen.findByText("run-failed-1");

    const expandButtons = screen.getAllByRole("button", { name: "展开详情" });
    await user.click(expandButtons[1]!);

    expect(await screen.findByText("查看详情抽屉")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "查看详情抽屉" }));
    expect(await screen.findByText("失败详情")).toBeInTheDocument();
  });

  it("triggers cancel with confirmation and retry for fork_sync tasks", async () => {
    const user = userEvent.setup();

    renderPage();
    await screen.findByText("run-running-1");

    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(await screen.findByText("确认取消任务运行？")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "确认取消" }));
    await waitFor(() => {
      expect(apiRequestMock).toHaveBeenCalledWith(
        "/api/v1/fork-sync/runs/run-running-1/cancel",
        expect.objectContaining({ method: "POST" }),
      );
    });

    await user.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => {
      expect(apiRequestMock).toHaveBeenCalledWith(
        "/api/v1/fork-sync/runs/run-failed-1/retry",
        expect.objectContaining({ method: "POST" }),
      );
    });
  });

  it("shows permission notice on 403 error", async () => {
    apiRequestMock.mockRejectedValue(
      new ApiError({ status: 403, message: "forbidden", errorCode: "forbidden" }),
    );

    renderPage();
    expect(await screen.findByText(/无权查看任务中心/)).toBeInTheDocument();
  });
});
