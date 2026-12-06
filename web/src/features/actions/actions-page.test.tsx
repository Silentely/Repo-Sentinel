import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ActionsPage } from "./actions-page";
import {
  computeActionsMetrics,
  formatDurationSeconds,
  resolveFailureAttribution,
  resolveRunDurationSeconds,
} from "./display";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children, to, ...rest }: { children: React.ReactNode; to: string }) => (
    <a href={to} {...rest}>
      {children}
    </a>
  ),
}));

const now = Date.now();
const isoAgo = (minutes: number) => new Date(now - minutes * 60_000).toISOString();

const MOCK_REPOS = [
  {
    id: "repo-1",
    owner: "octo",
    name: "core",
    full_name: "octo/core",
    type: "github_app",
    installation_id: "101",
    is_archived: false,
    enabled: true,
    html_url: "https://github.com/octo/core",
  },
  {
    id: "repo-2",
    owner: "acme-org",
    name: "web",
    full_name: "acme-org/web",
    type: "github_app",
    installation_id: "202",
    is_archived: false,
    enabled: true,
    html_url: "https://github.com/acme-org/web",
  },
];

const MOCK_INSTALLATIONS = [
  {
    installation_id: 101,
    account_login: "octo",
    account_type: "User",
    monitor_enabled: true,
    fork_sync_enabled: true,
  },
  {
    installation_id: 202,
    account_login: "acme-org",
    account_type: "Organization",
    monitor_enabled: true,
    fork_sync_enabled: false,
  },
];

const MOCK_RUNS = [
  {
    id: "run-1",
    workflow_name: "CI Build & Test",
    run_number: 420,
    head_branch: "main",
    conclusion: "failure",
    status: "completed",
    html_url: "https://github.com/octo/core/actions/runs/420",
    repository_id: "repo-1",
    repository_full_name: "octo/core",
    actor: "alice",
    event: "push",
    run_attempt: 2,
    run_started_at: isoAgo(35),
    run_completed_at: isoAgo(30),
    ignored: false,
  },
  {
    id: "run-2",
    workflow_name: "Frontend Lint & Build",
    run_number: 188,
    head_branch: "feat/actions-ui",
    conclusion: "success",
    status: "completed",
    html_url: "https://github.com/acme-org/web/actions/runs/188",
    repository_id: "repo-2",
    repository_full_name: "acme-org/web",
    actor: "bob",
    event: "pull_request",
    run_attempt: 1,
    run_started_at: isoAgo(20),
    run_completed_at: isoAgo(18),
    ignored: false,
  },
  {
    id: "run-3",
    workflow_name: "Nightly E2E",
    run_number: 77,
    head_branch: "main",
    conclusion: "timed_out",
    status: "completed",
    html_url: "https://github.com/octo/core/actions/runs/77",
    repository_id: "repo-1",
    repository_full_name: "octo/core",
    actor: "ci-bot",
    event: "schedule",
    run_attempt: 1,
    run_started_at: isoAgo(90),
    ignored: false,
  },
  {
    id: "run-4",
    workflow_name: "Deploy Staging",
    run_number: 12,
    head_branch: "main",
    conclusion: null,
    status: "in_progress",
    html_url: "https://github.com/octo/core/actions/runs/12",
    repository_id: "repo-1",
    repository_full_name: "octo/core",
    actor: "alice",
    event: "workflow_dispatch",
    run_attempt: 1,
    run_started_at: isoAgo(5),
    ignored: false,
  },
  {
    id: "run-5",
    workflow_name: "Legacy Job",
    run_number: 3,
    head_branch: "old",
    conclusion: "failure",
    status: "completed",
    html_url: "https://github.com/octo/core/actions/runs/3",
    repository_id: "repo-1",
    repository_full_name: "octo/core",
    actor: "charlie",
    event: "push",
    run_attempt: 1,
    run_started_at: isoAgo(200),
    run_completed_at: isoAgo(199),
    ignored: true,
  },
];

function mockFetch(runs = MOCK_RUNS) {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
    const json = (body: unknown) =>
      new Response(JSON.stringify(body), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });

    if (url.includes("/api/v1/settings")) {
      return json({
        items: [{ key: "feature.actions", value: "true" }],
      });
    }
    if (url.includes("/api/v1/repositories")) {
      return json({ items: MOCK_REPOS, total: MOCK_REPOS.length });
    }
    if (url.includes("/api/v1/github/installations")) {
      return json({ items: MOCK_INSTALLATIONS, total: MOCK_INSTALLATIONS.length });
    }
    if (url.includes("/api/v1/actions/insights")) {
      return json({
        total_runs: 4,
        success_runs: 1,
        failed_runs: 2,
        cancelled_runs: 0,
        success_rate: 33.3,
        avg_duration_seconds: 210,
        median_duration_seconds: 180,
        p95_duration_seconds: 300,
        top_failing_workflows: [],
        failure_clusters: [],
      });
    }
    if (url.includes("/api/v1/workflow-runs")) {
      return json({ items: runs, total: runs.length });
    }
    return json({});
  });
}

function renderPage() {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={qc}>
      <ActionsPage />
    </QueryClientProvider>,
  );
}

describe("ActionsPage", () => {
  beforeEach(() => {
    window.history.replaceState({}, "", "/actions");
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it("指标统计与列表筛选保持严格一致", async () => {
    mockFetch();
    renderPage();

    await waitFor(() => {
      expect(screen.getByRole("table")).toBeInTheDocument();
    });

    // 非忽略运行共 4 条（run-5 已忽略）
    const table = screen.getByRole("table");
    expect(within(table).getAllByRole("row")).toHaveLength(1 + 4);

    // 点击「失败运行」指标卡，应只显示 2 条失败运行（run-1 failure + run-3 timed_out）
    const failedMetric = screen.getByRole("button", { name: /失败运行/ });
    expect(within(failedMetric).getByText("2")).toBeInTheDocument();
    fireEvent.click(failedMetric);

    await waitFor(() => {
      expect(within(table).getAllByRole("row")).toHaveLength(1 + 2);
    });
    expect(within(table).getByText("CI Build & Test")).toBeInTheDocument();
    expect(within(table).getByText("Nightly E2E")).toBeInTheDocument();
    expect(within(table).queryByText("Frontend Lint & Build")).not.toBeInTheDocument();
  });

  it("支持展开行与详情抽屉，并正确展示失败归因、重试与无耗时数据", async () => {
    mockFetch();
    renderPage();

    await waitFor(() => {
      expect(screen.getByRole("table")).toBeInTheDocument();
    });

    // 重试记录显示
    expect(screen.getByText("第 2 次 (重试 1 次)")).toBeInTheDocument();
    // 缺少完成时间的运行显式展示「无数据」
    expect(screen.getAllByText("无数据").length).toBeGreaterThanOrEqual(1);

    // 展开第一行
    const expandButtons = screen.getAllByRole("button", { name: "展开运行详情" });
    fireEvent.click(expandButtons[0]!);
    expect(screen.getByText(/失败归因：构建或测试失败/)).toBeInTheDocument();

    // 打开右侧详情抽屉
    fireEvent.click(screen.getByRole("button", { name: "查看完整详情" }));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText("CI Build & Test #420")).toBeInTheDocument();
    expect(within(dialog).getByText("构建或测试失败")).toBeInTheDocument();
  });

  it("display 工具函数边界正确处理无数据与归因", () => {
    const metrics = computeActionsMetrics(MOCK_RUNS);
    expect(metrics.total).toBe(4);
    expect(metrics.failed).toBe(2);
    expect(metrics.success).toBe(1);
    expect(metrics.inProgress).toBe(1);
    expect(metrics.ignored).toBe(1);
    expect(metrics.retryRuns).toBe(1);
    expect(metrics.durationSampleCount).toBe(2);

    expect(resolveRunDurationSeconds(MOCK_RUNS[2]!)).toBeNull();
    expect(formatDurationSeconds(null)).toBe("无数据");
    expect(formatDurationSeconds(300)).toBe("5m");

    expect(resolveFailureAttribution(MOCK_RUNS[2]!)?.label).toBe("执行超时");
    expect(resolveFailureAttribution(MOCK_RUNS[1]!)).toBeNull();
  });
});
