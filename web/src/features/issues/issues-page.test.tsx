import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { IssuesPage } from "./issues-page";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children, to, ...rest }: { children: React.ReactNode; to: string }) => (
    <a href={to} {...rest}>
      {children}
    </a>
  ),
}));

const now = Date.now();
const daysAgoIso = (days: number) => new Date(now - days * 86_400_000).toISOString();

const MOCK_REPOS = [
  {
    id: "repo-1",
    owner: "octo",
    name: "core",
    full_name: "octo/core",
    type: "github_app",
    installation_id: "101",
    archived: false,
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
    archived: false,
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

const MOCK_ISSUES = [
  {
    id: "iss-1",
    kind: "issue",
    number: 101,
    title: "生产环境数据库连接池偶发耗尽导致请求超时",
    state: "open",
    html_url: "https://github.com/octo/core/issues/101",
    author: "alice",
    author_is_bot: false,
    repository_id: "repo-1",
    repository_full_name: "octo/core",
    labels: ["P0", "bug", "database"],
    assignees: ["bob"],
    milestone: "v2.4",
    source_updated_at: daysAgoIso(10),
    ignored: false,
  },
  {
    id: "iss-2",
    kind: "issue",
    number: 102,
    title: "优化暗色模式下的按钮对比度",
    state: "open",
    html_url: "https://github.com/acme-org/web/issues/102",
    author: "dependabot[bot]",
    author_is_bot: true,
    repository_id: "repo-2",
    repository_full_name: "acme-org/web",
    labels: ["ui", "P2"],
    source_updated_at: daysAgoIso(1),
    ignored: false,
  },
  {
    id: "iss-3",
    kind: "issue",
    number: 99,
    title: "历史已归档的旧文档问题",
    state: "open",
    html_url: "https://github.com/octo/core/issues/99",
    author: "charlie",
    author_is_bot: false,
    repository_id: "repo-1",
    repository_full_name: "octo/core",
    labels: ["docs"],
    source_updated_at: daysAgoIso(20),
    ignored: true,
  },
  {
    id: "iss-4",
    kind: "issue",
    number: 88,
    title: "已修复的缓存穿透问题",
    state: "closed",
    html_url: "https://github.com/octo/core/issues/88",
    author: "alice",
    author_is_bot: false,
    repository_id: "repo-1",
    repository_full_name: "octo/core",
    labels: ["P1"],
    source_updated_at: daysAgoIso(5),
    ignored: false,
  },
];

function renderPage() {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={qc}>
      <IssuesPage />
    </QueryClientProvider>,
  );
}

describe("IssuesPage", () => {
  const batchIgnoreCalls: Array<{ ids: string[]; ignored: boolean }> = [];

  beforeEach(() => {
    batchIgnoreCalls.length = 0;
    window.history.replaceState({}, "", "/issues");
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.includes("/api/v1/settings")) {
          return new Response(
            JSON.stringify({ items: [{ key: "feature.issues", value: "true" }] }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          );
        }
        if (url.includes("/api/v1/repositories")) {
          return new Response(JSON.stringify({ items: MOCK_REPOS, total: MOCK_REPOS.length }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          });
        }
        if (url.includes("/api/v1/github/installations")) {
          return new Response(
            JSON.stringify({ items: MOCK_INSTALLATIONS, total: MOCK_INSTALLATIONS.length }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          );
        }
        if (url.includes("/api/v1/work-items/batch-ignore") && init?.method === "POST") {
          const body = JSON.parse(String(init.body)) as { ids: string[]; ignored: boolean };
          batchIgnoreCalls.push(body);
          return new Response(JSON.stringify({ updated: body.ids.length }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          });
        }
        if (url.includes("/api/v1/work-items")) {
          return new Response(JSON.stringify({ items: MOCK_ISSUES, total: MOCK_ISSUES.length }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          });
        }
        return new Response(JSON.stringify({}), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }),
    );
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it("renders metrics and keeps table rows strictly aligned when clicking metric cards", async () => {
    renderPage();

    const table = await screen.findByRole("table");
    // 默认显示待处理（2 条：#101 与 #102）
    expect(within(table).getAllByRole("checkbox").length).toBe(3); // 1 全选 + 2 行
    expect(screen.getByText(/生产环境数据库连接池偶发耗尽/)).toBeTruthy();
    expect(screen.getByText(/优化暗色模式下的按钮对比度/)).toBeTruthy();

    // 点击「停滞 ≥ 7 天」指标（值为 1：仅 #101）
    fireEvent.click(screen.getByRole("button", { name: /停滞 ≥ 7 天/ }));
    await waitFor(() => {
      expect(within(screen.getByRole("table")).getAllByRole("checkbox").length).toBe(2);
    });
    expect(screen.getByText(/生产环境数据库连接池偶发耗尽/)).toBeTruthy();
    expect(screen.queryByText(/优化暗色模式下的按钮对比度/)).toBeNull();

    // 点击「高优先级」指标（值为 1：仅 #101）
    fireEvent.click(screen.getByRole("button", { name: /高优先级/ }));
    await waitFor(() => {
      expect(within(screen.getByRole("table")).getAllByRole("checkbox").length).toBe(2);
    });

    // 点击「已归档 / 已关闭」指标（值为 2：#99 与 #88）
    fireEvent.click(screen.getByRole("button", { name: /已归档 \/ 已关闭/ }));
    await waitFor(() => {
      expect(within(screen.getByRole("table")).getAllByRole("checkbox").length).toBe(3);
    });
    expect(screen.getByText(/历史已归档的旧文档问题/)).toBeTruthy();
    expect(screen.getByText(/已修复的缓存穿透问题/)).toBeTruthy();
  });

  it("supports expandable row, detail drawer, and batch archive", async () => {
    renderPage();
    await screen.findByRole("table");

    // 展开行
    fireEvent.click(screen.getByRole("button", { name: "展开 #101" }));
    expect(screen.getByText(/作者：alice/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "AI Issue 分诊与首响应" })).toBeTruthy();

    // 打开详情抽屉
    fireEvent.click(screen.getByRole("button", { name: /生产环境数据库连接池偶发耗尽/ }));
    const dialog = screen.getByRole("dialog", { name: "Issue #101 详情" });
    expect(within(dialog).getByText("P0 紧急")).toBeTruthy();
    expect(within(dialog).getByText("v2.4")).toBeTruthy();

    // 关闭详情抽屉
    fireEvent.click(within(dialog).getByRole("button", { name: "关闭面板" }));
    expect(screen.queryByRole("dialog", { name: "Issue #101 详情" })).toBeNull();

    // 勾选 #101 并执行批量归档
    fireEvent.click(screen.getByRole("checkbox", { name: "选择 #101" }));
    const batchBtn = screen.getByRole("button", { name: "批量归档" });
    fireEvent.click(batchBtn);

    await waitFor(() => {
      expect(batchIgnoreCalls).toEqual([{ ids: ["iss-1"], ignored: true }]);
    });
  });
});
