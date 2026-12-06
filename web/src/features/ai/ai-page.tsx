import { useQuery } from "@tanstack/react-query";
import { Sparkles } from "lucide-react";

import {
  MetricFilterLink,
  MetricGrid,
  ModulePageHeader,
  ModuleStatusIndicator,
  ModuleTabs,
  OverviewPanel,
  SemanticStatus,
} from "../../components/module";
import { useUrlState } from "../../lib/use-url-state";
import { aiConfigQueryOptions, jevConfigQueryOptions } from "./api";
import { AIConfigSection } from "./ai-config-section";
import { AIReviewHistorySection } from "./ai-review-history-section";
import {
  AI_ENGINE_STATUS_MAP,
  CIRCUIT_STATUS_MAP,
  JEV_MODE_STATUS_MAP,
  resolveAIEngineStatus,
  resolveCircuitState,
  resolveJevMode,
} from "./display";
import { JevEngineSection } from "./jev-engine-section";
import "./ai.css";

type AITabKey = "overview" | "config" | "budget" | "history";

function parseTab(raw: string): AITabKey {
  if (raw === "config" || raw === "budget" || raw === "history") return raw;
  return "overview";
}

export function AIPage() {
  const [activeTab, setActiveTab] = useUrlState<AITabKey>("tab", "overview", parseTab);

  const aiQuery = useQuery(aiConfigQueryOptions);
  const jevQuery = useQuery(jevConfigQueryOptions);

  const aiStatus = resolveAIEngineStatus(aiQuery.data);
  const jevStatus = jevQuery.data?.status;
  const jevMode = resolveJevMode(jevStatus, jevQuery.data?.enabled, jevQuery.data?.mode);
  const circuitState = resolveCircuitState(jevStatus?.circuit_state);

  const enabledFeaturesCount = aiQuery.data
    ? [
        aiQuery.data.digest_enabled,
        aiQuery.data.triage_enabled,
        aiQuery.data.release_summary_enabled,
        aiQuery.data.code_review_enabled,
        aiQuery.data.failure_analysis_enabled,
      ].filter(Boolean).length
    : 0;

  return (
    <div className="rs-module rs-stack">
      <ModulePageHeader
        icon={<Sparkles size={20} aria-hidden="true" />}
        title="AI 审查与配置"
        description="统一管理大模型端点与密钥、AI 审查策略开关、判别式决策引擎预算熔断与 PR 审查历史。"
        actions={
          <ModuleStatusIndicator
            active={aiStatus === "active"}
            label={
              aiStatus === "active"
                ? `运行中 · ${aiQuery.data?.model || "默认模型"}`
                : aiStatus === "unconfigured"
                  ? "未配置 API Key"
                  : "AI 引擎已停用"
            }
          />
        }
      />

      <ModuleTabs
        activeKey={activeTab}
        onChange={(key) => setActiveTab(parseTab(key))}
        ariaLabel="AI 模块分区导航"
        items={[
          { key: "overview", label: "总览与状态" },
          { key: "config", label: "模型与策略配置" },
          { key: "budget", label: "决策引擎与熔断" },
          { key: "history", label: "审查历史" },
        ]}
      />

      {activeTab === "overview" ? (
        <div className="rs-stack">
          <OverviewPanel
            title="AI 运行态势与用量总览"
            subtitle="点击指标卡片可直达对应配置或状态分区；所有运行指标均来自后端实时快照。"
          >
            <MetricGrid>
              <MetricFilterLink
                label="大模型引擎状态"
                value={<SemanticStatus value={aiStatus} statusMap={AI_ENGINE_STATUS_MAP} />}
                caption={`模型：${aiQuery.data?.model || "未设置"} · 已启用 ${enabledFeaturesCount}/5 项能力`}
                rail={aiStatus === "active" ? "success" : aiStatus === "unconfigured" ? "warning" : undefined}
                onClick={() => setActiveTab("config")}
              />
              <MetricFilterLink
                label="Token 输出上限"
                value={aiQuery.data?.max_tokens ? aiQuery.data.max_tokens.toLocaleString() : "—"}
                caption={`超时 ${aiQuery.data?.timeout_sec ?? "—"}s · 重试 ${aiQuery.data?.retries ?? "—"} 次`}
                rail="info"
                onClick={() => setActiveTab("config")}
              />
              <MetricFilterLink
                label="决策引擎请求"
                value={jevStatus ? jevStatus.total_requests.toLocaleString() : "0"}
                caption={
                  jevStatus
                    ? `成功率 ${jevStatus.success_rate.toFixed(1)}% · 失败 ${jevStatus.total_failed} 次`
                    : "Jev 引擎未配置或暂无请求"
                }
                rail={jevStatus && jevStatus.total_failed > 0 ? "warning" : "success"}
                onClick={() => setActiveTab("budget")}
              />
              <MetricFilterLink
                label="熔断与运行模式"
                value={<SemanticStatus value={circuitState} statusMap={CIRCUIT_STATUS_MAP} />}
                caption={
                  <>
                    模式：
                    <SemanticStatus value={jevMode} statusMap={JEV_MODE_STATUS_MAP} />
                  </>
                }
                rail={circuitState === "open" ? "danger" : circuitState === "half_open" ? "warning" : "success"}
                onClick={() => setActiveTab("budget")}
              />
            </MetricGrid>
          </OverviewPanel>

          <AIConfigSection
            config={aiQuery.data}
            isLoading={aiQuery.isLoading}
            isError={aiQuery.isError}
            error={aiQuery.error}
          />
        </div>
      ) : null}

      {activeTab === "config" ? (
        <AIConfigSection
          config={aiQuery.data}
          isLoading={aiQuery.isLoading}
          isError={aiQuery.isError}
          error={aiQuery.error}
        />
      ) : null}

      {activeTab === "budget" ? (
        <JevEngineSection
          config={jevQuery.data}
          isLoading={jevQuery.isLoading}
          isError={jevQuery.isError}
          error={jevQuery.error}
        />
      ) : null}

      {activeTab === "history" ? <AIReviewHistorySection /> : null}
    </div>
  );
}
