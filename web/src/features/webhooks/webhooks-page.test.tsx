import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ToastViewport } from "../../components/toast";
import { ApiError } from "../../lib/api/errors";
import {
  formatPayloadPreview,
  resolveSignatureStatus,
  sanitizePayloadForDisplay,
} from "./display";
import { WebhookDeliveriesPage } from "./webhooks-page";

vi.mock("../../lib/sse-client", () => ({
  subscribeDeliveryStage: () => () => {},
  useSSEConnectionState: () => "connected",
  reconnectSSE: () => {},
}));

const apiRequestMock = vi.fn();

vi.mock("../../lib/api/client", () => ({
  apiRequest: (...args: unknown[]) => apiRequestMock(...args),
}));

function renderPage(initialUrl = "/webhooks") {
  window.history.replaceState({}, "", initialUrl);
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
    },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <WebhookDeliveriesPage />
      <ToastViewport />
    </QueryClientProvider>,
  );
}

describe("Webhooks display helpers", () => {
  it("resolves signature status for verified, replayed, and invalid deliveries", () => {
    expect(resolveSignatureStatus({ delivery_id: "gh-del-1" })).toBe("verified");
    expect(resolveSignatureStatus({ delivery_id: "gh-del-1-replay-12345" })).toBe("replayed");
    expect(
      resolveSignatureStatus({ delivery_id: "gh-del-2", error_code: "invalid_hmac_signature" }),
    ).toBe("invalid");
  });

  it("redacts sensitive fields in payload preview", () => {
    const sanitized = sanitizePayloadForDisplay({
      ref: "refs/heads/main",
      access_token: "ghs_secret_token",
      nested: {
        webhook_secret: "top-secret",
        safe_field: "visible",
      },
    }) as Record<string, unknown>;

    expect(sanitized.ref).toBe("refs/heads/main");
    expect(sanitized.access_token).toBe("[REDACTED]");
    expect((sanitized.nested as Record<string, unknown>).webhook_secret).toBe("[REDACTED]");
    expect((sanitized.nested as Record<string, unknown>).safe_field).toBe("visible");

    const preview = formatPayloadPreview({ token: "abc", action: "opened" });
    expect(preview).toContain("[REDACTED]");
    expect(preview).toContain("opened");
  });
});

describe("WebhookDeliveriesPage", () => {
  beforeEach(() => {
    apiRequestMock.mockReset();
  });

  afterEach(() => {
    window.history.replaceState({}, "", "/");
  });

  it("renders deliveries, supports expanding rows, inspecting redacted payload, and replaying", async () => {
    apiRequestMock.mockImplementation(async (path: string, init?: RequestInit) => {
      if (path.startsWith("/api/v1/repositories")) {
        return {
          items: [
            {
              id: "repo-1",
              full_name: "Silentely/Repo-Sentinel",
              installation_id: "inst-1",
            },
          ],
          page: 1,
          per_page: 100,
          total: 1,
        };
      }
      if (path.startsWith("/api/v1/github/installations")) {
        return {
          items: [
            {
              id: "inst-1",
              account_login: "Silentely",
              account_type: "User",
            },
          ],
        };
      }
      if (path.endsWith("/replay") && init?.method === "POST") {
        return { status: "replayed", id: "del-2", delivery_id: "gh-del-1-replay-999" };
      }
      if (path === "/api/v1/webhook-deliveries/del-1") {
        return {
          delivery: {
            id: "del-1",
            delivery_id: "gh-del-1",
            event_type: "push",
            action: "",
            repository_full_name: "Silentely/Repo-Sentinel",
            status: "processed",
            received_at: "2026-12-06T06:00:00Z",
            processed_at: "2026-12-06T06:00:01Z",
          },
          payload_json: {
            ref: "refs/heads/main",
            access_token: "super-secret-value",
          },
        };
      }
      if (path.startsWith("/api/v1/webhook-deliveries")) {
        return {
          items: [
            {
              id: "del-1",
              delivery_id: "gh-del-1",
              event_type: "push",
              action: "",
              repository_full_name: "Silentely/Repo-Sentinel",
              status: "processed",
              received_at: "2026-12-06T06:00:00Z",
              processed_at: "2026-12-06T06:00:01Z",
            },
          ],
          page: 1,
          per_page: 20,
          total: 1,
        };
      }
      return [];
    });

    renderPage();

    expect(await screen.findByRole("heading", { name: "Webhook 投递检查与回放" })).toBeTruthy();
    expect(await screen.findByText("gh-del-1")).toBeTruthy();
    expect(screen.getAllByText("Silentely/Repo-Sentinel").length).toBeGreaterThan(0);
    expect(screen.getAllByText("验签通过").length).toBeGreaterThan(0);

    // 展开行
    fireEvent.click(screen.getByRole("button", { name: "展开详情" }));
    expect(await screen.findByText("完整 Delivery ID")).toBeTruthy();

    // 打开详情抽屉并验证脱敏
    fireEvent.click(screen.getByRole("button", { name: "检查" }));
    const drawer = await screen.findByRole("dialog", { name: "Webhook 载荷检查 (Inspector)" });
    expect(drawer).toBeTruthy();
    await waitFor(() => {
      expect(drawer.textContent).toContain("refs/heads/main");
      expect(drawer.textContent).toContain("[REDACTED]");
      expect(drawer.textContent).not.toContain("super-secret-value");
    });

    // 触发重放
    fireEvent.click(screen.getByRole("button", { name: "重放" }));
    expect(
      await screen.findByText("Webhook 已重放并重新排队处理（ID: gh-del-1-replay-999）"),
    ).toBeTruthy();
  });

  it("renders permission notice on 403 error", async () => {
    apiRequestMock.mockImplementation(async (path: string) => {
      if (path.startsWith("/api/v1/webhook-deliveries")) {
        throw new ApiError({ status: 403, errorCode: "forbidden", message: "无权访问" });
      }
      return [];
    });

    renderPage();

    expect(await screen.findByText(/无权访问 Webhook 投递记录/)).toBeTruthy();
  });

  it("renders empty state when no deliveries match", async () => {
    apiRequestMock.mockImplementation(async (path: string) => {
      if (path.startsWith("/api/v1/webhook-deliveries")) {
        return { items: [], page: 1, per_page: 20, total: 0 };
      }
      return [];
    });

    renderPage();

    expect(await screen.findByText("暂无 Webhook 投递记录")).toBeTruthy();
  });
});

it("does not display values beyond the payload preview depth limit", () => {
  let nested: Record<string, unknown> = { authorization: "test-sensitive-value" };
  for (let i = 0; i < 15; i++) nested = { deeper: nested };

  const preview = formatPayloadPreview(nested);
  expect(preview).toContain("[TRUNCATED]");
  expect(preview).not.toContain("test-sensitive-value");
});
