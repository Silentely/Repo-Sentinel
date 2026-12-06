import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { WorkItem } from "../monitor/work-item-helpers";
import {
  formatChecksSummary,
  resolveMergeReadiness,
  resolvePRCheckKey,
  resolvePRReviewKey,
  resolvePRStateKey,
} from "./display";
import { PullRequestsPage } from "./pull-requests-page";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children, to }: { children: React.ReactNode; to: string }) => <a href={to}>{children}</a>,
}));

const apiRequestMock = vi.fn();
vi.mock("../../lib/api/client", () => ({
  apiRequest: (...args: unknown[]) => apiRequestMock(...args),
}));

const samplePRs: WorkItem[] = [
  {
    id: "pr-1",
    kind: "pull_request",
    number: 101,
    title: "feat: add unified PR workbench",
    state: "open",
    html_url: "https://github.com/acme/alpha/pull/101",
    author: "alice",
    repository_id: "repo-1",
    repository_full_name: "acme/alpha",
    review_decision: "approved",
    reviewers: ["bob"],
    check_status: "success",
    checks_total: 4,
    checks_passed: 4,
    labels: ["enhancement"],
    source_updated_at: "2026-12-06T08:00:00Z",
  },
  {
    id: "pr-2",
    kind: "pull_request",
    number: 102,
    title: "fix: resolve flaky ci test",
    state: "open",
    html_url: "https://github.com/beta-org/service/pull/102",
    author: "dependabot[bot]",
    author_is_bot: true,
    repository_id: "repo-2",
    repository_full_name: "beta-org/service",
    review_decision: "changes_requested",
    check_status: "failure",
    checks_total: 3,
    checks_passed: 1,
    source_updated_at: "2026-12-06T09:00:00Z",
  },
  {
    id: "pr-3",
    kind: "pull_request",
    number: 103,
    title: "chore: draft migration",
    state: "open",
    draft: true,
    html_url: "https://github.com/acme/alpha/pull/103",
    author: "charlie",
    repository_id: "repo-1",
    repository_full_name: "acme/alpha",
    source_updated_at: "2026-12-06T09:30:00Z",
  },
];

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <PullRequestsPage />
    </QueryClientProvider>,
  );
}

describe("PR display helpers", () => {
  it("无后端数据时返回未检查而非编造数据", () => {
    const emptyPR: WorkItem = {
      id: "pr-empty",
      kind: "pull_request",
      number: 1,
      title: "empty",
      state: "open",
      html_url: "",
      author: "dev",
    };
    expect(resolvePRStateKey(emptyPR)).toBe("open");
    expect(resolvePRReviewKey(emptyPR)).toBe("unchecked");
    expect(resolvePRCheckKey(emptyPR)).toBe("unchecked");
    expect(formatChecksSummary(emptyPR)).toBe("无数据");
    expect(resolveMergeReadiness(emptyPR).key).toBe("unchecked");
  });

  it("正确计算可合入、受阻与草稿状态", () => {
    expect(resolveMergeReadiness(samplePRs[0]!).key).toBe("ready");
    expect(resolveMergeReadiness(samplePRs[1]!).key).toBe("blocked");
    expect(resolveMergeReadiness(samplePRs[2]!).key).toBe("draft");
  });
});

describe("PullRequestsPage", () => {
  beforeEach(() => {
    window.history.replaceState({}, "", "/pull-requests");
    apiRequestMock.mockReset();
    apiRequestMock.mockImplementation((url: string) => {
      if (url.startsWith("/api/v1/settings")) {
        return Promise.resolve({ items: [{ key: "feature.pull_requests", value: "true" }] });
      }
      if (url.startsWith("/api/v1/repositories")) {
        return Promise.resolve({
          items: [
            { id: "repo-1", full_name: "acme/alpha", name: "alpha", archived: false, disabled: false },
            { id: "repo-2", full_name: "beta-org/service", name: "service", archived: false, disabled: false },
          ],
          total: 2,
        });
      }
      if (url.startsWith("/api/v1/work-items")) {
        return Promise.resolve({ items: samplePRs, total: samplePRs.length, page: 1, per_page: 20 });
      }
      return Promise.resolve({});
    });
  });

  afterEach(() => {
    cleanup();
  });

  it("渲染 PR 列表、总览指标并支持指标点击筛选", async () => {
    renderPage();

    await waitFor(() => {
      expect(screen.getByText("feat: add unified PR workbench")).toBeTruthy();
    });
    expect(screen.getByText("fix: resolve flaky ci test")).toBeTruthy();
    expect(screen.getByText("chore: draft migration")).toBeTruthy();

    // 点击「受阻 / 需关注」指标卡片，仅显示 pr-2
    fireEvent.click(screen.getByRole("button", { name: /受阻 \/ 需关注/ }));
    expect(screen.queryByText("feat: add unified PR workbench")).toBeNull();
    expect(screen.getByText("fix: resolve flaky ci test")).toBeTruthy();
  });

  it("支持展开行与打开右侧详情抽屉", async () => {
    renderPage();

    await waitFor(() => {
      expect(screen.getByText("feat: add unified PR workbench")).toBeTruthy();
    });

    // 展开行
    fireEvent.click(screen.getByRole("button", { name: "展开 #101 详情" }));
    expect(screen.getByText("CI Checks 汇总")).toBeTruthy();

    // 打开右侧详情抽屉
    fireEvent.click(screen.getByText("feat: add unified PR workbench"));
    expect(screen.getByRole("dialog", { name: "PR #101 详情" })).toBeTruthy();
    expect(screen.getByText("AI 代码审查与合规裁决")).toBeTruthy();
  });

  it("支持多选并展示批量操作栏", async () => {
    renderPage();

    await waitFor(() => {
      expect(screen.getByText("feat: add unified PR workbench")).toBeTruthy();
    });

    fireEvent.click(screen.getByLabelText("选择 #101"));
    expect(screen.getByText("已选择 1 条 PR")).toBeTruthy();
    expect(screen.getByRole("button", { name: "批量归档" })).toBeTruthy();
  });
});
