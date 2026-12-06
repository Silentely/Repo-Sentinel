import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { OutboxPage } from "./outbox-page";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children, to, ...props }: { children: ReactNode; to: string }) => (
    <a href={to} {...props}>
      {children}
    </a>
  ),
}));

const apiRequestMock = vi.fn();
vi.mock("../../lib/api/client", () => ({
  apiRequest: (...args: unknown[]) => apiRequestMock(...args),
}));

const OUTBOX_FIXTURE = {
  items: [
    {
      id: "ob-dead-1",
      channel_id: "ch-1",
      channel_type: "telegram",
      status: "dead",
      title: "高危安全告警：依赖漏洞",
      body_text: "<b>Alert</b> token=supersecret123",
      attempt_count: 5,
      last_error_code: "HTTP_502",
      created_at: new Date().toISOString(),
      updated_at: new Date().toISOString(),
    },
    {
      id: "ob-sent-2",
      channel_id: "ch-2",
      channel_type: "slack",
      status: "sent",
      title: "PR #42 已合并",
      body_text: "Merged by alice",
      attempt_count: 1,
      created_at: new Date().toISOString(),
      updated_at: new Date().toISOString(),
    },
  ],
  total: 2,
  page: 1,
  per_page: 20,
};

function renderPage() {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={qc}>
      <OutboxPage />
    </QueryClientProvider>,
  );
}

describe("OutboxPage (notifications module)", () => {
  beforeEach(() => {
    apiRequestMock.mockReset();
    window.history.replaceState(null, "", "/notifications/outbox");
    apiRequestMock.mockImplementation((path: string) => {
      if (path.includes("per_page=1") && path.includes("status=dead")) {
        return Promise.resolve({ items: [], total: 1, page: 1, per_page: 1 });
      }
      if (path.includes("/notifications/outbox") && !path.includes("/retry")) {
        return Promise.resolve(OUTBOX_FIXTURE);
      }
      if (path.includes("/retry-dead")) {
        return Promise.resolve({ retried: 1 });
      }
      return Promise.resolve({});
    });
  });

  it("支持行展开查看脱敏正文、打开详情抽屉与单条死信重试", async () => {
    renderPage();

    await screen.findByText("高危安全告警：依赖漏洞");

    // 展开行摘要并验证 token 已脱敏
    const expandButtons = screen.getAllByRole("button", { name: "摘要" });
    fireEvent.click(expandButtons[0]!);
    expect(await screen.findByText(/token=\*\*\*/)).toBeInTheDocument();
    expect(screen.queryByText(/supersecret123/)).not.toBeInTheDocument();

    // 打开详情抽屉
    const detailButtons = screen.getAllByRole("button", { name: /查看投递详情/ });
    fireEvent.click(detailButtons[0]!);
    expect(screen.getByRole("dialog", { name: "投递详情" })).toBeInTheDocument();

    // 点击重试
    fireEvent.click(screen.getByRole("button", { name: "立即重试此投递" }));
    await waitFor(() => {
      expect(apiRequestMock).toHaveBeenCalledWith(
        "/api/v1/notifications/outbox/ob-dead-1/retry",
        expect.objectContaining({ method: "POST" }),
      );
    });
  });

  it("支持状态与渠道筛选", async () => {
    renderPage();
    await screen.findByText("高危安全告警：依赖漏洞");

    fireEvent.click(screen.getByRole("button", { name: "投递失败" }));
    await waitFor(() => {
      expect(apiRequestMock).toHaveBeenCalledWith(
        expect.stringContaining("status=dead"),
        expect.anything(),
      );
    });
  });
});
