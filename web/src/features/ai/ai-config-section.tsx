import { useEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Lock, Plug, Save, Trash2 } from "lucide-react";

import {
  ApiErrorAlert,
  ErrorAlert,
  SemanticStatus,
  SettingsSection,
} from "../../components/module";
import { toApiError } from "../../lib/api/errors";
import { useAutoDismiss } from "../../lib/use-auto-dismiss";
import { NumberField } from "../monitor/number-field";
import {
  saveAIConfig,
  testAIConnectivity,
  type AIConfig,
  type AIConfigInput,
} from "./api";
import { AI_ENGINE_STATUS_MAP, configSourceLabel, resolveAIEngineStatus } from "./display";

interface AIFormState {
  enabled: boolean;
  baseURL: string;
  model: string;
  timeoutSec: number;
  maxTokens: number;
  retries: number;
  digest: boolean;
  triage: boolean;
  releaseSummary: boolean;
  codeReview: boolean;
  codeReviewCommentOnPR: boolean;
  failureAnalysis: boolean;
  apiKey: string;
}

function aiFormFromConfig(data: AIConfig | undefined): AIFormState {
  return {
    enabled: Boolean(data?.enabled),
    baseURL: data?.base_url || "https://api.openai.com/v1",
    model: data?.model || "gpt-4o-mini",
    timeoutSec: Number(data?.timeout_sec || 20),
    maxTokens: Number(data?.max_tokens || 800),
    retries: data?.retries ?? 1,
    digest: data?.digest_enabled !== false,
    triage: data?.triage_enabled !== false,
    releaseSummary: data?.release_summary_enabled !== false,
    codeReview: data?.code_review_enabled !== false,
    codeReviewCommentOnPR: Boolean(data?.code_review_comment_on_pr),
    failureAnalysis: data?.failure_analysis_enabled !== false,
    apiKey: "",
  };
}

function buildAIBody(form: AIFormState, cfg: AIConfig | undefined): AIConfigInput {
  const body: AIConfigInput = {};
  if (!cfg?.enabled_locked) body.enabled = form.enabled;
  if (!cfg?.base_url_locked) body.base_url = form.baseURL.trim() || undefined;
  if (!cfg?.model_locked) body.model = form.model.trim() || undefined;
  if (!cfg?.timeout_locked) body.timeout_sec = form.timeoutSec;
  if (!cfg?.max_tokens_locked) body.max_tokens = form.maxTokens;
  if (!cfg?.retries_locked) body.retries = form.retries;
  if (!cfg?.digest_enabled_locked) body.digest_enabled = form.digest;
  if (!cfg?.triage_enabled_locked) body.triage_enabled = form.triage;
  if (!cfg?.release_summary_enabled_locked) body.release_summary_enabled = form.releaseSummary;
  if (!cfg?.code_review_enabled_locked) body.code_review_enabled = form.codeReview;
  if (!cfg?.code_review_comment_on_pr_locked) {
    body.code_review_comment_on_pr = form.codeReviewCommentOnPR;
  }
  if (!cfg?.failure_analysis_enabled_locked) body.failure_analysis_enabled = form.failureAnalysis;
  if (!cfg?.api_key_locked && form.apiKey.trim()) body.api_key = form.apiKey.trim();
  return body;
}

export interface AIConfigSectionProps {
  config?: AIConfig;
  isLoading: boolean;
  isError: boolean;
  error: unknown;
}

export function AIConfigSection({ config, isLoading, isError, error }: AIConfigSectionProps) {
  const queryClient = useQueryClient();
  const [form, setForm] = useState<AIFormState>(() => aiFormFromConfig(config));
  const hydratedRef = useRef(false);
  const [message, setMessage] = useAutoDismiss();
  const [testResult, setTestResult] = useState<{
    ok: boolean;
    message: string;
    latencyMs?: number;
  } | null>(null);

  useEffect(() => {
    if (!config || hydratedRef.current) return;
    hydratedRef.current = true;
    setForm(aiFormFromConfig(config));
  }, [config]);

  const setField = <K extends keyof AIFormState>(key: K, value: AIFormState[K]) => {
    setForm((prev) => ({ ...prev, [key]: value }));
  };

  const saveMut = useMutation({
    mutationFn: (body: AIConfigInput) => saveAIConfig(body),
    onSuccess: async () => {
      setForm((prev) => ({ ...prev, apiKey: "" }));
      await queryClient.invalidateQueries({ queryKey: ["ai-config"] });
      setMessage("AI 模型与策略配置已保存。");
    },
    onError: () => {
      // 保存失败时保留用户输入，仅清空旧的成功提示
      setMessage("");
    },
  });

  const testMut = useMutation({
    mutationFn: (body: AIConfigInput) => testAIConnectivity(body),
    onSuccess: (res) =>
      setTestResult({ ok: res.ok, message: res.message, latencyMs: res.latency_ms }),
    onError: (err) => setTestResult({ ok: false, message: toApiError(err).message }),
  });

  const handleSave = () => {
    setMessage("");
    saveMut.mutate(buildAIBody(form, config));
  };

  const handleClearKey = () => {
    setMessage("");
    saveMut.mutate({ clear_api_key: true });
  };

  const handleTest = () => {
    setTestResult(null);
    testMut.mutate(buildAIBody(form, config));
  };

  const engineStatus = resolveAIEngineStatus(config);

  return (
    <div className="rs-stack">
      {isError ? <ApiErrorAlert error={error} title="无法加载 AI 模型配置" /> : null}

      <SettingsSection legend="模型与端点配置">
        <div className="ai-field-stack">
          <div className="ai-section-head">
            <p className="field-hint" style={{ margin: 0 }}>
              配置 OpenAI 兼容大模型端点、模型标识、Token 输出上限与加密存储的 API Key。环境变量（REPOSENTINEL_AI_*）设置的字段在界面中自动锁定。
            </p>
            <SemanticStatus value={engineStatus} statusMap={AI_ENGINE_STATUS_MAP} />
          </div>
          <label className="check-row">
            <input
              type="checkbox"
              checked={form.enabled}
              disabled={config?.enabled_locked || isLoading}
              onChange={(e) => setField("enabled", e.target.checked)}
            />
            <span>
              启用 AI 智能值守（{config?.api_key_configured ? "API Key 已配置" : "API Key 未配置"}）
            </span>
            {config?.enabled_locked ? (
              <span className="ai-lock-chip">
                <Lock size={12} aria-hidden="true" />
                {configSourceLabel(config.enabled_source)}
              </span>
            ) : null}
          </label>

          <div className="ai-form-grid">
            <label className="field--plain ai-form-grid__wide">
              <span className="ai-field-label">
                API Base URL
                {config?.base_url_locked ? (
                  <span className="ai-lock-chip">
                    <Lock size={11} aria-hidden="true" />
                    环境变量锁定
                  </span>
                ) : null}
              </span>
              <input
                value={form.baseURL}
                disabled={config?.base_url_locked || isLoading}
                onChange={(e) => setField("baseURL", e.target.value)}
                placeholder="https://api.openai.com/v1"
              />
            </label>

            <label className="field--plain">
              <span className="ai-field-label">
                模型名称
                {config?.model_locked ? (
                  <span className="ai-lock-chip">
                    <Lock size={11} aria-hidden="true" />
                    环境变量锁定
                  </span>
                ) : null}
              </span>
              <input
                value={form.model}
                disabled={config?.model_locked || isLoading}
                onChange={(e) => setField("model", e.target.value)}
                placeholder="gpt-4o-mini"
              />
            </label>

            <label className="field--plain">
              <span className="ai-field-label">输出 Token 上限</span>
              <NumberField
                min={100}
                max={8000}
                integer
                value={form.maxTokens}
                disabled={config?.max_tokens_locked || isLoading}
                onChange={(v) => setField("maxTokens", v)}
              />
            </label>

            <label className="field--plain">
              <span className="ai-field-label">请求超时（秒）</span>
              <NumberField
                min={1}
                max={3600}
                integer
                value={form.timeoutSec}
                disabled={config?.timeout_locked || isLoading}
                onChange={(v) => setField("timeoutSec", v)}
              />
            </label>

            <label className="field--plain">
              <span className="ai-field-label">失败重试次数</span>
              <NumberField
                min={0}
                max={5}
                integer
                value={form.retries}
                disabled={config?.retries_locked || isLoading}
                onChange={(v) => setField("retries", v)}
              />
            </label>

            <label className="field--plain ai-form-grid__wide">
              <span className="ai-field-label">
                API Key（加密存储，不回显明文；留空保持不变）
                {config?.api_key_locked ? (
                  <span className="ai-lock-chip">
                    <Lock size={11} aria-hidden="true" />
                    环境变量锁定
                  </span>
                ) : null}
              </span>
              <input
                type="password"
                autoComplete="off"
                value={form.apiKey}
                disabled={config?.api_key_locked || isLoading}
                onChange={(e) => setField("apiKey", e.target.value)}
                placeholder={config?.api_key_configured ? "••••••••（已配置，留空保持不变）" : "sk-…"}
              />
            </label>
          </div>

          <div className="ai-actions-row">
            <button
              className="primary-button primary-button--inline"
              type="button"
              disabled={saveMut.isPending || isLoading || isError}
              onClick={handleSave}
            >
              <Save size={15} aria-hidden="true" />
              {saveMut.isPending ? "保存中…" : "保存配置"}
            </button>
            <button
              className="secondary-button"
              type="button"
              disabled={testMut.isPending || isLoading || isError}
              onClick={handleTest}
            >
              <Plug size={15} aria-hidden="true" />
              {testMut.isPending ? "测试中…" : "测试连通性"}
            </button>
            {!config?.api_key_locked && config?.api_key_configured ? (
              <button
                className="quiet-button"
                type="button"
                disabled={saveMut.isPending || isError}
                onClick={handleClearKey}
              >
                <Trash2 size={14} aria-hidden="true" />
                清除 API Key
              </button>
            ) : null}
          </div>

          {message ? (
            <p className="success-banner" role="status">
              {message}
            </p>
          ) : null}
          {testResult ? (
            testResult.ok ? (
              <p className="success-banner" role="status">
                {testResult.message}
                {typeof testResult.latencyMs === "number" ? `（耗时 ${testResult.latencyMs} ms）` : ""}
              </p>
            ) : (
              <ErrorAlert title="连通性测试失败" message={testResult.message} />
            )
          ) : null}
          {saveMut.isError ? <ApiErrorAlert error={saveMut.error} title="保存 AI 配置失败" /> : null}
        </div>
      </SettingsSection>

      <SettingsSection legend="功能启停与 AI 审查策略">
        <p className="field-hint" style={{ marginTop: 0 }}>
          按业务场景独立控制 AI 能力开关。PR 自动评论属于 GitHub 写操作，需显式开启并确认 GitHub App 具备 PR 写权限。
        </p>
        <div className="ai-policy-list">
          <label className="check-row">
            <input
              type="checkbox"
              checked={form.digest}
              disabled={config?.digest_enabled_locked || isLoading}
              onChange={(e) => setField("digest", e.target.checked)}
            />
            <span>智能简报（每日/周/月质量报告提炼）</span>
          </label>

          <label className="check-row">
            <input
              type="checkbox"
              checked={form.triage}
              disabled={config?.triage_enabled_locked || isLoading}
              onChange={(e) => setField("triage", e.target.checked)}
            />
            <span>安全告警与 Issue 智能分诊</span>
          </label>

          <label className="check-row">
            <input
              type="checkbox"
              checked={form.releaseSummary}
              disabled={config?.release_summary_enabled_locked || isLoading}
              onChange={(e) => setField("releaseSummary", e.target.checked)}
            />
            <span>Release 更新速览（Star 仓库新版本通知附翻译要点）</span>
          </label>

          <label className="check-row">
            <input
              type="checkbox"
              checked={form.codeReview}
              disabled={config?.code_review_enabled_locked || isLoading}
              onChange={(e) => setField("codeReview", e.target.checked)}
            />
            <span>PR 智能代码审查与安全审计（拉取 Diff 自动审计漏洞、破坏性变更与优化建议）</span>
          </label>

          <label className="check-row ai-policy-list__sub">
            <input
              type="checkbox"
              checked={form.codeReviewCommentOnPR}
              disabled={config?.code_review_comment_on_pr_locked || !form.codeReview || isLoading}
              onChange={(e) => setField("codeReviewCommentOnPR", e.target.checked)}
            />
            <span>以 Bot 身份直接在 GitHub PR 下发表审查评论（模式 B，需 App 具备 PR 写权限）</span>
          </label>

          <label className="check-row">
            <input
              type="checkbox"
              checked={form.failureAnalysis}
              disabled={config?.failure_analysis_enabled_locked || isLoading}
              onChange={(e) => setField("failureAnalysis", e.target.checked)}
            />
            <span>Actions 失败智能诊断（构建失败通知附 AI 归因与排查建议）</span>
          </label>

          <div className="ai-actions-row">
            <button
              className="primary-button primary-button--inline"
              type="button"
              disabled={saveMut.isPending || isLoading || isError}
              onClick={handleSave}
            >
              <Save size={15} aria-hidden="true" />
              {saveMut.isPending ? "保存中…" : "保存策略开关"}
            </button>
          </div>
        </div>
      </SettingsSection>
    </div>
  );
}
