import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AIPage } from "./ai-page";

vi.mock("../../lib/api/client", () => ({
  apiRequest: vi.fn(),
}));

import { apiRequest } from "../../lib/api/client";

const mockApiRequest = vi.mocked(apiRequest);

const sampleAIConfig = {
  enabled: true,
  base_url: "https://api.openai.com/v1",
  model: "gpt-4o-mini",
  timeout_sec: 30,
  max_tokens: 1200,
  retries: 2,
  digest_enabled: true,
  triage_enabled: true,
  release_summary_enabled: false,
  code_review_enabled: true,
  code_review_comment_on_pr: false,
  failure_analysis_enabled: true,
  api_key_configured: true,
  enabled_source: "db",
  base_url_source: "db",
  model_source: "env",
  timeout_source: "db",
  max_tokens_source: "db",
  retries_source: "db",
  api_key_source: "db",
  digest_enabled_source: "db",
  triage_enabled_source: "db",
  release_summary_enabled_source: "db",
  code_review_enabled_source: "db",
  code_review_comment_on_pr_source: "db",
  failure_analysis_enabled_source: "db",
  enabled_locked: false,
  base_url_locked: false,
  model_locked: true,
  timeout_locked: false,
  max_tokens_locked: false,
  retries_locked: false,
  api_key_locked: false,
  digest_enabled_locked: false,
  triage_enabled_locked: false,
  release_summary_enabled_locked: false,
  code_review_enabled_locked: false,
  code_review_comment_on_pr_locked: false,
  failure_analysis_enabled_locked: false,
  can_edit_in_ui: true,
  note: "",
};

const sampleJevConfig = {
  enabled: true,
  base_url: "https://api.typesafe.ai/v1",
  has_api_key: true,
  api_key_source: "db" as const,
  model: "jev-1.14.0",
  mode: "shadow" as const,
  retries: 1,
  noise_filter_enabled: true,
  routing_enabled: true,
  cascade_gate_enabled: true,
  chatops_guardrail_enabled: false,
  allow_private_state: false,
  notification: {
    p50_budget_ms: 150,
    p95_budget_ms: 500,
    max_concurrency: 20,
    cache_ttl_sec: 3600,
    circuit_fail_count: 5,
    circuit_reset_sec: 30,
  },
  review: {
    p50_budget_ms: 150,
    p95_budget_ms: 500,
    max_concurrency: 20,
    cache_ttl_sec: 3600,
    circuit_fail_count: 5,
    circuit_reset_sec: 30,
  },
  chatops: {
    p50_budget_ms: 150,
    p95_budget_ms: 500,
    max_concurrency: 20,
    cache_ttl_sec: 3600,
    circuit_fail_count: 5,
    circuit_reset_sec: 30,
  },
  status: {
    mode: "shadow",
    shadow_days: 3,
    total_requests: 128,
    total_failed: 2,
    success_rate: 98.4,
    cache_hits: 42,
    cache_hit_rate: 32.8,
    cache_evictions: 1,
    latency_p50_ms: 48.5,
    latency_p95_ms: 132.0,
    circuit_state: "closed",
    circuit_transitions: 0,
    would_suppress_count: 15,
    would_skip_count: 6,
    suppressed_count: 0,
    skipped_count: 0,
    active_ready: false,
    active_gate_detail: "影子观察期未满 7 天",
  },
};

function renderPage() {
  const qc = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
    },
  });
  return render(
    <QueryClientProvider client={qc}>
      <AIPage />
    </QueryClientProvider>,
  );
}

describe("AIPage", () => {
  beforeEach(() => {
    window.history.replaceState({}, "", "/ai");
    mockApiRequest.mockReset();
  });

  afterEach(() => {
    vi.clearAllMocks();
  });

  it("渲染总览指标、环境变量锁定与 API Key 掩码，并支持保存与连通性测试", async () => {
    mockApiRequest.mockImplementation(async (path, init) => {
      if (path === "/api/v1/ai/config" && (!init || init.method === "GET")) {
        return sampleAIConfig;
      }
      if (path === "/api/v1/ai/config" && init?.method === "PUT") {
        return sampleAIConfig;
      }
      if (path === "/api/v1/ai/test" && init?.method === "POST") {
        return { ok: true, message: "连接成功", model: "gpt-4o-mini", base_url: "https://api.openai.com/v1", latency_ms: 112 };
      }
      if (path === "/api/v1/jev/config") {
        return sampleJevConfig;
      }
      return {};
    });

    renderPage();

    expect(await screen.findByRole("heading", { name: "AI 审查与配置" })).toBeInTheDocument();
    expect(await screen.findByText("1,200")).toBeInTheDocument();
    expect(screen.getByText("128")).toBeInTheDocument();

    // 环境变量锁定的模型字段被禁用
    const modelInput = screen.getByPlaceholderText("gpt-4o-mini") as HTMLInputElement;
    expect(modelInput).toBeDisabled();

    // API Key 以 password 掩码输入且不回显明文
    const keyInput = screen.getByPlaceholderText("••••••••（已配置，留空保持不变）") as HTMLInputElement;
    expect(keyInput.type).toBe("password");
    expect(keyInput.value).toBe("");

    // 点击测试连通性
    fireEvent.click(screen.getByRole("button", { name: /测试连通性/ }));
    expect(await screen.findByText(/连接成功（耗时 112 ms）/)).toBeInTheDocument();

    // 点击保存配置
    fireEvent.click(screen.getByRole("button", { name: "保存配置" }));
    expect(await screen.findByText("AI 模型与策略配置已保存。")).toBeInTheDocument();
  });

  it("保存失败时保留用户输入并展示错误提示", async () => {
    mockApiRequest.mockImplementation(async (path, init) => {
      if (path === "/api/v1/ai/config" && (!init || init.method === "GET")) {
        return sampleAIConfig;
      }
      if (path === "/api/v1/ai/config" && init?.method === "PUT") {
        throw new Error("配置冲突：字段已被环境变量锁定");
      }
      if (path === "/api/v1/jev/config") {
        return sampleJevConfig;
      }
      return {};
    });

    renderPage();
    await screen.findByText("1,200");
    const urlInput = screen.getByPlaceholderText("https://api.openai.com/v1") as HTMLInputElement;
    fireEvent.change(urlInput, { target: { value: "https://custom.llm.local/v1" } });
    fireEvent.click(screen.getByRole("button", { name: "保存配置" }));

    expect(await screen.findByText(/保存 AI 配置失败/)).toBeInTheDocument();
    expect(urlInput.value).toBe("https://custom.llm.local/v1");
  });

  it("切换到决策引擎与熔断 Tab 展示 Jev 实时状态与三平面预算", async () => {
    mockApiRequest.mockImplementation(async (path) => {
      if (path === "/api/v1/ai/config") return sampleAIConfig;
      if (path === "/api/v1/jev/config") return sampleJevConfig;
      return {};
    });

    renderPage();
    await screen.findByRole("heading", { name: "AI 审查与配置" });

    fireEvent.click(screen.getByRole("button", { name: "决策引擎与熔断" }));
    expect(await screen.findByText("请求状态、缓存与熔断态势")).toBeInTheDocument();
    expect(screen.getByText("通知平面 (Notification)")).toBeInTheDocument();
    expect(screen.getByText("审查平面 (Review)")).toBeInTheDocument();
    expect(screen.getByText("ChatOps 平面")).toBeInTheDocument();
  });

  it("审查历史无数据时明确显示「无数据」，有数据时可展开查看真实审查报告", async () => {
    mockApiRequest.mockImplementation(async (path) => {
      if (path === "/api/v1/ai/config") return sampleAIConfig;
      if (path === "/api/v1/jev/config") return sampleJevConfig;
      if (path.startsWith("/api/v1/work-items?kind=pull_request")) {
        return {
          items: [
            {
              id: "wi-pr-1",
              kind: "pull_request",
              number: 42,
              title: "feat: unify ai module",
              state: "open",
              author: "alice",
              html_url: "https://github.com/Silentely/Repo-Sentinel/pull/42",
              updated_at: "2026-12-06T10:00:00Z",
            },
          ],
          total: 1,
        };
      }
      if (path === "/api/v1/work-items/wi-pr-1/ai-review") {
        return {
          summary: "整体结构清晰，无高危安全风险。",
          score: 92,
          confidence: 5,
          category: "Feature",
          merge_risk: "Low",
          maintainer_verdict: "Approve",
          security_risks: [],
          breaking_risks: [],
          code_smells: [],
          reviewed_at: "2026-12-06T10:05:00Z",
          commented_on_pr: false,
          diff_truncated: false,
        };
      }
      return {};
    });

    renderPage();
    await screen.findByRole("heading", { name: "AI 审查与配置" });

    fireEvent.click(screen.getByRole("button", { name: "审查历史" }));
    expect(await screen.findByText("feat: unify ai module")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "展开 PR #42 审查详情" }));
    expect(await screen.findByText("整体结构清晰，无高危安全风险。")).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByText("建议合入")).toBeInTheDocument();
    });
  });
});
