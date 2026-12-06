import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const fixtures = vi.hoisted(() => ({
  scopeCalls: [] as Array<{ path: string; body: unknown }>,
  capCalls: [] as Array<{ path: string; body: unknown }>,
  apiRequest: vi.fn(async (path: string, init?: RequestInit): Promise<unknown> => {
    if (path.startsWith("/api/v1/system/version")) {
      return { version: "0.6.1", commit: "abc", build_time: "2026-09-01T00:00:00Z" };
    }
    if (path.startsWith("/api/v1/github/config")) {
      return {
        app_id: 123456,
        client_id: "Iv1.test",
        public_base_url: "https://monitor.example.com",
        private_key_path: "",
        webhook_url: "https://monitor.example.com/api/v1/webhooks/github",
        app_id_configured: true,
        client_id_configured: true,
        private_key_configured: true,
        webhook_secret_configured: true,
        app_id_locked: false,
        client_id_locked: false,
        public_base_url_locked: false,
        private_key_locked: false,
        webhook_secret_locked: false,
      };
    }
    if (path === "/api/v1/github/installations") {
      return {
        items: [
          {
            id: "inst-1",
            installation_id: 101,
            account_id: 1001,
            account_login: "alice-dev",
            account_type: "User",
            suspended: "false",
            monitor_enabled: true,
            fork_sync_enabled: true,
            avatar_url: "https://avatars.githubusercontent.com/u/1001?v=4",
            authorized: true,
            authorization_status: "active",
            discovered_forks: 2,
            repository_count: 5,
            current_authorization: true,
          },
          {
            id: "inst-2",
            installation_id: 202,
            account_id: 2002,
            account_login: "acme-corp-very-long-organization-name",
            account_type: "Organization",
            suspended: "false",
            monitor_enabled: false,
            fork_sync_enabled: true,
            avatar_url: "https://avatars.githubusercontent.com/u/2002?v=4",
            authorized: true,
            authorization_status: "active",
            discovered_forks: 4,
            repository_count: 12,
            current_authorization: true,
          },
          {
            id: "inst-3",
            installation_id: 303,
            account_id: 3003,
            account_login: "revoked-org",
            account_type: "Organization",
            suspended: "false",
            monitor_enabled: false,
            fork_sync_enabled: false,
            avatar_url: "",
            authorized: false,
            authorization_status: "unavailable",
            discovered_forks: 0,
            repository_count: 3,
            current_authorization: false,
          },
        ],
      };
    }
    if (path.endsWith("/scope") && init?.method === "PUT") {
      const body = init.body ? JSON.parse(String(init.body)) : {};
      fixtures.scopeCalls.push({ path, body });
      return undefined;
    }
    if (path.endsWith("/capabilities") && init?.method === "PUT") {
      const body = init.body ? JSON.parse(String(init.body)) : {};
      fixtures.capCalls.push({ path, body });
      return {
        installation_id: 101,
        account_id: 1001,
        account_login: "alice-dev",
        account_type: "User",
        monitor_enabled: true,
        fork_sync_enabled: true,
        items: [
          { module: "issues", enabled: false, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
          { module: "pull_requests", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
          { module: "actions", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
          { module: "security", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
          { module: "fork_sync", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
          { module: "ai_review", enabled: true, auto_enabled: true, manual_read_enabled: true, write_enabled: false },
        ],
      };
    }
    if (path.endsWith("/capabilities")) {
      const id = Number(path.split("/")[5]);
      return {
        installation_id: id,
        account_id: id * 10,
        account_login: id === 101 ? "alice-dev" : "acme-corp-very-long-organization-name",
        account_type: id === 101 ? "User" : "Organization",
        monitor_enabled: id === 101,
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
  }),
}));

vi.mock("../../lib/api/client", () => ({
  apiRequest: fixtures.apiRequest,
}));

import { GitHubAppPage } from "./github-app-page";

function renderPage() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <GitHubAppPage />
    </QueryClientProvider>,
  );
}

describe("GitHubAppPage", () => {
  beforeEach(() => {
    fixtures.scopeCalls = [];
    fixtures.capCalls = [];
    window.localStorage.clear();
  });

  afterEach(() => {
    vi.clearAllMocks();
  });

  it("渲染账户列表、筛选与视图切换并持久化", async () => {
    renderPage();
    expect(await screen.findByText("alice-dev")).toBeTruthy();
    expect(screen.getByText("acme-corp-very-long-organization-name")).toBeTruthy();
    expect(screen.getByText("revoked-org")).toBeTruthy();

    // 按组织筛选
    fireEvent.change(screen.getByLabelText("账户类型筛选"), { target: { value: "organization" } });
    expect(screen.queryByText("alice-dev")).toBeNull();
    expect(screen.getByText("acme-corp-very-long-organization-name")).toBeTruthy();

    // 切换为卡片视图并持久化
    fireEvent.click(screen.getByRole("button", { name: "卡片" }));
    expect(window.localStorage.getItem("rs:github-app:view")).toBe("cards");
    expect(screen.getAllByText("配置能力矩阵").length).toBeGreaterThan(0);
  });

  it("支持上层作用域启停与能力矩阵抽屉编辑", async () => {
    renderPage();
    expect(await screen.findByText("alice-dev")).toBeTruthy();

    // 打开 alice-dev 的能力矩阵抽屉
    const buttons = screen.getAllByRole("button", { name: "能力矩阵" });
    fireEvent.click(buttons[0]!);

    const dialog = await screen.findByRole("dialog", { name: "账户作用域与模块能力矩阵" });
    expect(within(dialog).getByText("Issues 值守")).toBeTruthy();

    // 切换 Issues 启用开关
    const issuesBlock = dialog.querySelector('[data-module="issues"]') as HTMLElement;
    const enableCheckbox = within(issuesBlock).getByLabelText("启用模块");
    fireEvent.click(enableCheckbox);

    await vi.waitFor(() => {
      expect(fixtures.capCalls).toHaveLength(1);
    });
    expect(fixtures.capCalls[0]).toEqual({
      path: "/api/v1/github/installations/101/capabilities",
      body: { module: "issues", enabled: false },
    });
  });
});
