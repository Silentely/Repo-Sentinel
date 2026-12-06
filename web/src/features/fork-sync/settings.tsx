import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";

import { SemanticStatus, SettingsSection } from "../../components/module";
import { forkQueryKey, getForkInstallations, saveSettings, type ForkSettings, type Strategy } from "./api";
import { Failure, strategies } from "./display";

const numbers = [
  ["period_minutes", "同步周期（分钟）", 5, 10_080],
  ["workers", "Worker 并发数", 1, 10],
  ["run_timeout_seconds", "批次超时（秒）", 30, 3_600],
  ["repo_timeout_seconds", "单仓库超时（秒）", 5, 3_600],
  ["max_retries", "最大重试次数", 0, 5],
  ["retry_base_seconds", "重试初始退避（秒）", 1, 60],
  ["retry_max_seconds", "重试最大退避（秒）", 1, 600],
  ["retention_days", "历史保留（天）", 1, 365],
] as const;

const notifications = [
  ["notify_failure", "同步失败与权限异常"],
  ["notify_conflict", "上游冲突"],
  ["notify_pr", "新建同步 PR"],
  ["notify_summary", "批次同步摘要"],
] as const;

export function Settings({ initial }: { initial: ForkSettings }) {
  const client = useQueryClient();
  const installations = useQuery({ queryKey: [...forkQueryKey, "installations"], queryFn: ({ signal }) => getForkInstallations(signal) });
  const update = useMutation({
    mutationFn: saveSettings,
    onSuccess: () => client.invalidateQueries({ queryKey: forkQueryKey }),
  });

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    update.mutate({
      enabled: data.has("enabled"),
      default_strategy: String(data.get("default_strategy")) as Strategy,
      period_minutes: Number(data.get("period_minutes")),
      workers: Number(data.get("workers")),
      run_timeout_seconds: Number(data.get("run_timeout_seconds")),
      repo_timeout_seconds: Number(data.get("repo_timeout_seconds")),
      max_retries: Number(data.get("max_retries")),
      retry_base_seconds: Number(data.get("retry_base_seconds")),
      retry_max_seconds: Number(data.get("retry_max_seconds")),
      retention_days: Number(data.get("retention_days")),
      notify_failure: data.has("notify_failure"),
      notify_conflict: data.has("notify_conflict"),
      notify_pr: data.has("notify_pr"),
      notify_summary: data.has("notify_summary"),
    });
  }

  return (
    <form className="fork-settings rs-stack" onSubmit={submit}>
      <SettingsSection legend="账户与组织">
        {installations.error && <Failure error={installations.error} />}
        {installations.isLoading && <p className="rs-muted">正在加载 Installation…</p>}
        {installations.data?.items.map((installation) => (
          <div className="fork-installation-row" key={installation.installation_id}>
            {installation.avatar_url && <img src={installation.avatar_url} alt="" loading="lazy" />}
            <div><strong>{installation.account_login || "（未知账号）"}</strong><span className="rs-muted">{installation.account_type || "Account"} · Installation {installation.installation_id}</span></div>
            <span className="rs-muted">{installation.authorization_status === "suspended" ? "已挂起" : installation.authorized ? "已授权" : "未授权"} · Fork {installation.discovered_forks}</span>
            <SemanticStatus label={installation.fork_sync_enabled ? "上游同步已启用" : "上游同步已停用"} tone={installation.fork_sync_enabled ? "success" : "neutral"} />
          </div>
        ))}
        {installations.data?.items.length === 0 && <p className="rs-muted">尚未发现 GitHub App Installation。</p>}
        <p className="rs-muted">组织安装默认关闭上游同步，如需调整各账户或组织的同步范围，请前往 <Link to="/github">GitHub 配置</Link>。</p>
      </SettingsSection>
      <SettingsSection legend="同步与调度">
        <label className="fork-switch"><input type="checkbox" name="enabled" defaultChecked={initial.enabled} /> 启用定时同步</label>
        {!initial.enabled && <p className="rs-muted">自动同步已关闭，手动操作仍可用</p>}
        <p className="rs-muted">单仓库周期只会在下一次全局批次唤醒时生效，短周期不会单独唤醒调度器。</p>
        <div className="fork-settings-grid">
          <label>新发现 Fork 的默认策略
            <select name="default_strategy" defaultValue={initial.default_strategy}>
              {Object.entries(strategies).map(([value, label]) => <option value={value} key={value}>{label}</option>)}
            </select>
          </label>
          {numbers.map(([name, label, min, max]) => (
            <label key={name}>{label}<input required type="number" name={name} min={min} max={max} defaultValue={initial[name]} /></label>
          ))}
        </div>
      </SettingsSection>
      <SettingsSection legend="通知">
        {notifications.map(([name, label]) => <label key={name} className="fork-switch"><input type="checkbox" name={name} defaultChecked={initial[name]} /> {label}</label>)}
      </SettingsSection>
      <SettingsSection legend="GitHub App 权限与安全">
        <p>仅监控使用只读权限。直接同步需要 Contents 写权限，通过 PR 同步还需要 Pull requests 写权限。同步 GitHub 工作流变更时需要额外的 Workflows 写权限。</p>
        <p>此模块使用非强制更新并遵循分支保护规则。仓库列表和运行详情会显示权限降级和失败原因。<Link to="/github">管理 GitHub App</Link></p>
      </SettingsSection>
      {update.error && <Failure error={update.error} />}
      {update.isSuccess && <p role="status">设置已保存。</p>}
      <button type="submit" className="primary-button" disabled={update.isPending}>{update.isPending ? "正在保存…" : "保存设置"}</button>
    </form>
  );
}
