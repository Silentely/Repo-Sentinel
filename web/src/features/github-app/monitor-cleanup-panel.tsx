import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { ApiErrorAlert } from "../../components/module";
import { syncStatusLabel } from "../../lib/format";
import {
  MONITOR_CLEANUP_MODES,
  type MonitorCleanupMode,
  type MonitorCleanupPreview,
  monitorCleanupTargetsQueryOptions,
  requestMonitorCleanup,
} from "./api";

const countLabels: Record<string, string> = {
  repositories: "仓库",
  work_items: "Issue / PR",
  workflow_runs: "Actions",
  security_alerts: "安全告警",
  events: "事件",
  outbox: "通知投递",
  sync_cursors: "同步游标",
  snapshots: "指标快照",
  review_settings: "审查与分诊记录",
};

export function MonitorCleanupPanel() {
  const client = useQueryClient();
  const [expanded, setExpanded] = useState(false);
  const [installationID, setInstallationID] = useState("");
  const [mode, setMode] = useState<MonitorCleanupMode>("stop");
  const [typedID, setTypedID] = useState("");
  const [preview, setPreview] = useState<MonitorCleanupPreview>();

  const targets = useQuery({
    ...monitorCleanupTargetsQueryOptions,
    enabled: expanded,
  });

  const previewMutation = useMutation({
    mutationFn: () => requestMonitorCleanup(installationID, { mode }),
    onSuccess: setPreview,
  });

  const applyMutation = useMutation({
    mutationFn: (input: MonitorCleanupPreview) =>
      requestMonitorCleanup(String(input.installation_id), {
        mode: input.mode,
        confirmation: input.confirmation,
        confirm_installation: typedID.trim(),
      }),
    onSuccess: async () => {
      setPreview(undefined);
      setTypedID("");
      await client.invalidateQueries();
    },
    onError: () => {
      setPreview(undefined);
      setTypedID("");
    },
  });

  const busy = previewMutation.isPending || applyMutation.isPending;

  function resetPreview() {
    setPreview(undefined);
    setTypedID("");
    previewMutation.reset();
    applyMutation.reset();
  }

  return (
    <section className="onboarding-card channel-form" aria-labelledby="monitor-cleanup-title">
      <div className="onboarding-card__header">
        <h2 id="monitor-cleanup-title">清理值守数据</h2>
        <button
          type="button"
          className="quiet-button"
          aria-expanded={expanded}
          disabled={busy}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded ? "收起" : "管理组织历史数据"}
        </button>
      </div>
      {expanded ? (
        <>
          <p className="field-hint">
            按组织的 Installation 停止值守或清理本地历史，包含已卸载的安装。清理范围仅涉及普通值守数据。
          </p>
          {targets.isError ? <ApiErrorAlert error={targets.error} title="无法加载历史 Installation" /> : null}
          {targets.isPending ? <p role="status">正在核对历史安装与仓库归属…</p> : null}
          {targets.data?.organizations.length === 0 ? (
            <p className="muted">没有归属已确认的组织安装。</p>
          ) : null}
          {targets.data?.organizations.length ? (
            <>
              <label className="field--plain">
                <span>组织 Installation</span>
                <select
                  value={installationID}
                  disabled={busy}
                  onChange={(event) => {
                    resetPreview();
                    setInstallationID(event.currentTarget.value);
                  }}
                >
                  <option value="">请选择组织</option>
                  {targets.data.organizations.map((org) => (
                    <option key={org.installation_id} value={org.installation_id}>
                      {org.account_login || "未知账号"} · {org.installation_id}
                      {org.revoked ? "（历史安装）" : org.suspended === "true" ? "（已挂起）" : ""}
                    </option>
                  ))}
                </select>
              </label>
              <label className="field--plain">
                <span>操作</span>
                <select
                  value={mode}
                  disabled={busy}
                  onChange={(event) => {
                    const next = MONITOR_CLEANUP_MODES.find((entry) => entry.value === event.currentTarget.value);
                    if (next) {
                      resetPreview();
                      setMode(next.value);
                    }
                  }}
                >
                  {MONITOR_CLEANUP_MODES.map((entry) => (
                    <option value={entry.value} key={entry.value}>
                      {entry.label}
                    </option>
                  ))}
                </select>
              </label>
              <button
                type="button"
                className="quiet-button"
                disabled={!installationID || busy}
                onClick={() => {
                  resetPreview();
                  previewMutation.mutate();
                }}
              >
                {previewMutation.isPending ? "正在预览…" : "预览影响范围"}
              </button>
            </>
          ) : null}
          {previewMutation.isError ? (
            <ApiErrorAlert error={previewMutation.error} title="无法生成清理预览" />
          ) : null}
          {applyMutation.isError ? (
            <ApiErrorAlert error={applyMutation.error} title="清理未提交，请重新预览" />
          ) : null}
          {applyMutation.isSuccess ? (
            <p className="success-banner" role="status">
              值守数据治理已提交。
            </p>
          ) : null}
          {preview ? (
            <div className="my-4 space-y-3">
              <h3 className="font-semibold">Installation {preview.installation_id} 的预览</h3>
              {preview.mode === "baseline" ? (
                <p className="field-hint">该安装下的全部仓库将停止值守。以下仅列出基线未完成的删除范围。</p>
              ) : null}
              <dl className="gh-cleanup-counts">
                {Object.entries(countLabels).map(([key, label]) => (
                  <div key={key}>
                    <dt>{label}</dt>
                    <dd>{preview.counts[key] ?? 0}</dd>
                  </div>
                ))}
              </dl>
              {preview.repositories.length ? (
                <details>
                  <summary className="cursor-pointer">查看仓库清单（{preview.repositories.length}）</summary>
                  <ul className="event-list">
                    {preview.repositories.map((repo) => (
                      <li key={repo.id}>
                        <strong className="whitespace-normal! [overflow-wrap:anywhere]">{repo.full_name}</strong>
                        <span className="muted">{syncStatusLabel(repo.sync_status)}</span>
                      </li>
                    ))}
                  </ul>
                </details>
              ) : null}
              {preview.mode !== "stop" ? (
                <label className="field--plain">
                  <strong>删除后无法恢复，请先备份数据库。</strong>
                  <span>输入 Installation ID {preview.installation_id} 确认删除</span>
                  <input
                    inputMode="numeric"
                    value={typedID}
                    disabled={busy}
                    onChange={(event) => setTypedID(event.currentTarget.value)}
                  />
                </label>
              ) : null}
              <button
                type="button"
                className={preview.mode === "stop" ? "secondary-button" : "primary-button primary-button--danger"}
                disabled={busy || (preview.mode !== "stop" && typedID.trim() !== String(preview.installation_id))}
                onClick={() => applyMutation.mutate(preview)}
              >
                {preview.mode === "stop" ? "确认停止值守" : "确认永久删除"}
              </button>
            </div>
          ) : null}
          {targets.data?.unconfirmed.length ? (
            <details>
              <summary className="cursor-pointer">归属未确认（{targets.data.unconfirmed.length}）</summary>
              <p className="field-hint">这些仓库缺少可核实的历史安装绑定，已排除在批量清理之外。</p>
              <ul className="event-list">
                {targets.data.unconfirmed.map((repo) => (
                  <li key={repo.id}>
                    <strong className="whitespace-normal! [overflow-wrap:anywhere]">{repo.full_name}</strong>
                    {repo.installation_id ? (
                      <span className="muted [overflow-wrap:anywhere]">{repo.installation_id}</span>
                    ) : null}
                  </li>
                ))}
              </ul>
            </details>
          ) : null}
        </>
      ) : null}
    </section>
  );
}
