import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";

const { request } = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock("../../lib/api/client", () => ({ apiRequest: request }));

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
