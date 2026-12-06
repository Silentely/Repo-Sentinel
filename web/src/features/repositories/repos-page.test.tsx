import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ReposPage } from "./repos-page";

vi.mock("@tanstack/react-router", () => ({
  Link: ({
    to,
    children,
    className,
    title,
  }: {
    to: string;
    children: ReactNode;
    className?: string;
    title?: string;
  }) => (
    <a href={to} className={className} title={title}>
      {children}
    </a>
  ),
}));

const apiRequestMock = vi.fn();
vi.mock("../../lib/api/client", () => ({
  apiRequest: (...args: unknown[]) => apiRequestMock(...args),
}));

const sampleRepos = [
  {
    id: "repo-1",
    type: "github_installation",
    sync_status: "active",
    installation_id: "101",
    full_name: "acme/web-platform",
    owner: "acme",
    name: "web-platform",
    is_private: true,
    is_archived: false,
    monitor_enabled: true,
    issues_enabled: true,
    pr_enabled: true,
    actions_enabled: true,
    alerts_enabled: false,
    stars_enabled: true,
    watches_enabled: false,
    html_url: "https://github.com/acme/web-platform",
    default_branch: "main",
    last_synced_at: "2026-12-06T08:00:00Z",
    updated_at: "2026-12-06T08:00:00Z",
  },
  {
    id: "repo-2",
    type: "external_public",
    sync_status: "baseline_sync",
    full_name: "open-org/very-long-repository-name-for-layout-check",
    owner: "open-org",
    name: "very-long-repository-name-for-layout-check",
    is_private: false,
    is_archived: false,
    monitor_enabled: false,
    issues_enabled: true,
    pr_enabled: false,
    actions_enabled: false,
    alerts_enabled: false,
    stars_enabled: false,
    watches_enabled: false,
    html_url: "https://github.com/open-org/very-long-repository-name-for-layout-check",
    default_branch: "master",
    updated_at: "2026-12-05T08:00:00Z",
  },
  {
    id: "repo-3",
    type: "github_installation",
    sync_status: "active",
    installation_id: "101",
    full_name: "acme/archived-legacy",
    owner: "acme",
    name: "archived-legacy",
    is_private: false,
    is_archived: true,
    monitor_enabled: false,
    issues_enabled: false,
    pr_enabled: false,
    actions_enabled: false,
    alerts_enabled: false,
    stars_enabled: false,
    watches_enabled: false,
    html_url: "https://github.com/acme/archived-legacy",
    default_branch: "main",
    updated_at: "2026-12-04T08:00:00Z",
  },
];

const sampleInstallations = [
  {
    installation_id: 101,
    account_id: 5001,
    account_login: "acme",
    account_type: "Organization",
    suspended: "",
    monitor_enabled: true,
    fork_sync_enabled: true,
    avatar_url: "",
    authorized: true,
    authorization_status: "authorized",
    discovered_forks: 2,
    current_authorization: true,
  },
];

function renderPage() {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  return render(
    <QueryClientProvider client={client}>
      <ReposPage />
    </QueryClientProvider>,
  );
}

describe("ReposPage", () => {
  beforeEach(() => {
    localStorage.clear();
    apiRequestMock.mockReset();
    apiRequestMock.mockImplementation(async (path: string) => {
      if (path.startsWith("/api/v1/repositories") && !path.includes("/settings")) {
        return { items: sampleRepos, page: 1, per_page: 200, total: sampleRepos.length };
      }
      if (path === "/api/v1/system/settings") {
        return {
          "feature.issues": true,
          "feature.pull_requests": true,
          "feature.actions": true,
          "feature.security_alerts": true,
          "feature.stars": true,
          "feature.watches": true,
          "ai.enabled": true,
          "ai.pr_review.enabled": true,
        };
      }
      if (path === "/api/v1/github/installations") {
        return { items: sampleInstallations };
      }
      if (path === "/api/v1/github/installations/101/capabilities") {
        return {
          installation_id: 101,
          account_id: 5001,
          account_login: "acme",
          account_type: "Organization",
          monitor_enabled: true,
          fork_sync_enabled: true,
          items: [
            { module: "issues", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
            { module: "pull_requests", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
            { module: "actions", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
            { module: "security", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
            { module: "fork_sync", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
            { module: "ai_review", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
          ],
        };
      }
      return {};
    });
  });

  afterEach(() => {
    cleanup();
  });

  it("renders table view, switches to card view, and persists preference", async () => {
    renderPage();

    expect(await screen.findByText("acme/web-platform")).toBeTruthy();
    expect(screen.getByRole("table")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: /卡片/ }));
    expect(screen.getByLabelText("仓库卡片列表")).toBeTruthy();
    expect(localStorage.getItem("reposentinel-repos-view")).toBe("cards");
  });

  it("expands row to show module drill-down links", async () => {
    renderPage();

    expect(await screen.findByText("acme/web-platform")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "展开 acme/web-platform 详情" }));

    expect(screen.getByLabelText("关联模块下钻")).toBeTruthy();
    expect(screen.getByRole("link", { name: /Issues/ })).toBeTruthy();
    expect(screen.getByRole("link", { name: /Pull Requests/ })).toBeTruthy();
    expect(screen.getByRole("link", { name: /Actions/ })).toBeTruthy();
    expect(screen.getByRole("link", { name: /安全告警/ })).toBeTruthy();
    expect(screen.getByRole("link", { name: /Fork Sync/ })).toBeTruthy();
  });

  it("preserves user input when drawer save fails and closes on success", async () => {
    let shouldFail = true;
    apiRequestMock.mockImplementation(async (path: string, init?: RequestInit) => {
      if (path === "/api/v1/repositories/repo-1/settings" && init?.method === "PATCH") {
        if (shouldFail) {
          throw new Error("保存冲突");
        }
        return { ...sampleRepos[0], alerts_enabled: true };
      }
      if (path.startsWith("/api/v1/repositories")) {
        return { items: sampleRepos, page: 1, per_page: 200, total: sampleRepos.length };
      }
      if (path === "/api/v1/system/settings") {
        return { "feature.security_alerts": true };
      }
      if (path === "/api/v1/github/installations") {
        return { items: sampleInstallations };
      }
      if (path === "/api/v1/github/installations/101/capabilities") {
        return { installation_id: 101, items: [] };
      }
      return {};
    });

    renderPage();
    expect(await screen.findByText("acme/web-platform")).toBeTruthy();

    const configButtons = screen.getAllByRole("button", { name: /配置/ });
    fireEvent.click(configButtons[0]!);

    const dialog = await screen.findByRole("dialog", { name: "仓库配置 · acme/web-platform" });
    expect(dialog).toBeTruthy();

    const alertsCheckbox = screen.getByLabelText(/安全告警/) as HTMLInputElement;
    expect(alertsCheckbox.checked).toBe(false);
    fireEvent.click(alertsCheckbox);
    expect(alertsCheckbox.checked).toBe(true);

    // 第一次保存失败：抽屉保持打开，勾选状态保留
    fireEvent.click(screen.getByRole("button", { name: "保存配置" }));
    expect(await screen.findByText("保存配置失败")).toBeTruthy();
    expect((screen.getByLabelText(/安全告警/) as HTMLInputElement).checked).toBe(true);

    // 第二次保存成功：抽屉关闭
    shouldFail = false;
    fireEvent.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
  });

  it("matches disabled_or_archived metric count with filtered rows on click", async () => {
    renderPage();

    expect(await screen.findByText("acme/web-platform")).toBeTruthy();

    // 指标「已停用 / 归档」应计入 repo-2 (disabled) + repo-3 (archived) = 2
    const metricButton = screen.getByRole("button", { name: /已停用 \/ 归档/ });
    expect(metricButton.textContent).toContain("2");

    fireEvent.click(metricButton);

    // 点击后列表应展示这两条仓库，且不包含正常监控的 repo-1
    expect(screen.getByText("open-org/very-long-repository-name-for-layout-check")).toBeTruthy();
    expect(screen.getByText("acme/archived-legacy")).toBeTruthy();
    expect(screen.queryByText("acme/web-platform")).toBeNull();

    // 独立 archived 筛选仍可单独筛选出已归档仓库
    const statusSelect = screen.getByLabelText("状态筛选") as HTMLSelectElement;
    expect(statusSelect.value).toBe("disabled_or_archived");
    fireEvent.change(statusSelect, { target: { value: "archived" } });
    expect(screen.getByText("acme/archived-legacy")).toBeTruthy();
    expect(screen.queryByText("open-org/very-long-repository-name-for-layout-check")).toBeNull();
  });
});
