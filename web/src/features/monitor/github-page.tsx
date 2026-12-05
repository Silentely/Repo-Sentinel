import { useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, Circle, Copy, ExternalLink, Rocket, Zap } from "lucide-react";

import { MonitorCleanup } from "./monitor-cleanup";
import { EmptyState } from "../../components/empty-state";
import { ApiErrorAlert } from "../../components/error-alert";
import { useAutoDismiss } from "../../lib/use-auto-dismiss";
import { useCopyFeedback } from "../../lib/use-copy-feedback";
import {
  addExternalRepository,
  githubConfigQueryOptions,
  installationsQueryOptions,
  saveInstallationScope,
  saveGitHubConfig,
  syncInstallationRepositories,
  versionQueryOptions,
  fetchGitHubManifest,
  exchangeGitHubManifest,
} from "./api";

const DOCS_GITHUB_APP =
  "https://github.com/Silentely/Repo-Sentinel/blob/main/docs/deploy/docker.md#4-github-app创建表单逐项";
const GITHUB_NEW_APP = "https://github.com/settings/apps/new";
const GITHUB_APPS_SETTINGS = "https://github.com/settings/apps";
const GITHUB_INSTALLATIONS = "https://github.com/settings/installations";

export function GitHubPage() {
  const queryClient = useQueryClient();
  const version = useQuery(versionQueryOptions);
  const githubConfig = useQuery(githubConfigQueryOptions);
  const installations = useQuery(installationsQueryOptions);
  const updateInstallationScope = useMutation({
    mutationFn: ({ installationID, monitor, forkSync }: { installationID: number; monitor: boolean; forkSync: boolean }) =>
      saveInstallationScope(installationID, monitor, forkSync),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["installations"] }),
  });
  const [externalName, setExternalName] = useState("");
  // 复制 Webhook URL：ok/fail 短暂反馈（失败提示「复制失败」），定时器卸载时清理。
  const { isCopied: copiedWebhook, isFailed: copyWebhookFailed, copy: copyText } = useCopyFeedback();
  async function copyWebhook() {
    await copyText("webhook", webhookURL);
  }
  const [formMessage, setFormMessage] = useAutoDismiss();
  const [forkSyncWrite, setForkSyncWrite] = useState(false);
  const [forkSyncWorkflows, setForkSyncWorkflows] = useState(false);
  const [manifestLoading, setManifestLoading] = useState(false);
  const [manifestError, setManifestError] = useState<string | null>(null);
  const [syncMessage, setSyncMessage] = useAutoDismiss();
  const [configMessage, setConfigMessage] = useAutoDismiss();

  useEffect(() => {
    if (typeof window === "undefined") return;
    const params = new URLSearchParams(window.location.search);
    const code = params.get("code");
    if (!code) return;

    window.history.replaceState({}, document.title, window.location.pathname);

    setManifestLoading(true);
    setManifestError(null);
    exchangeGitHubManifest(code)
      .then((res) => {
        queryClient.invalidateQueries({ queryKey: ["github-config"] });
        queryClient.invalidateQueries({ queryKey: ["github-installations"] });
        setConfigMessage(`🎉 GitHub App (App ID: ${res.app_id}) 已成功创建并完成自动配置！`);
      })
      .catch((err) => {
        setManifestError(err instanceof Error ? err.message : "自动兑换 GitHub App 凭据失败");
      })
      .finally(() => {
        setManifestLoading(false);
      });
  }, [queryClient, setConfigMessage]);

  const handleManifestLaunch = async () => {
    setManifestLoading(true);
    setManifestError(null);
    try {
      const manifest = await fetchGitHubManifest({ forkSyncWrite, forkSyncWorkflows });
      const form = document.createElement("form");
      form.method = "POST";
      form.action = "https://github.com/settings/apps/new";
      form.target = "_blank";
      const input = document.createElement("input");
      input.type = "hidden";
      input.name = "manifest";
      input.value = JSON.stringify(manifest);
      form.appendChild(input);
      document.body.appendChild(form);
      form.submit();
      document.body.removeChild(form);
    } catch (err) {
      setManifestError(err instanceof Error ? err.message : "获取 GitHub App Manifest 失败");
    } finally {
      setManifestLoading(false);
    }
  };
  const [appID, setAppID] = useState("");
  const [clientID, setClientID] = useState("");
  const [publicBaseURL, setPublicBaseURL] = useState("");
  const [privateKeyPath, setPrivateKeyPath] = useState("");
  const [privateKeyPEM, setPrivateKeyPEM] = useState("");
  const [webhookSecret, setWebhookSecret] = useState("");

  const cfg = githubConfig.data;
  const webhookURL = useMemo(() => {
    if (cfg?.webhook_url) return cfg.webhook_url;
    return buildWebhookURL(version.data);
  }, [cfg?.webhook_url, version.data]);

  // 配置表单仅首次回填：保存、同步仓库等 mutation 触发 invalidate 后 refetch 得到新对象引用，
  // 旧实现会再次整体回填，把用户在 App ID / Client ID / Public Base URL 输入框中的未保存编辑
  // 静默覆盖为服务端值（与设置页、Star Release 页同一守卫模式）。
  const hydratedRef = useRef(false);
  useEffect(() => {
    if (!cfg || hydratedRef.current) return;
    hydratedRef.current = true;
    setAppID(cfg.app_id > 0 ? String(cfg.app_id) : "");
    setClientID(cfg.client_id || "");
    setPublicBaseURL(cfg.public_base_url || "");
    setPrivateKeyPath(cfg.private_key_path || "");
  }, [cfg]);

  const addExternal = useMutation({
    mutationFn: () => addExternalRepository(externalName.trim()),
    onSuccess: async (repo) => {
      setExternalName("");
      setFormMessage(
        repo.already_registered
          ? "该仓库已在外部公开仓库列表中，同步状态未变动。"
          : "外部公开仓库已登记，将进入基线同步。",
      );
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["repositories"] }),
        queryClient.invalidateQueries({ queryKey: ["dashboard"] }),
      ]);
    },
  });

  const syncRepos = useMutation({
    mutationFn: () => syncInstallationRepositories(),
    onSuccess: async (res) => {
      setSyncMessage(
        `已从 GitHub 同步：${res.imported_or_updated} 个仓库（${res.installations} 个 Installation）。请到「设置 → 仓库与基线对账」查看基线；对账成功会自动放行，也可点「立即放行」。`,
      );
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["repositories"] }),
        queryClient.invalidateQueries({ queryKey: ["dashboard"] }),
        queryClient.invalidateQueries({ queryKey: ["installations"] }),
      ]);
    },
  });

  const saveConfig = useMutation({
    mutationFn: () => {
      const body: Parameters<typeof saveGitHubConfig>[0] = {};
      if (!cfg?.app_id_locked) {
        body.app_id = appID.trim() === "" ? 0 : Number(appID);
      }
      if (!cfg?.client_id_locked) {
        body.client_id = clientID.trim();
      }
      if (!cfg?.public_base_url_locked) {
        body.public_base_url = publicBaseURL.trim();
      }
      if (!cfg?.private_key_locked) {
        if (privateKeyPEM.trim()) {
          body.private_key_pem = privateKeyPEM.trim();
        } else if (privateKeyPath.trim()) {
          body.private_key_path = privateKeyPath.trim();
        }
      }
      if (!cfg?.webhook_secret_locked && webhookSecret.trim()) {
        body.webhook_secret = webhookSecret.trim();
      }
      return saveGitHubConfig(body);
    },
    onSuccess: async () => {
      setConfigMessage("GitHub 配置已保存，立即生效（无需重启）。");
      setPrivateKeyPEM("");
      setWebhookSecret("");
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["github-config"] }),
        queryClient.invalidateQueries({ queryKey: ["version"] }),
      ]);
    },
  });

  const sourceLabel = (source?: string) => {
    if (source === "env") return "环境变量（锁定）";
    if (source === "database") return "管理台 / 数据库";
    return "未设置";
  };

  const checklist = [
    { ok: Boolean(cfg?.webhook_secret_configured), label: "Webhook Secret", hint: sourceLabel(cfg?.webhook_secret_source) },
    { ok: Boolean(cfg?.app_id_configured), label: "App ID", hint: sourceLabel(cfg?.app_id_source) },
    { ok: Boolean(cfg?.client_id_configured), label: "Client ID", hint: sourceLabel(cfg?.client_id_source) },
    { ok: Boolean(cfg?.private_key_configured), label: "私钥", hint: sourceLabel(cfg?.private_key_source) },
    { ok: Boolean(cfg?.external_pat_configured), label: "外部仓 PAT（可选）", hint: "仅环境变量 REPOSENTINEL_EXTERNAL_PAT" },
  ];
  const readyCount = checklist.filter((c) => c.ok).length;
  const inboundReady = Boolean(cfg?.webhook_secret_configured);
  const outboundReady = Boolean(cfg?.app_id_configured && cfg?.private_key_configured);

  return (
    <>
      <section className="page-intro">
        <div>
          <p className="eyebrow">系统</p>
          <h1>GitHub App</h1>
          <p>填写 App ID、私钥等凭据，敏感字段加密入库并立即生效。环境变量优先（管理台锁定）。</p>
        </div>
      </section>

      {githubConfig.isError ? (
        <ApiErrorAlert error={githubConfig.error} title="无法加载 GitHub 配置" />
      ) : null}

      <section className="onboarding-card channel-form" aria-labelledby="gh-config-title">
        <div className="onboarding-card__header">
          <h2 id="gh-config-title">运行时配置</h2>
          <span className="muted">{cfg ? `${readyCount} / ${checklist.length} 项就绪` : "加载中…"}</span>
        </div>
        <p className="field-hint">{cfg?.note || "支持通过环境变量或下方表单配置 GitHub App 凭据，保存后安全加密入库。"}</p>
        {configMessage ? <p className="success-banner" role="status">{configMessage}</p> : null}

        <div style={{ padding: "0.75rem 1rem", background: "var(--bg-panel-warm-light, #f8fafc)", border: "1px solid var(--border-subtle, #e2e8f0)", borderRadius: "6px", marginBottom: "1rem" }}>
          <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "0.75rem", flexWrap: "wrap" }}>
            <div>
              <strong style={{ fontSize: "0.875rem", color: "var(--text-primary)", display: "inline-flex", alignItems: "center", gap: "0.4rem" }}>
                <Zap size={15} style={{ color: "var(--warning)" }} aria-hidden="true" />
                <span>60 秒免手填配置向导 (Manifest Flow)</span>
              </strong>
              <p style={{ margin: "0.25rem 0 0", fontSize: "0.78rem", color: "var(--text-secondary)" }}>
                一键向 GitHub 预填全部 Webhook URL、权限与事件清单，在 GitHub 确认后自动换取并加密保存凭据。
              </p>
            </div>
            <button
              type="button"
              className="primary-button primary-button--inline"
              onClick={handleManifestLaunch}
              disabled={manifestLoading || cfg?.can_edit_in_ui === false}
              aria-label="🚀 启动 GitHub 官方向导"
              style={{ fontSize: "0.8rem", padding: "0.4rem 0.8rem" }}
            >
              <Rocket size={14} aria-hidden="true" />
              <span>{manifestLoading ? "正在启动 GitHub 向导…" : "启动 GitHub 官方向导"}</span>
            </button>
          </div>
          <label className="check-row">
            <input type="checkbox" checked={forkSyncWrite} disabled={manifestLoading || cfg?.can_edit_in_ui === false} onChange={(event) => {
              setForkSyncWrite(event.target.checked);
              if (!event.target.checked) setForkSyncWorkflows(false);
            }} />
            <span>授予 Fork Sync 所需的 Contents 写权限</span>
          </label>
          {forkSyncWrite && (
            <label className="check-row">
              <input type="checkbox" checked={forkSyncWorkflows} disabled={manifestLoading || cfg?.can_edit_in_ui === false} onChange={(event) => setForkSyncWorkflows(event.target.checked)} />
              <span>允许同步 GitHub 工作流变更（Workflows 写权限）</span>
            </label>
          )}
          {manifestError ? <p style={{ margin: "0.4rem 0 0", fontSize: "0.75rem", color: "var(--danger-fg, #ef4444)" }}>{manifestError}</p> : null}
        </div>

        <div className="form-grid">
          <label className="field--plain">
            <span>App ID {cfg?.app_id_locked ? <em className="field-lock">环境变量锁定</em> : null}</span>
            <input size={12} inputMode="numeric" value={appID} disabled={cfg?.app_id_locked} onChange={(e) => setAppID(e.target.value.replace(/[^\d]/g, ""))} placeholder="123456" autoComplete="off" />
          </label>
          <label className="field--plain">
            <span>Client ID {cfg?.client_id_locked ? <em className="field-lock">环境变量锁定</em> : null}</span>
            <input size={24} value={clientID} disabled={cfg?.client_id_locked} onChange={(e) => setClientID(e.target.value)} placeholder="Iv1.xxxxxxxx" autoComplete="off" />
          </label>
          <label className="field--plain field--wide">
            <span>Public Base URL {cfg?.public_base_url_locked ? <em className="field-lock">环境变量锁定</em> : null}</span>
            <input size={30} value={publicBaseURL} disabled={cfg?.public_base_url_locked} onChange={(e) => setPublicBaseURL(e.target.value)} placeholder="https://monitor.example.com" autoComplete="off" />
          </label>
          <label className="field--plain field--wide">
            <span>Webhook Secret {cfg?.webhook_secret_locked ? <em className="field-lock">环境变量锁定</em> : null}</span>
            <input size={32} type="password" value={webhookSecret} disabled={cfg?.webhook_secret_locked} onChange={(e) => setWebhookSecret(e.target.value)} placeholder={cfg?.webhook_secret_configured ? "已配置 · 留空保留" : "与 GitHub App Secret 相同"} autoComplete="off" />
          </label>
        </div>
        <label className="field--plain">
          <span>私钥 PEM 粘贴 {cfg?.private_key_locked ? <em className="field-lock">环境变量锁定</em> : null}</span>
          <textarea className="field-textarea" rows={5} value={privateKeyPEM} disabled={cfg?.private_key_locked} onChange={(e) => setPrivateKeyPEM(e.target.value)} placeholder={cfg?.private_key_configured ? "已配置 · 留空保留" : "-----BEGIN RSA PRIVATE KEY-----\n...\n-----END RSA PRIVATE KEY-----"} autoComplete="off" spellCheck={false} />
        </label>
        <label className="field--plain">
          <span>或：服务器上的私钥路径（二选一）</span>
          <input size={26} value={privateKeyPath} disabled={cfg?.private_key_locked || Boolean(privateKeyPEM.trim())} onChange={(e) => setPrivateKeyPath(e.target.value)} placeholder="/secrets/github-app.pem" autoComplete="off" />
        </label>
        <p className="field-hint">
          推荐直接粘贴私钥内容（安全加密存储，无需挂载宿主文件）。
          {privateKeyPEM.trim() && !cfg?.private_key_locked ? " 已输入私钥文本，若需改用文件路径请先清空文本框。" : null}
        </p>
        <button className="primary-button primary-button--inline" type="button" disabled={saveConfig.isPending || cfg?.can_edit_in_ui === false} onClick={() => { setConfigMessage(""); saveConfig.mutate(); }}>
          {saveConfig.isPending ? "保存中…" : "保存 GitHub 配置"}
        </button>
        {saveConfig.isError ? <ApiErrorAlert error={saveConfig.error} title="保存失败" /> : null}
        <ul className="status-checklist mt-md">
          {checklist.map((item) => (
            <li key={item.label} data-ok={item.ok ? "true" : "false"}>
              {item.ok ? <CheckCircle2 size={18} aria-hidden="true" /> : <Circle size={18} aria-hidden="true" />}
              <div><strong>{item.label}</strong><span className="muted">{item.ok ? "已配置" : "未配置"} · {item.hint}</span></div>
            </li>
          ))}
        </ul>
        <div className="capability-lights" role="status">
          <div className={`capability-light${inboundReady ? " is-ok" : " is-warn"}`}>
            <strong>入站 Webhook</strong>
            <span className="muted">
              {inboundReady ? "验签就绪，可接收 GitHub 推送" : "需配置 Webhook Secret，否则推送会被拒绝"}
            </span>
          </div>
          <div className={`capability-light${outboundReady ? " is-ok" : " is-warn"}`}>
            <strong>出站 GitHub API</strong>
            <span className="muted">
              {outboundReady ? "App ID + 私钥就绪，可对账/同步仓库" : "需 App ID 与私钥，才能同步仓库与对账"}
            </span>
          </div>
        </div>
      </section>

      <section className="onboarding-card" aria-labelledby="gh-webhook-title">
        <h2 id="gh-webhook-title">Webhook URL</h2>
        <p className="field-hint">在 GitHub App 设置中填入此 URL，Content type 选 <code>application/json</code>。</p>
        <div className="copy-row">
          <code className="copy-row__value">{webhookURL}</code>
          <button
            className="quiet-button"
            type="button"
            onClick={() => void copyWebhook()}
            aria-live="polite"
            aria-label={copiedWebhook("webhook") ? "Webhook URL 已复制" : copyWebhookFailed("webhook") ? "复制失败，请手动复制" : "复制 Webhook URL"}
          >
            <Copy size={15} aria-hidden="true" />
            {copiedWebhook("webhook") ? "已复制" : copyWebhookFailed("webhook") ? "复制失败" : "复制"}
          </button>
        </div>
        <div className="link-row">
          <a className="quiet-button" href={GITHUB_NEW_APP} target="_blank" rel="noopener noreferrer" title="在新窗口打开"><ExternalLink size={14} aria-hidden="true" /> 创建 GitHub App</a>
          <a className="quiet-button" href={DOCS_GITHUB_APP} target="_blank" rel="noopener noreferrer" title="在新窗口打开"><ExternalLink size={14} aria-hidden="true" /> 部署文档</a>
        </div>
      </section>

      <section className="onboarding-card" aria-labelledby="gh-form-title">
        <h2 id="gh-form-title">创建 GitHub App 要点</h2>
        <details className="collapse-section">
          <summary>展开查看详细填写指南</summary>
          <div className="collapse-body">
            <p className="field-hint">本产品<strong>不使用</strong> OAuth 登录，只用 App 私钥换 Installation Token。</p>
            <h3 className="section-subtitle">Webhook（必填）</h3>
            <p className="field-hint">Active <strong>必须勾选</strong>。URL 填上方复制框。Secret 用 <code>openssl rand -hex 32</code> 生成。</p>
            <h3 className="section-subtitle">Repository permissions → 监控使用 Read-only</h3>
            <p className="field-hint">Metadata、Contents、Issues、Pull requests、Checks、Commit statuses、Actions；安全告警按需开启 Dependabot alerts、Code scanning alerts、Secret scanning alerts。</p>
            <p className="field-hint">评论回写、Issue 标签与关闭操作需 Issues: Read and write；ChatOps 快捷批准 PR 需 Pull requests: Read and write；重跑工作流需 Actions: Read and write。修改权限后，须在安装所属账号或组织中批准新增权限，并确认目标仓库在授权范围内。</p>
            <h3 className="section-subtitle">Subscribe to events</h3>
            <p className="field-hint">勾选：Issues / Pull request / Workflow run / Dependabot alert / Code scanning alert / Secret scanning alert / Installation / Installation repositories / Repository</p>
          </div>
        </details>
      </section>

      <section className="onboarding-card" aria-labelledby="gh-install-action-title">
        <h2 id="gh-install-action-title">安装到仓库</h2>
        <p className="field-hint">保存凭据后前往 GitHub 完成 App 安装；若列表中未显示，可点击「从 GitHub 同步仓库」更新授权仓库。</p>
        <div className="link-row">
          <a className="primary-button primary-button--inline" href={GITHUB_INSTALLATIONS} target="_blank" rel="noopener noreferrer" title="在新窗口打开"><ExternalLink size={14} aria-hidden="true" /> 去 GitHub 安装 / 管理 App</a>
          <a className="quiet-button" href={GITHUB_APPS_SETTINGS} target="_blank" rel="noopener noreferrer" title="在新窗口打开"><ExternalLink size={14} aria-hidden="true" /> 我的 GitHub Apps</a>
          <button className="quiet-button" type="button" disabled={syncRepos.isPending || !cfg?.app_id_configured || !cfg?.private_key_configured} onClick={() => { setSyncMessage(""); syncRepos.mutate(); }}>
            {syncRepos.isPending ? "同步中…" : "从 GitHub 同步仓库"}
          </button>
        </div>
        {syncRepos.isError ? <ApiErrorAlert error={syncRepos.error} title="同步失败" /> : null}
        {syncMessage ? <p className="success-banner mt-md" role="status">{syncMessage}</p> : null}
        <details className="collapse-section mt-md">
          <summary>安装步骤（4 步）</summary>
          <div className="collapse-body">
            <ol className="guide-steps">
              <li><strong>打开安装页</strong><span>点「去 GitHub 安装」→ 找到 App → Install</span></li>
              <li><strong>选择仓库</strong><span>All 或 Only select，保存后 GitHub 自动推送</span></li>
              <li><strong>回本页刷新</strong><span>Installation 列表出现账号，仪表盘出现仓库</span></li>
              <li><strong>结束基线</strong><span>对账成功会自动放行；也可在「设置 → 仓库与基线对账」点「立即放行」</span></li>
            </ol>
          </div>
        </details>
      </section>

      <section className="onboarding-card" aria-labelledby="gh-install-title">
        <div className="onboarding-card__header">
          <h2 id="gh-install-title">已记录的 Installation</h2>
          <div className="link-row">
            <button className="quiet-button" type="button" disabled={installations.isFetching} onClick={() => void installations.refetch()}>
              {installations.isFetching ? "刷新中…" : "刷新"}
            </button>
            <a className="quiet-button" href={GITHUB_INSTALLATIONS} target="_blank" rel="noopener noreferrer" title="在新窗口打开"><ExternalLink size={14} aria-hidden="true" /> 去 GitHub 安装</a>
          </div>
        </div>
        {installations.isError ? <ApiErrorAlert error={installations.error} title="无法加载 Installation" /> : null}
        {updateInstallationScope.isError && <ApiErrorAlert error={updateInstallationScope.error} title="无法保存模块作用域" />}
        {(() => {
          // 查询成功才渲染列表：避免非空断言，条件渲染与数据解耦。
          const items = installations.data?.items;
          if (!items || items.length === 0) {
            return (
              <EmptyState eyebrow="等待事件" title="尚未收到 Installation" description="请先在 GitHub 安装 App。" illustration="watchtower" action={<a href={GITHUB_INSTALLATIONS} target="_blank" rel="noopener noreferrer" title="在新窗口打开">去 GitHub 安装 App</a>} />
            );
          }
          return (
            <ul className="event-list">
              {items.map((inst) => (
                <li key={inst.installation_id}>
                  {inst.avatar_url && <img className="installation-avatar" src={inst.avatar_url} alt="" loading="lazy" />}
                  <span className="event-kind">{inst.account_type || "account"}</span>
                  <strong>{inst.account_login || "（未知账号）"}</strong>
                  <span className="muted">Installation {inst.installation_id > 0 ? inst.installation_id : "—"}</span>
                  <span className="muted">{inst.authorization_status === "suspended" ? "已挂起" : inst.authorized ? "已授权" : inst.current_authorization ? "未授权" : "不可用"}</span>
                  <label className="installation-scope-toggle">
                    <input type="checkbox" checked={inst.monitor_enabled} disabled={updateInstallationScope.isPending || !inst.authorized}
                      onChange={(event) => updateInstallationScope.mutate({ installationID: inst.installation_id, monitor: event.currentTarget.checked, forkSync: inst.fork_sync_enabled })} />
                    <span>仓库值守</span>
                  </label>
                  <label className="installation-scope-toggle">
                    <input type="checkbox" checked={inst.fork_sync_enabled} disabled={updateInstallationScope.isPending || !inst.authorized}
                      onChange={(event) => updateInstallationScope.mutate({ installationID: inst.installation_id, monitor: inst.monitor_enabled, forkSync: event.currentTarget.checked })} />
                    <span>上游同步</span>
                  </label>
                  {inst.installation_id > 0 ? (
                    <a className="quiet-button" href={`https://github.com/settings/installations/${inst.installation_id}`} target="_blank" rel="noopener noreferrer" title="在新窗口打开">配置</a>
                  ) : null}
                </li>
              ))}
            </ul>
          );
        })()}
      </section>

      <MonitorCleanup />

      <section className="onboarding-card channel-form" aria-labelledby="gh-external-title">
        <h2 id="gh-external-title">登记外部公开仓库</h2>
        <p className="field-hint">关注非本 App 安装范围内的<strong>公开</strong>仓（最多 20 个）。</p>
        {formMessage ? <p className="success-banner" role="status">{formMessage}</p> : null}
        <label className="field--plain">
          <span>仓库全名</span>
          <input size={24} value={externalName} onChange={(e) => setExternalName(e.target.value)} placeholder="owner/repo" autoComplete="off" />
        </label>
        <button className="primary-button primary-button--inline" type="button" disabled={addExternal.isPending || !externalName.trim()} onClick={() => { setFormMessage(""); addExternal.mutate(); }}>
          {addExternal.isPending ? "登记中…" : "添加外部仓"}
        </button>
        {addExternal.isError ? <ApiErrorAlert error={addExternal.error} title="无法添加" /> : null}
      </section>
    </>
  );
}

function buildWebhookURL(version?: { public_base_url?: string; github?: { webhook_path?: string } }): string {
  const path = version?.github?.webhook_path || "/webhooks/github";
  const base = (version?.public_base_url || (typeof window !== "undefined" ? window.location.origin : "")).replace(/\/$/, "");
  if (!base) return path;
  return `${base}${path.startsWith("/") ? path : `/${path}`}`;
}
