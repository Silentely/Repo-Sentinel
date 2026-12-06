import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { NotificationsPage } from "./notifications-page";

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

const CHANNELS_FIXTURE = {
  items: [
    {
      id: "ch-1",
      channel_type: "telegram",
      name: "Telegram",
      enabled: true,
      target: "-1001234567890",
      secret_configured: true,
      event_kinds: ["issue", "pull_request"],
      digest_enabled: true,
      ignore_bots: false,
      quiet_hours_enabled: true,
      quiet_hours_start: "23:00",
      quiet_hours_end: "08:00",
      quiet_hours_tz: "Asia/Shanghai",
    },
    {
      id: "ch-2",
      channel_type: "http_webhook",
      name: "HTTP Webhook",
      enabled: false,
      target: "https://hooks.example.com/notify?token=secret123",
      secret_configured: false,
      event_kinds: null,
      digest_enabled: false,
      ignore_bots: true,
    },
  ],
};

function renderPage() {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={qc}>
      <NotificationsPage />
    </QueryClientProvider>,
  );
}

describe("NotificationsPage", () => {
  beforeEach(() => {
    apiRequestMock.mockReset();
    window.localStorage.clear();
    window.history.replaceState(null, "", "/notifications");
    apiRequestMock.mockImplementation((path: string) => {
      if (path.includes("/notifications/channels") && !path.includes("/test") && !path.includes("/toggle")) {
        return Promise.resolve(CHANNELS_FIXTURE);
      }
      if (path.includes("/notifications/outbox")) {
        return Promise.resolve({ items: [], total: 2, page: 1, per_page: 1 });
      }
      if (path.includes("/settings")) {
        return Promise.resolve({ "digest.local_time": "09:00", "admin.timezone": "Asia/Shanghai" });
      }
      if (path.includes("/jev/config")) {
        return Promise.resolve({ enabled: true, routing_enabled: true });
      }
      return Promise.resolve({});
    });
  });

  it("支持卡片与表格视图切换并持久化到 localStorage，且脱敏 URL token", async () => {
    renderPage();

    await screen.findByText("-1001234567890");
    expect(screen.getByText(/token=\*\*\*/)).toBeInTheDocument();

    const tableBtn = screen.getByRole("button", { name: /列表/ });
    fireEvent.click(tableBtn);

    expect(window.localStorage.getItem("rs.notifications.viewMode")).toBe("list");
    expect(screen.getByRole("table")).toBeInTheDocument();
  });

  it("支持打开配置抽屉、保存失败时保留用户输入并显示错误", async () => {
    apiRequestMock.mockImplementation((path: string, init?: RequestInit) => {
      if (init?.method === "PUT" && path.includes("/notifications/channels/feishu")) {
        return Promise.reject(new Error("Webhook 校验失败"));
      }
      if (path.includes("/notifications/channels")) return Promise.resolve(CHANNELS_FIXTURE);
      if (path.includes("/notifications/outbox")) return Promise.resolve({ items: [], total: 0, page: 1, per_page: 1 });
      if (path.includes("/settings")) return Promise.resolve({});
      if (path.includes("/jev/config")) return Promise.resolve({ enabled: false, routing_enabled: false });
      return Promise.resolve({});
    });

    renderPage();
    await screen.findByText("飞书 / Lark");

    // 筛选飞书并打开配置抽屉
    fireEvent.change(screen.getByLabelText("按渠道类型筛选"), { target: { value: "feishu" } });
    fireEvent.click(screen.getByRole("button", { name: "启用配置" }));

    const input = await screen.findByPlaceholderText("https://open.feishu.cn/open-apis/bot/v2/hook/...");
    fireEvent.change(input, { target: { value: "https://open.feishu.cn/open-apis/bot/v2/hook/abc" } });
    fireEvent.click(screen.getByRole("button", { name: /保存 飞书 \/ Lark/ }));

    await screen.findByText("Webhook 校验失败");
    // 抽屉保持打开且保留用户输入
    expect((input as HTMLInputElement).value).toBe("https://open.feishu.cn/open-apis/bot/v2/hook/abc");
  });

  it("支持启停渠道与测试发送", async () => {
    renderPage();
    await screen.findByText("-1001234567890");

    fireEvent.click(screen.getByRole("button", { name: "停用 Telegram" }));
    await waitFor(() => {
      expect(apiRequestMock).toHaveBeenCalledWith(
        "/api/v1/notifications/channels/telegram/toggle",
        expect.objectContaining({ method: "PATCH" }),
      );
    });

    const testButtons = screen.getAllByRole("button", { name: "测试" });
    fireEvent.click(testButtons[0]!);
    await waitFor(() => {
      expect(apiRequestMock).toHaveBeenCalledWith(
        "/api/v1/notifications/channels/telegram/test",
        expect.objectContaining({ method: "POST" }),
      );
    });
  });
});
