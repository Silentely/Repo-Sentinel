import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { StarredReleasesPage } from "./starred-releases-page";
import type { MonitorEvent, StarredReleasesConfig, StarredTrackerItem } from "./api";

const mockTrackers: StarredTrackerItem[] = [
  {
    id: "tk-1",
    full_name: "vercel/next.js",
    state: "tracking",
    last_release_tag: "v15.2.0",
    last_release_published_at: "2026-12-05T10:00:00Z",
    last_poll_at: "2026-12-06T09:00:00Z",
    first_seen_at: "2026-10-01T00:00:00Z",
  },
  {
    id: "tk-2",
    full_name: "golang/go",
    state: "disabled",
    last_release_tag: "go1.24.0",
    last_release_published_at: "2026-11-20T10:00:00Z",
    last_poll_at: undefined,
    first_seen_at: "2026-09-01T00:00:00Z",
  },
];

const mockEvents: MonitorEvent[] = [
  {
    id: "ev-2",
    kind: "release",
    action: "published",
    title: "v15.2.0",
    actor: "vercel-release-bot",
    severity: "high",
    occurred_at: "2026-12-05T10:00:00Z",
    html_url: "https://github.com/vercel/next.js/releases/tag/v15.2.0",
    payload_summary: {
      repository: "vercel/next.js",
      tag_name: "v15.2.0",
      prerelease: false,
      ai_summary: "新增 Turbopack 构建缓存优化并修复路由边界问题。",
      has_breaking_changes: true,
      impacted_repos: ["my-org/web-app"],
      upgrade_guidance: "请先升级 React 至 19.1。",
    },
  },
  {
    id: "ev-1",
    kind: "release",
    action: "published",
    title: "v15.1.0",
    actor: "vercel-release-bot",
    severity: "low",
    occurred_at: "2026-11-10T10:00:00Z",
    html_url: "https://github.com/vercel/next.js/releases/tag/v15.1.0",
    payload_summary: {
      repository: "vercel/next.js",
      tag_name: "v15.1.0",
      prerelease: false,
    },
  },
];

const mockConfig: StarredReleasesConfig = {
  username: "octocat",
  star_sync_interval: "6h0m0s",
  release_poll_interval: "10m0s",
  max_trackers: 500,
  notify_prerelease: false,
  enabled: true,
  ai_release_summary_enabled: true,
  last_star_sync_at: "2026-12-06T08:00:00Z",
  counts: {
    tracking: 1,
    inactive: 0,
    disabled: 1,
    unavailable: 0,
  },
};

const {
  listStarredTrackersMock,
  saveStarredReleasesConfigMock,
  setStarredTrackerStateMock,
  deleteStarredTrackerMock,
  syncStarredReleasesMock,
} = vi.hoisted(() => ({
  listStarredTrackersMock: vi.fn(async (params?: { state?: string }) => {
    const items = params?.state
      ? mockTrackers.filter((it) => it.state === params.state)
      : mockTrackers;
    return { items, page: 1, per_page: 20, total: items.length };
  }),
  saveStarredReleasesConfigMock: vi.fn(async (body: Record<string, unknown>) => ({
    ...mockConfig,
    ...body,
  })),
  setStarredTrackerStateMock: vi.fn(async () => ({ ok: true })),
  deleteStarredTrackerMock: vi.fn(async () => ({ ok: true })),
  syncStarredReleasesMock: vi.fn(async () => ({ started: true })),
}));

vi.mock("./api", async () => {
  const actual = await vi.importActual<typeof import("./api")>("./api");
  return {
    ...actual,
    starredReleasesConfigQueryOptions: {
      queryKey: ["starred-releases-config"] as const,
      staleTime: 10_000,
      queryFn: async () => mockConfig,
    },
    starredReleaseEventsQueryOptions: () => ({
      queryKey: ["starred-releases-events", 100] as const,
      staleTime: 15_000,
      queryFn: async () => ({ items: mockEvents, page: 1, per_page: 100, total: mockEvents.length }),
    }),
    listStarredTrackers: listStarredTrackersMock,
    saveStarredReleasesConfig: saveStarredReleasesConfigMock,
    setStarredTrackerState: setStarredTrackerStateMock,
    deleteStarredTracker: deleteStarredTrackerMock,
    syncStarredReleases: syncStarredReleasesMock,
  };
});

function renderPage() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <StarredReleasesPage />
    </QueryClientProvider>,
  );
}

describe("StarredReleasesPage (领域模块化重构)", () => {
  beforeEach(() => {
    localStorage.clear();
    window.history.replaceState(null, "", "/starred-releases");
    vi.clearAllMocks();
  });

  afterEach(() => {
    localStorage.clear();
  });

  it("渲染页头、指标卡片、版本变化、AI 摘要、依赖影响及未检查态", async () => {
    renderPage();

    expect(await screen.findByText("vercel/next.js")).toBeInTheDocument();
    expect(screen.getByText("golang/go")).toBeInTheDocument();
    expect(screen.getByText("v15.1.0 → v15.2.0")).toBeInTheDocument();
    expect(screen.getByText(/新增 Turbopack 构建缓存优化/)).toBeInTheDocument();
    expect(screen.getByText("破坏性变更")).toBeInTheDocument();
    expect(screen.getByText("影响 1 仓")).toBeInTheDocument();
    expect(screen.getByText("未检查")).toBeInTheDocument();
  });

  it("支持表格与卡片视图切换并持久化到 localStorage", async () => {
    const user = userEvent.setup();
    renderPage();

    expect(await screen.findByRole("table")).toBeInTheDocument();

    const cardsBtn = screen.getByRole("button", { name: "卡片" });
    await user.click(cardsBtn);

    expect(localStorage.getItem("reposentinel-starred-releases-view")).toBe("cards");
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(screen.getByText("vercel/next.js")).toBeInTheDocument();
  });

  it("支持展开版本历史下钻面板", async () => {
    const user = userEvent.setup();
    renderPage();

    await screen.findByText("vercel/next.js");
    await user.click(screen.getByRole("button", { name: "展开 vercel/next.js 版本历史" }));

    const expanded = screen.getByTestId("starred-expanded-tk-1");
    expect(within(expanded).getByText(/请先升级 React 至 19\.1/)).toBeInTheDocument();
    expect(within(expanded).getByText("v15.1.0")).toBeInTheDocument();
  });

  it("支持快捷停用与恢复追踪", async () => {
    const user = userEvent.setup();
    renderPage();

    await screen.findByText("vercel/next.js");
    await user.click(screen.getByRole("button", { name: "停用追踪 vercel/next.js" }));
    expect(setStarredTrackerStateMock).toHaveBeenCalledWith("tk-1", "disabled");

    await user.click(screen.getByRole("button", { name: "恢复追踪 golang/go" }));
    expect(setStarredTrackerStateMock).toHaveBeenCalledWith("tk-2", "tracking");
  });

  it("配置抽屉保存成功关闭，保存失败保留用户输入并显示错误", async () => {
    const user = userEvent.setup();
    saveStarredReleasesConfigMock.mockRejectedValueOnce(new Error("网络异常，请重试"));
    renderPage();

    await screen.findByText("vercel/next.js");
    await user.click(screen.getByRole("button", { name: /追踪配置/ }));

    const dialog = screen.getByRole("dialog", { name: "Star Release 追踪配置" });
    const usernameInput = within(dialog).getByLabelText("GitHub 用户名");
    await user.clear(usernameInput);
    await user.type(usernameInput, "torvalds");
    await user.click(within(dialog).getByRole("button", { name: "保存配置" }));

    expect(await within(dialog).findByText("保存配置失败")).toBeInTheDocument();
    expect(usernameInput).toHaveValue("torvalds");

    // 再次保存成功应关闭抽屉
    await user.click(within(dialog).getByRole("button", { name: "保存配置" }));
    expect(screen.queryByRole("dialog", { name: "Star Release 追踪配置" })).not.toBeInTheDocument();
  });
});
