import { useEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Plug, Save, ShieldAlert } from "lucide-react";

import {
  ApiErrorAlert,
  ErrorAlert,
  MetricCard,
  MetricGrid,
  SemanticStatus,
  SettingsSection,
} from "../../components/module";
import { toApiError } from "../../lib/api/errors";
import { useAutoDismiss } from "../../lib/use-auto-dismiss";
import {
  jevConfigQueryOptions,
  testJevConfig,
  updateJevConfig,
  type JevConfigDTO,
  type JevPlaneConfig,
  type JevTestResult,
  type UpdateJevConfigPayload,
} from "./api";
import {
  CIRCUIT_STATUS_MAP,
  JEV_MODE_STATUS_MAP,
  resolveCircuitState,
  resolveJevMode,
} from "./display";

const DEFAULT_PLANE: JevPlaneConfig = {
  p50_budget_ms: 150,
  p95_budget_ms: 500,
  max_concurrency: 20,
  cache_ttl_sec: 3600,
  circuit_fail_count: 5,
  circuit_reset_sec: 30,
};

interface PlaneEditorProps {
  title: string;
  value: JevPlaneConfig;
  onChange: (next: JevPlaneConfig) => void;
}

function PlaneBudgetEditor({ title, value, onChange }: PlaneEditorProps) {
  const update = (field: keyof JevPlaneConfig, raw: string) => {
    const parsed = Number.parseInt(raw, 10);
    onChange({ ...value, [field]: Number.isFinite(parsed) && parsed >= 0 ? parsed : 0 });
  };

  return (
    <div className="ai-plane-card">
      <h4 className="ai-plane-card__title">{title}</h4>
      <div className="ai-plane-card__grid">
        <label className="field--plain">
          <span>P50 预算 (ms)</span>
          <input
            type="number"
            min={10}
            value={value.p50_budget_ms}
            onChange={(e) => update("p50_budget_ms", e.target.value)}
          />
        </label>
        <label className="field--plain">
          <span>P95 预算 (ms)</span>
          <input
            type="number"
            min={10}
            value={value.p95_budget_ms}
            onChange={(e) => update("p95_budget_ms", e.target.value)}
          />
        </label>
        <label className="field--plain">
          <span>最大并发</span>
          <input
            type="number"
            min={1}
            value={value.max_concurrency}
            onChange={(e) => update("max_concurrency", e.target.value)}
          />
        </label>
        <label className="field--plain">
          <span>缓存 TTL (秒)</span>
          <input
            type="number"
            min={0}
            value={value.cache_ttl_sec}
            onChange={(e) => update("cache_ttl_sec", e.target.value)}
          />
        </label>
        <label className="field--plain">
          <span>熔断失败阈值</span>
          <input
            type="number"
            min={1}
            value={value.circuit_fail_count}
            onChange={(e) => update("circuit_fail_count", e.target.value)}
          />
        </label>
        <label className="field--plain">
          <span>熔断恢复 (秒)</span>
          <input
            type="number"
            min={1}
            value={value.circuit_reset_sec}
            onChange={(e) => update("circuit_reset_sec", e.target.value)}
          />
        </label>
      </div>
    </div>
  );
}

export interface JevEngineSectionProps {
  config?: JevConfigDTO;
  isLoading: boolean;
  isError: boolean;
  error: unknown;
}

export function JevEngineSection({ config, isLoading, isError, error }: JevEngineSectionProps) {
  const queryClient = useQueryClient();
  const hydratedRef = useRef(false);
  const [message, setMessage] = useAutoDismiss();
  const [testResult, setTestResult] = useState<JevTestResult | null>(null);
  const [testError, setTestError] = useState<string | null>(null);

  const [enabled, setEnabled] = useState(false);
  const [mode, setMode] = useState<"shadow" | "active">("shadow");
  const [baseURL, setBaseURL] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [clearApiKey, setClearApiKey] = useState(false);
  const [model, setModel] = useState("jev-1.14.0");
  const [retries, setRetries] = useState(1);
  const [allowPrivateState, setAllowPrivateState] = useState(false);
  const [noiseFilterEnabled, setNoiseFilterEnabled] = useState(false);
  const [routingEnabled, setRoutingEnabled] = useState(false);
  const [cascadeGateEnabled, setCascadeGateEnabled] = useState(false);
  const [chatopsGuardrailEnabled, setChatopsGuardrailEnabled] = useState(false);

  const [notificationPlane, setNotificationPlane] = useState<JevPlaneConfig>(DEFAULT_PLANE);
  const [reviewPlane, setReviewPlane] = useState<JevPlaneConfig>(DEFAULT_PLANE);
  const [chatopsPlane, setChatopsPlane] = useState<JevPlaneConfig>(DEFAULT_PLANE);
  const [emergencyReason, setEmergencyReason] = useState("");
  const [emergencyMinutes, setEmergencyMinutes] = useState(0);
  const [renderNow] = useState(() => Date.now());

  useEffect(() => {
    if (!config || hydratedRef.current) return;
    hydratedRef.current = true;
    setEnabled(config.enabled);
    setMode(config.mode === "active" ? "active" : "shadow");
    setBaseURL(config.base_url || "");
    setModel(config.model || "jev-1.14.0");
    setRetries(config.retries ?? 1);
    setAllowPrivateState(config.allow_private_state ?? false);
    setNoiseFilterEnabled(config.noise_filter_enabled ?? false);
    setRoutingEnabled(config.routing_enabled ?? false);
    setCascadeGateEnabled(config.cascade_gate_enabled ?? false);
    setChatopsGuardrailEnabled(config.chatops_guardrail_enabled ?? false);
    if (config.notification) setNotificationPlane(config.notification);
    if (config.review) setReviewPlane(config.review);
    if (config.chatops) setChatopsPlane(config.chatops);
  }, [config]);

  const updateMut = useMutation({
    mutationFn: (payload: UpdateJevConfigPayload) => updateJevConfig(payload),
    onSuccess: async () => {
      setMessage("Jev 决策引擎与熔断预算配置已保存。");
      setApiKey("");
      setClearApiKey(false);
      await queryClient.invalidateQueries({ queryKey: jevConfigQueryOptions.queryKey });
    },
    onError: () => {
      setMessage("");
    },
  });

  const testMut = useMutation({
    mutationFn: () => testJevConfig(),
    onSuccess: (data) => {
      setTestResult(data);
      setTestError(null);
    },
    onError: (err) => {
      setTestResult(null);
      const apiErr = toApiError(err);
      const detailErr = typeof apiErr.details?.error === "string" ? apiErr.details.error : "";
      setTestError(detailErr ? `${apiErr.message}（原因：${detailErr}）` : apiErr.message || "测试连通性失败");
    },
  });

  const handleSave = () => {
    setTestResult(null);
    setTestError(null);
    const payload: UpdateJevConfigPayload = {
      enabled,
      mode,
      base_url: baseURL,
      model,
      retries,
      allow_private_state: allowPrivateState,
      noise_filter_enabled: noiseFilterEnabled,
      routing_enabled: routingEnabled,
      cascade_gate_enabled: cascadeGateEnabled,
      chatops_guardrail_enabled: chatopsGuardrailEnabled,
      notification: notificationPlane,
      review: reviewPlane,
      chatops: chatopsPlane,
    };
    if (apiKey) {
      payload.api_key = apiKey;
    } else if (clearApiKey) {
      payload.clear_api_key = true;
    }
    if (emergencyMinutes > 0 && emergencyReason.trim()) {
      payload.emergency_advisory_until = new Date(Date.now() + emergencyMinutes * 60 * 1000).toISOString();
      payload.emergency_advisory_reason = emergencyReason.trim();
    }
    updateMut.mutate(payload);
  };

  const status = config?.status;
  const resolvedMode = resolveJevMode(status, config?.enabled, config?.mode);
  const circuitState = resolveCircuitState(status?.circuit_state);
  const isEmergencyActive = Boolean(
    config?.emergency_advisory_until &&
      new Date(config.emergency_advisory_until).getTime() > renderNow,
  );

  return (
    <div className="rs-stack">
      {isError ? <ApiErrorAlert error={error} title="无法加载 Jev 决策引擎配置" /> : null}

      <SettingsSection legend="请求状态、缓存与熔断态势">
        <div className="ai-section-head">
          <p className="field-hint" style={{ margin: 0 }}>
            实时反映判别式决策引擎（TypeSafe AI）的请求量、成功率、分位延迟、LRU 缓存命中与熔断器健康状态。
          </p>
          <SemanticStatus value={resolvedMode} statusMap={JEV_MODE_STATUS_MAP} />
        </div>
        {isEmergencyActive ? (
          <div className="callout callout--warn ai-emergency-banner">
            <ShieldAlert size={16} aria-hidden="true" />
            <span>
              <strong>应急临时降级生效中：</strong>
              旁路至 {new Date(config!.emergency_advisory_until!).toLocaleTimeString()}，原因：
              {config!.emergency_advisory_reason || "未注明"}
            </span>
          </div>
        ) : null}

        {status ? (
          <>
            <MetricGrid>
              <MetricCard
                label="累计决策请求"
                value={status.total_requests.toLocaleString()}
                caption={`失败 ${status.total_failed} 次 · 成功率 ${status.success_rate.toFixed(1)}%`}
                rail={status.total_failed > 0 ? "warning" : "success"}
              />
              <MetricCard
                label="熔断器状态"
                value={<SemanticStatus value={circuitState} statusMap={CIRCUIT_STATUS_MAP} />}
                caption={`状态流转 ${status.circuit_transitions ?? 0} 次`}
                rail={circuitState === "open" ? "danger" : circuitState === "half_open" ? "warning" : "success"}
              />
              <MetricCard
                label="研判延迟 (P50 / P95)"
                value={`${(status.latency_p50_ms ?? 0).toFixed(1)} ms`}
                caption={`P95: ${(status.latency_p95_ms ?? 0).toFixed(1)} ms`}
                rail="info"
              />
              <MetricCard
                label="决策缓存命中"
                value={status.cache_hits.toLocaleString()}
                caption={`命中率 ${(status.cache_hit_rate ?? 0).toFixed(1)}% · 淘汰 ${status.cache_evictions ?? 0}`}
              />
            </MetricGrid>
            <div className={`callout ${status.active_ready ? "callout--ok" : "callout--warn"} ai-gate-callout`}>
              <strong>{status.active_ready ? "门禁状态：已就绪" : "门禁状态：观察准备中"}</strong> —{" "}
              {status.active_gate_detail}
            </div>
          </>
        ) : (
          <p className="field-hint">{isLoading ? "正在加载运行状态…" : "尚未获取到 Jev 运行状态数据。"}</p>
        )}
      </SettingsSection>

      <SettingsSection legend="引擎模式与平面开关">
        <p className="field-hint" style={{ marginTop: 0 }}>
          控制判别式决策引擎的运行模式（Shadow 影子观察 / Active 生产接管）与各业务平面开关。
        </p>
        <div className="ai-field-stack">
          <div className="ai-form-grid">
            <label className="check-row">
              <input
                type="checkbox"
                checked={enabled}
                disabled={isLoading}
                onChange={(e) => setEnabled(e.target.checked)}
              />
              <span>启用 Jev 判别式决策引擎</span>
            </label>

            <label className="field--plain">
              <span>运行模式</span>
              <select
                value={mode}
                disabled={isLoading}
                onChange={(e) => setMode(e.target.value === "active" ? "active" : "shadow")}
              >
                <option value="shadow">Shadow（影子观察，仅记录不阻断）</option>
                <option value="active">Active（生产接管）</option>
              </select>
            </label>

            <label className="field--plain ai-form-grid__wide">
              <span>API Base URL</span>
              <input
                value={baseURL}
                disabled={isLoading}
                onChange={(e) => setBaseURL(e.target.value)}
                placeholder="https://api.typesafe.ai/v1"
              />
            </label>

            <label className="field--plain">
              <span>模型版本</span>
              <input
                value={model}
                disabled={isLoading}
                onChange={(e) => setModel(e.target.value)}
                placeholder="jev-1.14.0"
              />
            </label>

            <label className="field--plain">
              <span>重试次数</span>
              <input
                type="number"
                min={0}
                max={5}
                value={retries}
                disabled={isLoading}
                onChange={(e) => setRetries(Number.parseInt(e.target.value, 10) || 0)}
              />
            </label>

            <label className="field--plain ai-form-grid__wide">
              <span>API Key（加密存储，不回显明文；来源：{config?.api_key_source || "none"}）</span>
              <input
                type="password"
                autoComplete="off"
                value={apiKey}
                disabled={isLoading || config?.api_key_source === "env"}
                onChange={(e) => {
                  setApiKey(e.target.value);
                  if (e.target.value) setClearApiKey(false);
                }}
                placeholder={config?.has_api_key ? "••••••••（已配置，留空保持不变）" : "输入 Jev API Key"}
              />
            </label>
          </div>

          <div className="ai-policy-list">
            <label className="check-row">
              <input
                type="checkbox"
                checked={noiseFilterEnabled}
                onChange={(e) => setNoiseFilterEnabled(e.target.checked)}
              />
              <span>通知智能降噪（抑制低价值告警刷屏）</span>
            </label>
            <label className="check-row">
              <input
                type="checkbox"
                checked={routingEnabled}
                onChange={(e) => setRoutingEnabled(e.target.checked)}
              />
              <span>智能路由分发（按事件严重度动态匹配渠道）</span>
            </label>
            <label className="check-row">
              <input
                type="checkbox"
                checked={cascadeGateEnabled}
                onChange={(e) => setCascadeGateEnabled(e.target.checked)}
              />
              <span>PR 级联门控（纯文档/微小改动快速放行，节省大模型 Token）</span>
            </label>
            <label className="check-row">
              <input
                type="checkbox"
                checked={chatopsGuardrailEnabled}
                onChange={(e) => setChatopsGuardrailEnabled(e.target.checked)}
              />
              <span>ChatOps 高危操作护栏</span>
            </label>
            <label className="check-row">
              <input
                type="checkbox"
                checked={allowPrivateState}
                onChange={(e) => setAllowPrivateState(e.target.checked)}
              />
              <span>允许私有仓库上下文参与判别决策</span>
            </label>
          </div>
        </div>
      </SettingsSection>

      <SettingsSection legend="预算与熔断策略">
        <p className="field-hint" style={{ marginTop: 0 }}>
          按通知、代码审查与 ChatOps 三个平面独立配置延迟预算、并发上限、缓存 TTL 与熔断阈值。
        </p>
        <div className="ai-planes-grid">
          <PlaneBudgetEditor title="通知平面 (Notification)" value={notificationPlane} onChange={setNotificationPlane} />
          <PlaneBudgetEditor title="审查平面 (Review)" value={reviewPlane} onChange={setReviewPlane} />
          <PlaneBudgetEditor title="ChatOps 平面" value={chatopsPlane} onChange={setChatopsPlane} />
        </div>

        <div className="ai-form-grid" style={{ marginTop: "1rem" }}>
          <label className="field--plain">
            <span>应急临时降级时长（分钟，0 表示不触发）</span>
            <input
              type="number"
              min={0}
              max={1440}
              value={emergencyMinutes}
              onChange={(e) => setEmergencyMinutes(Number.parseInt(e.target.value, 10) || 0)}
            />
          </label>
          <label className="field--plain">
            <span>应急降级原因</span>
            <input
              value={emergencyReason}
              onChange={(e) => setEmergencyReason(e.target.value)}
              placeholder="例如：上游模型波动，临时旁路 30 分钟"
            />
          </label>
        </div>

        <div className="ai-actions-row" style={{ marginTop: "1rem" }}>
          <button
            className="primary-button primary-button--inline"
            type="button"
            disabled={updateMut.isPending || isLoading || isError}
            onClick={handleSave}
          >
            <Save size={15} aria-hidden="true" />
            {updateMut.isPending ? "保存中…" : "保存 Jev 配置"}
          </button>
          <button
            className="secondary-button"
            type="button"
            disabled={testMut.isPending || isLoading || isError}
            onClick={() => testMut.mutate()}
          >
            <Plug size={15} aria-hidden="true" />
            {testMut.isPending ? "测试中…" : "测试 Jev 连通性"}
          </button>
        </div>

        {message ? (
          <p className="success-banner" role="status" style={{ marginTop: "0.75rem" }}>
            {message}
          </p>
        ) : null}
        {testResult ? (
          <p className="success-banner" role="status" style={{ marginTop: "0.75rem" }}>
            Jev 连通性正常（状态：{testResult.status}
            {testResult.model ? `，模型：${testResult.model}` : ""}
            {typeof testResult.input_tokens === "number" ? `，Tokens：${testResult.input_tokens}/${testResult.output_tokens ?? 0}` : ""}）
          </p>
        ) : null}
        {testError ? (
          <div style={{ marginTop: "0.75rem" }}>
            <ErrorAlert title="Jev 连通性测试失败" message={testError} />
          </div>
        ) : null}
        {updateMut.isError ? (
          <div style={{ marginTop: "0.75rem" }}>
            <ApiErrorAlert error={updateMut.error} title="保存 Jev 配置失败" />
          </div>
        ) : null}
      </SettingsSection>
    </div>
  );
}
