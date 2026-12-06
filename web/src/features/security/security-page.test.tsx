import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { SecurityAlert } from "./api";
import { computeSecuritySummary, filterSecurityAlerts } from "./display";
import { SecurityPage } from "./security-page";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children, to, ...rest }: { children: ReactNode; to: string }) => (
    <a href={to} {...rest}>
      {children}
    </a>
  ),
}));

const mockApiRequest = vi.fn();

vi.mock("../../lib/api/client", () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}));

const NOW_ISO = new Date().toISOString();
const OLD_ISO = new Date(Date.now() - 45 * 24 * 60 * 60 * 1000).toISOString();

const SAMPLE_ALERTS: SecurityAlert[] = [
  {
    id: "sec-1",
    repository_id: "repo-1",
    repository_full_name: "acme-org/very-long-service-repository-name-alpha",
    alert_kind: "dependabot",
    alert_number: 101,
    state: "open",
    severity: "critical",
    rule_or_dependency: "openssl >= 3.0.0 remote code execution vulnerability",
    html_url: "https://github.com/acme-org/very-long-service-repository-name-alpha/security/dependabot/101",
    source_updated_at: NOW_ISO,
    ignored: false,
  },
  {
    id: "sec-2",
    repository_id: "repo-1",
    repository_full_name: "acme-org/very-long-service-repository-name-alpha",
    alert_kind: "code_scanning",
    alert_number: 102,
    state: "reopened",
    severity: "high",
    rule_or_dependency: "go/sql-injection",
    html_url: "https://github.com/acme-org/very-long-service-repository-name-alpha/security/code-scanning/102",
    source_updated_at: NOW_ISO,
    ignored: false,
  },
  {
    id: "sec-3",
    repository_id: "repo-2",
    repository_full_name: "personal-user/web-console",
    alert_kind: "secret_scanning",
    alert_number: 103,
    state: "open",
    severity: "medium",
    rule_or_dependency: "github_personal_access_token",
    html_url: "https://github.com/personal-user/web-console/security/secret-scanning/103",
    source_updated_at: OLD_ISO,
    ignored: false,
  },
  {
    id: "sec-4",
    repository_id: "repo-2",
    repository_full_name: "personal-user/web-console",
    alert_kind: "dependabot",
    alert_number: 104,
    state: "dismissed",
    severity: "low",
    rule_or_dependency: "lodash prototype pollution",
    dismissed_reason: "tolerable_risk",
    html_url: "https://github.com/personal-user/web-console/security/dependabot/104",
    source_updated_at: NOW_ISO,
    ignored: false,
  },
  {
    id: "sec-5",
    repository_id: "repo-1",
    repository_full_name: "acme-org/very-long-service-repository-name-alpha",
    alert_kind: "dependabot",
    alert_number: 105,
    state: "open",
    severity: "high",
    rule_or_dependency: "axios ssrf",
    html_url: "https://github.com/acme-org/very-long-service-repository-name-alpha/security/dependabot/105",
    source_updated_at: NOW_ISO,
    ignored: true,
  },
];

function renderWithQuery(ui: ReactNode) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
    },
  });
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
}

describe("Security display helpers — 总览与筛选一致性", () => {
  it("computeSecuritySummary 与 filterSecurityAlerts 计数严格一致", () => {
    const summary = computeSecuritySummary(SAMPLE_ALERTS);

    const openAll = filterSecurityAlerts(SAMPLE_ALERTS, {
      search: "",
      account: "",
      repositoryId: "",
      kind: "",
      severity: "",
      state: "open",
      timeRange: "",
    });
    expect(summary.totalOpen).toBe(openAll.length);
    expect(summary.totalOpen).toBe(3);

    const criticalHigh = filterSecurityAlerts(SAMPLE_ALERTS, {
      search: "",
      account: "",
      repositoryId: "",
      kind: "",
      severity: "critical_high",
      state: "open",
      timeRange: "",
    });
    expect(summary.criticalAndHigh).toBe(criticalHigh.length);
    expect(summary.criticalAndHigh).toBe(2);

    const mediumLow = filterSecurityAlerts(SAMPLE_ALERTS, {
      search: "",
      account: "",
      repositoryId: "",
      kind: "",
      severity: "medium_low",
      state: "open",
      timeRange: "",
    });
    expect(summary.mediumAndLow).toBe(mediumLow.length);
    expect(summary.mediumAndLow).toBe(1);

    const ignoredList = filterSecurityAlerts(SAMPLE_ALERTS, {
      search: "",
      account: "",
      repositoryId: "",
      kind: "",
      severity: "",
      state: "ignored",
      timeRange: "",
    });
    expect(summary.localIgnored).toBe(ignoredList.length);
    expect(summary.localIgnored).toBe(1);
    expect(summary.affectedRepos).toBe(2);
  });
});

describe("SecurityPage", () => {
  beforeEach(() => {
    window.history.replaceState({}, "", "/security");
    mockApiRequest.mockImplementation(async (url: string) => {
      if (url.startsWith("/api/v1/settings")) {
        return { items: [{ key: "feature.security_alerts", value: "true" }] };
      }
      if (url.startsWith("/api/v1/security-alerts")) {
        return { items: SAMPLE_ALERTS, total: SAMPLE_ALERTS.length, page: 1, per_page: 100 };
      }
      if (url.startsWith("/api/v1/repositories")) {
        return {
          items: [
            { id: "repo-1", full_name: "acme-org/very-long-service-repository-name-alpha", archived: false },
            { id: "repo-2", full_name: "personal-user/web-console", archived: false },
          ],
        };
      }
      if (url.startsWith("/api/v1/installations")) {
        return {
          items: [
            { id: "inst-1", account_login: "acme-org", account_type: "Organization" },
            { id: "inst-2", account_login: "personal-user", account_type: "User" },
          ],
        };
      }
      return { items: [] };
    });
  });

  afterEach(() => {
    vi.clearAllMocks();
  });

  it("渲染总览指标并支持点击严重/高危指标联动筛选列表", async () => {
    renderWithQuery(<SecurityPage />);

    await waitFor(() => {
      expect(screen.getByText("openssl >= 3.0.0 remote code execution vulnerability")).toBeTruthy();
    });

    // 默认 state=open 展示 3 条待修复告警
    expect(screen.getByText("go/sql-injection")).toBeTruthy();
    expect(screen.getByText("github_personal_access_token")).toBeTruthy();

    // 点击「严重 / 高危」总览指标卡片，列表应严格只剩 2 条
    const criticalHighCard = screen.getByText("严重 / 高危").closest("[role='button']") as HTMLElement;
    fireEvent.click(criticalHighCard);

    await waitFor(() => {
      expect(screen.queryByText("github_personal_access_token")).toBeNull();
    });
    expect(screen.getByText("openssl >= 3.0.0 remote code execution vulnerability")).toBeTruthy();
    expect(screen.getByText("go/sql-injection")).toBeTruthy();
  });

  it("首批没有匹配结果时仍可按需加载后续告警", async () => {
    const defaultRequest = mockApiRequest.getMockImplementation()!;
    let nextPageAttempts = 0;
    mockApiRequest.mockImplementation(async (url: string, ...args) => {
      if (!url.startsWith("/api/v1/security-alerts")) return defaultRequest(url, ...args);

      const params = new URL(url, "http://localhost").searchParams;
      const page = Number(params.get("page"));
      const perPage = Number(params.get("per_page"));
      if (page === 1) {
        return {
          items: Array.from({ length: perPage }, (_, index) => ({
            ...SAMPLE_ALERTS[0],
            id: `fixed-${index}`,
            state: "fixed",
          })),
          page,
          per_page: perPage,
          total: perPage + 1,
        };
      }
      if (++nextPageAttempts === 1) throw new Error("下一页暂时不可用");
      return { items: [SAMPLE_ALERTS[0]], page, per_page: perPage, total: perPage + 1 };
    });
    renderWithQuery(<SecurityPage />);

    const loadMore = await screen.findByRole("button", { name: "加载更多" });
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(mockApiRequest.mock.calls.filter(([url]) => url.startsWith("/api/v1/security-alerts"))).toHaveLength(1);
    fireEvent.click(loadMore);
    fireEvent.click(await screen.findByRole("button", { name: "加载失败，点击重试" }));

    expect(await screen.findByText("openssl >= 3.0.0 remote code execution vulnerability")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "加载更多" })).toBeNull();
  });

  it("支持展开行与打开详情抽屉，无后端数据时显示「无数据」", async () => {
    renderWithQuery(<SecurityPage />);

    await waitFor(() => {
      expect(screen.getByText("openssl >= 3.0.0 remote code execution vulnerability")).toBeTruthy();
    });

    // 展开第一行
    const expandBtns = screen.getAllByRole("button", { name: "展开告警详情" });
    fireEvent.click(expandBtns[0]!);
    expect(screen.getByText("查看完整详情")).toBeTruthy();

    // 打开详情抽屉
    fireEvent.click(screen.getByText("查看完整详情"));
    const dialog = await screen.findByRole("dialog", { name: /安全告警 #101 详情/ });
    expect(within(dialog).getByText("受影响范围与规则")).toBeTruthy();
    expect(within(dialog).getAllByText("无数据").length).toBeGreaterThan(0);
  });
});
