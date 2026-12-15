import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";

afterEach(() => {
  window.history.replaceState(null, "", "/");
});

const { request } = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock("../../lib/api/client", () => ({ apiRequest: request }));
vi.mock("@tanstack/react-router", () => ({
  Link: ({ to, children, ...props }: { to: string; children: React.ReactNode }) => <a href={to} {...props}>{children}</a>,
}));

import { ForkSyncPage } from "./fork-sync-page";

it("submits a dry run for a selected repository and shows the persisted failure", async () => {
  request.mockImplementation(async (path: string, init?: RequestInit) => {
    if (path.endsWith("/settings")) return { enabled: false };
    if (path.includes("/repositories")) return { items: [{ github_repo_id: 42, full_name: "team/widget", authorized: true, status: "behind", strategy: "monitor" }], total: 1, page: 1, page_size: 20 };
    if (path.endsWith("/runs") && init?.method === "POST") return { id: "run-1" };
    if (path.endsWith("/runs/run-1")) return { id: "run-1", status: "failed", items: [{id: "item-1", github_repo_id: 42, repository: "team/widget", status: "failed", error_code: "parent_unavailable", error_message: "无法读取上游"}] };
    return { items: [], total: 0, page: 1, page_size: 20 };
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><ForkSyncPage /></QueryClientProvider>);
  fireEvent.click(screen.getByRole("button", { name: "Fork 仓库" }));
  fireEvent.click(await screen.findByRole("checkbox", { name: "选择 team/widget" }));
  fireEvent.click(screen.getByRole("button", { name: "预演所选" }));
  await waitFor(() => expect(request).toHaveBeenCalledWith("/api/v1/fork-sync/runs", expect.objectContaining({ method: "POST", body: JSON.stringify({ mode: "dry_run", repository_ids: [42] }) })));
  expect(await screen.findByText("无法读取上游")).toBeInTheDocument();
});

it.each([{ total: 4, processed: 4, failed: 1, label: "75%" }, { total: 0, processed: 0, failed: 0, label: "—" }])(
  "uses eligible items to calculate the latest sync batch success rate ($label)",
  async ({ total, processed, failed, label }) => {
    const finished = "2026-12-05T00:00:00Z";
    request.mockImplementation(async (path: string) => {
      if (path.endsWith("/settings")) return { enabled: false };
      if (path.endsWith("/overview")) return {
        disabled: 2,
        latest_finished_sync: { id: "sync", mode: "sync", finished_at: finished, total, processed, succeeded: total === 0 ? 0 : 3, failed, skipped: 0, cancelled: 0, disabled: 2 },
      };
      return { items: [
        { id: "check", mode: "check", finished_at: finished, total: 1, processed: 1 },
        { id: "active", mode: "sync", status: "running", total: 1, processed: 0 },
      ] };
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><ForkSyncPage /></QueryClientProvider>);
    const metric = await screen.findByText("批次成功率");
    await waitFor(() => expect(metric.nextElementSibling).toHaveTextContent(label));
  },
);

it("refreshes the overview when polling finds a run already finished", async () => {
  let finished = false;
  request.mockImplementation(async (path: string) => {
    if (path.endsWith("/settings")) return { enabled: true };
    if (path.endsWith("/overview")) return { total: finished ? 7 : 2 };
    if (path.includes("/runs")) {
      return { items: finished ? [{ id: "fast", mode: "sync", status: "success", finished_at: "2026-12-05T00:00:00Z" }] : [] };
    }
    return {};
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><ForkSyncPage /></QueryClientProvider>);
  const metric = await screen.findByText("启用的 Fork");
  await waitFor(() => expect(metric.nextElementSibling).toHaveTextContent("2"));
  await waitFor(() => expect(client.getQueryData(["fork-sync", "runs", 1])).toEqual({ items: [] }));
  finished = true;
  await client.refetchQueries({ queryKey: ["fork-sync", "runs", 1], exact: true });
  await waitFor(() => expect(metric.nextElementSibling).toHaveTextContent("7"));
});

it("defaults to enabled repositories, opens policy drawer, and allows manual branch mapping input", async () => {
  request.mockImplementation(async (path: string, init?: RequestInit) => {
    if (path.endsWith("/settings")) return { enabled: false };
    if (path.endsWith("/installations")) {
      return { items: [{ installation_id: 99, account_login: "acme-org", account_type: "Organization", fork_sync_enabled: false }] };
    }
    if (path.includes("/repositories/42/mappings")) {
      if (init?.method === "PUT") return { revision: "rev-2", mappings: [{ id: "m-1", source_branch: "release/v2", target_branch: "main", enabled: true }] };
      return { revision: "rev-1", mappings: [] };
    }
    if (path.includes("/repositories")) {
      return {
        items: [{ github_repo_id: 42, installation_id: 1, full_name: "team/widget", default_branch: "main", parent_full_name: "upstream/widget", parent_default_branch: "main", authorized: true, status: "behind", strategy: "monitor" }],
        total: 1,
        page: 1,
        page_size: 20,
      };
    }
    return { items: [], total: 0, page: 1, page_size: 20 };
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><ForkSyncPage /></QueryClientProvider>);
  fireEvent.click(screen.getByRole("button", { name: "Fork 仓库" }));

  // Default filter requests status=enabled
  await waitFor(() => expect(request).toHaveBeenCalledWith(expect.stringContaining("status=enabled"), expect.anything()));

  // Open policy drawer
  fireEvent.click(await screen.findByRole("button", { name: "策略" }));
  const dialog = await screen.findByRole("dialog", { name: "仓库策略 · team/widget" });
  expect(dialog).toBeInTheDocument();

  // Switch to custom branch mapping and manually type branch names
  fireEvent.change(await screen.findByLabelText("同步分支模式"), { target: { value: "custom" } });
  fireEvent.click(screen.getByRole("button", { name: "添加映射" }));
  fireEvent.change(screen.getByLabelText("上游源分支"), { target: { value: "release/v2" } });
  fireEvent.change(screen.getByLabelText("Fork 目标分支"), { target: { value: "main" } });
  fireEvent.click(screen.getByRole("button", { name: "保存分支配置" }));

  await waitFor(() =>
    expect(request).toHaveBeenCalledWith(
      "/api/v1/fork-sync/repositories/42/mappings",
      expect.objectContaining({
        method: "PUT",
        body: JSON.stringify({
          mappings: [{ source_branch: "release/v2", target_branch: "main", enabled: true }],
          revision: "rev-1",
        }),
      }),
    ),
  );
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "仓库策略 · team/widget" })).not.toBeInTheDocument());
});

it("opens the exact run linked from the task center", async () => {
  window.history.replaceState({}, "", "/fork-sync?tab=history&run_id=linked-run");
  request.mockImplementation(async (path: string) => {
    if (path.endsWith("/settings")) return { enabled: false };
    if (path.endsWith("/runs/linked-run")) {
      return {
        id: "linked-run",
        status: "failed",
        items: [{ id: "item-1", github_repo_id: 42, repository: "team/widget", status: "failed", error_message: "该批次的失败详情" }],
      };
    }
    return { items: [], total: 0, page: 1, page_size: 20 };
  });
  try {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><ForkSyncPage /></QueryClientProvider>);
    expect(await screen.findByText("该批次的失败详情")).toBeInTheDocument();
  } finally {
    window.history.replaceState({}, "", "/");
  }
});
