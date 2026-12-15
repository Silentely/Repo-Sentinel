import { useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  CheckCircle2,
  Circle,
  Copy,
  ExternalLink,
  RefreshCw,
  Rocket,
  SlidersHorizontal,
  Zap,
} from "lucide-react";

import { GithubIcon } from "../../components/github-icon";
import {
  ApiErrorAlert,
  DataTable,
  EmptyState,
  FilterToolbar,
  LoadingState,
  MetricCard,
  MetricFilterLink,
  MetricGrid,
  ModulePageHeader,
  ModuleStatusIndicator,
  ModuleTabs,
  PermissionNotice,
  ResourceCard,
  ResourceCardGrid,
  SegmentedActions,
  SemanticStatus,
  SettingsSection,
  ViewModeSwitch,
  type ViewMode,
} from "../../components/module";
import { toast } from "../../components/toast";
import { useAutoDismiss } from "../../lib/use-auto-dismiss";
import { useCopyFeedback } from "../../lib/use-copy-feedback";
import { useUrlState } from "../../lib/use-url-state";
import {
  type Installation,
  type InstallationCapabilitiesResponse,
  addExternalRepository,
  exchangeGitHubManifest,
  fetchGitHubManifest,
  getInstallationCapabilities,
  githubConfigQueryOptions,
  installationsQueryOptions,
  saveGitHubConfig,
  saveInstallationScope,
  syncInstallationRepositories,
  versionQueryOptions,
} from "./api";
import { CapabilityDrawer } from "./capability-drawer";
import {
  INSTALLATION_STATUS_MAP,
  accountTypeLabel,
  installationStatusHint,
  isOrganizationAccount,
  resolveCapabilityMatrix,
  resolveInstallationStatus,
} from "./display";
import { MonitorCleanupPanel } from "./monitor-cleanup-panel";
import "./github-app.css";

const DOCS_GITHUB_APP =
  "https://github.com/Silentely/Repo-Sentinel/blob/main/docs/deploy/docker.md#4-github-app创建表单逐项";
const GITHUB_NEW_APP = "https://github.com/settings/apps/new";
const GITHUB_APPS_SETTINGS = "https://github.com/settings/apps";
const GITHUB_INSTALLATIONS = "https://github.com/settings/installations";
const VIEW_STORAGE_KEY = "rs:github-app:view";

type AccountTypeFilter = "all" | "user" | "organization";
type StatusFilter = "all" | "active" | "attention";

const githubTabs = [
  { key: "all", label: "全部视图" },
  { key: "installations", label: "账户与治理" },
  { key: "setup", label: "凭据与向导" },
  { key: "external", label: "外部公开仓" },
] as const;
type GitHubTab = (typeof githubTabs)[number]["key"];

function parseGitHubTab(raw: string): GitHubTab {
  return githubTabs.find((tab) => tab.key === raw)?.key ?? "all";
}

function readInitialViewMode(): ViewMode {
  if (typeof window === "undefined") return "list";
  try {
    const saved = window.localStorage.getItem(VIEW_STORAGE_KEY);
    if (saved === "cards" || saved === "list") return saved;
  } catch {
    // ignore storage errors
  }
  return "list";
}

function buildWebhookURL(version?: { public_base_url?: string; github?: { webhook_path?: string } }): string {
  const path = version?.github?.webhook_path || "/webhooks/github";
  const base = (
    version?.public_base_url || (typeof window !== "undefined" ? window.location.origin : "")
  ).replace(/\/$/, "");
  if (!base) return path;
  return `${base}${path.startsWith("/") ? path : `/${path}`}`;
}

export function GitHubAppPage() {
  const queryClient = useQueryClient();
  const version = useQuery(versionQueryOptions);
  const githubConfig = useQuery(githubConfigQueryOptions);
  const installations = useQuery(installationsQueryOptions);

  const [viewMode, setViewMode] = useState<ViewMode>(readInitialViewMode);
  const [search, setSearch] = useState("");
  const [accountTypeFilter, setAccountTypeFilter] = useState<AccountTypeFilter>("all");
  const [statusFilter, setStatusFilter] = useState<StatusFilter>("all");
  const [drawerInstallationID, setDrawerInstallationID] = useState<number | null>(null);
  const [activeTab, setActiveTab] = useUrlState<GitHubTab>("tab", "all", parseGitHubTab);

  const [externalName, setExternalName] = useState("");
  const { isCopied: copiedWebhook, isFailed: copyWebhookFailed, copy: copyText } = useCopyFeedback();
  const [formMessage, setFormMessage] = useAutoDismiss();
  const [forkSyncWrite, setForkSyncWrite] = useState(false);
  const [forkSyncWorkflows, setForkSyncWorkflows] = useState(false);
  const [manifestLoading, setManifestLoading] = useState(false);
  const [manifestError, setManifestError] = useState<string | null>(null);

  const [appID, setAppID] = useState("");
  const [clientID, setClientID] = useState("");
  const [publicBaseURL, setPublicBaseURL] = useState("");
  const [privateKeyPath, setPrivateKeyPath] = useState("");
  const [privateKeyPEM, setPrivateKeyPEM] = useState("");
  const [webhookSecret, setWebhookSecret] = useState("");

  function handleViewModeChange(next: ViewMode) {
    setViewMode(next);
    try {
      window.localStorage.setItem(VIEW_STORAGE_KEY, next);
    } catch {
      // ignore storage errors
    }
  }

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
        queryClient.invalidateQueries({ queryKey: ["installations"] });
        toast.success(`GitHub App (App ID: ${res.app_id}) 已成功创建并完成自动配置！`);
      })
      .catch((err) => {
        setManifestError(err instanceof Error ? err.message : "自动兑换 GitHub App 凭据失败");
      })
      .finally(() => {
        setManifestLoading(false);
      });
  }, [queryClient]);

  const cfg = githubConfig.data;
  const webhookURL = useMemo(() => {
    if (cfg?.webhook_url) return cfg.webhook_url;
    return buildWebhookURL(version.data);
  }, [cfg?.webhook_url, version.data]);

  // 配置表单仅首次回填：避免 refetch 覆盖用户未保存编辑。
  const hydratedRef = useRef(false);
  useEffect(() => {
    if (!cfg || hydratedRef.current) return;
    hydratedRef.current = true;
    setAppID(cfg.app_id > 0 ? String(cfg.app_id) : "");
    setClientID(cfg.client_id || "");
    setPublicBaseURL(cfg.public_base_url || "");
    setPrivateKeyPath(cfg.private_key_path || "");
  }, [cfg]);

  const installationItems = useMemo(
    () => installations.data?.items ?? [],
    [installations.data?.items],
  );

  // 为每个已记录的 Installation 加载模块能力矩阵
  const capabilityQueries = useQueries({
    queries: installationItems
      .filter((inst) => inst.installation_id > 0)
      .map((inst) => ({
        queryKey: ["installation-capabilities", inst.installation_id] as const,
        queryFn: ({ signal }: { signal?: AbortSignal }) =>
          getInstallationCapabilities(inst.installation_id, signal),
        staleTime: 30_000,
        retry: false,
      })),
  });

  const capabilitiesByID = useMemo(() => {
    const map = new Map<number, InstallationCapabilitiesResponse>();
    for (const q of capabilityQueries) {
      if (q.data) {
        map.set(q.data.installation_id, q.data);
      }
    }
    return map;
  }, [capabilityQueries]);

  const activeDrawerInstallation = useMemo(
    () => installationItems.find((item) => item.installation_id === drawerInstallationID) ?? null,
    [installationItems, drawerInstallationID],
  );

  const updateInstallationScope = useMutation({
    mutationFn: ({
      installationID,
      monitor,
      forkSync,
    }: {
      installationID: number;
      monitor: boolean;
      forkSync: boolean;
    }) => saveInstallationScope(installationID, monitor, forkSync),
    onSuccess: async (_data, vars) => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["installations"] }),
        queryClient.invalidateQueries({ queryKey: ["installation-capabilities", vars.installationID] }),
      ]);
    },
  });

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
      toast.success(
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
      toast.success("GitHub 配置已保存，立即生效（无需重启）。");
      setPrivateKeyPEM("");
      setWebhookSecret("");
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["github-config"] }),
        queryClient.invalidateQueries({ queryKey: ["version"] }),
      ]);
    },
  });

  const handleManifestLaunch = async () => {
    setManifestLoading(true);
    setManifestError(null);
    try {
      const manifest = await fetchGitHubManifest({ forkSyncWrite, forkSyncWorkflows });
      const form = document.createElement("form");
      form.method = "POST";
      form.action = GITHUB_NEW_APP;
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

  const stats = useMemo(() => {
    let active = 0;
    let attention = 0;
    let orgCount = 0;
    for (const inst of installationItems) {
      const st = resolveInstallationStatus(inst);
      if (st === "active") active += 1;
      else attention += 1;
      if (isOrganizationAccount(inst.account_type)) orgCount += 1;
    }
    return {
      total: installationItems.length,
      active,
      attention,
      orgCount,
      userCount: installationItems.length - orgCount,
    };
  }, [installationItems]);

  const filteredInstallations = useMemo(() => {
    const q = search.trim().toLowerCase();
    return installationItems.filter((inst) => {
      if (accountTypeFilter === "organization" && !isOrganizationAccount(inst.account_type)) return false;
      if (accountTypeFilter === "user" && isOrganizationAccount(inst.account_type)) return false;
      const st = resolveInstallationStatus(inst);
      if (statusFilter === "active" && st !== "active") return false;
      if (statusFilter === "attention" && st === "active") return false;
      if (q) {
        const login = (inst.account_login || "").toLowerCase();
        const idStr = String(inst.installation_id);
        if (!login.includes(q) && !idStr.includes(q)) return false;
      }
      return true;
    });
  }, [installationItems, accountTypeFilter, statusFilter, search]);

  const renderScopeToggles = (inst: Installation) => {
    const st = resolveInstallationStatus(inst);
    const disabled = updateInstallationScope.isPending || !inst.authorized || st !== "active";
    return (
      <div className="gh-scope-toggles">
        <label className="gh-scope-toggle">
          <input
            type="checkbox"
            checked={inst.monitor_enabled}
            disabled={disabled}
            onChange={(event) =>
              updateInstallationScope.mutate({
                installationID: inst.installation_id,
                monitor: event.currentTarget.checked,
                forkSync: inst.fork_sync_enabled,
              })
            }
          />
          <span>仓库值守</span>
        </label>
        <label className="gh-scope-toggle">
          <input
            type="checkbox"
            checked={inst.fork_sync_enabled}
            disabled={disabled}
            onChange={(event) =>
              updateInstallationScope.mutate({
                installationID: inst.installation_id,
                monitor: inst.monitor_enabled,
                forkSync: event.currentTarget.checked,
              })
            }
          />
          <span>上游同步</span>
        </label>
      </div>
    );
  };

  const renderCapabilityMatrix = (inst: Installation) => {
    const caps = capabilitiesByID.get(inst.installation_id);
    const matrix = resolveCapabilityMatrix(inst, caps?.items);
    return (
      <div className="gh-cap-matrix" aria-label="模块能力矩阵">
        {matrix.map((chip) => (
          <span
            key={chip.key}
            className={`gh-cap-chip gh-cap-chip--${chip.state}`}
            title={`${chip.label}：${chip.reason ?? ""}`}
          >
            {chip.shortLabel}
          </span>
        ))}
      </div>
    );
  };

  return (
    <div className="rs-module rs-stack">
      <ModulePageHeader
        icon={<GithubIcon size={20} aria-hidden="true" />}
        eyebrow="系统"
        title="GitHub App"
        description="统一管理 GitHub App 凭据、个人与组织 Installation 授权、模块能力矩阵及历史值守数据治理。"
        actions={
          <div className="rs-toolbar">
            <ModuleStatusIndicator
              active={inboundReady && outboundReady}
              label={inboundReady && outboundReady ? "入站与出站就绪" : outboundReady ? "仅出站就绪" : "待完成凭据配置"}
            />
            <button
              className="quiet-button"
              type="button"
              disabled={installations.isFetching}
              onClick={() => void installations.refetch()}
            >
              <RefreshCw size={14} aria-hidden="true" />
              <span>{installations.isFetching ? "刷新中…" : "刷新"}</span>
            </button>
            <button
              className="quiet-button"
              type="button"
              disabled={syncRepos.isPending || !cfg?.app_id_configured || !cfg?.private_key_configured}
              onClick={() => {
                syncRepos.mutate();
              }}
            >
              {syncRepos.isPending ? "同步中…" : "从 GitHub 同步仓库"}
            </button>
            <a
              className="primary-button primary-button--inline"
              href={GITHUB_INSTALLATIONS}
              target="_blank"
              rel="noopener noreferrer"
              title="在新窗口打开"
            >
              <ExternalLink size={14} aria-hidden="true" />
              <span>去 GitHub 安装 / 管理 App</span>
            </a>
          </div>
        }
      />

      {githubConfig.isError ? (
        <ApiErrorAlert error={githubConfig.error} title="无法加载 GitHub 配置" />
      ) : null}
      {syncRepos.isError ? <ApiErrorAlert error={syncRepos.error} title="同步失败" /> : null}

      <MetricGrid>
        <MetricCard
          label="凭据就绪度"
          value={cfg ? `${readyCount} / ${checklist.length}` : "—"}
          caption={inboundReady && outboundReady ? "Webhook 与 API 均已就绪" : "请检查下方运行时配置"}
          rail={inboundReady && outboundReady ? "success" : "warning"}
        />
        <MetricFilterLink
          label="已连接账户"
          value={stats.total}
          caption={`个人 ${stats.userCount} · 组织 ${stats.orgCount}`}
          rail="accent"
          onClick={() => {
            setStatusFilter("all");
            if (activeTab !== "all" && activeTab !== "installations") setActiveTab("installations");
          }}
        />
        <MetricFilterLink
          label="正常授权"
          value={stats.active}
          caption="可正常执行值守与同步"
          rail="success"
          onClick={() => {
            setStatusFilter("active");
            if (activeTab !== "all" && activeTab !== "installations") setActiveTab("installations");
          }}
        />
        <MetricFilterLink
          label="异常 / 待处理"
          value={stats.attention}
          caption="已挂起、已撤权或待授权"
          rail={stats.attention > 0 ? "danger" : undefined}
          onClick={() => {
            setStatusFilter("attention");
            if (activeTab !== "all" && activeTab !== "installations") setActiveTab("installations");
          }}
        />
      </MetricGrid>

      <ModuleTabs
        items={githubTabs}
        activeKey={activeTab}
        onChange={setActiveTab}
        ariaLabel="GitHub App 页面视图"
      />

      {(activeTab === "all" || activeTab === "installations") ? (
        <>
          <section className="rs-panel rs-stack" aria-labelledby="gh-install-title">
        <div className="rs-detail-header">
          <div>
            <h2 id="gh-install-title">Installation 与模块能力矩阵</h2>
            <p className="rs-muted" style={{ fontSize: "0.82rem" }}>
              按个人与组织账户隔离普通仓库值守、Fork Sync 及子模块能力；下级模块不得绕过上层作用域与授权门控。
            </p>
          </div>
          <ViewModeSwitch value={viewMode} onChange={handleViewModeChange} ariaLabel="账户视图切换" />
        </div>

        <FilterToolbar>
          <input
            type="search"
            aria-label="搜索账户或 Installation ID"
            placeholder="搜索账户名或 Installation ID…"
            value={search}
            onChange={(e) => setSearch(e.currentTarget.value)}
            style={{ minWidth: "13rem", flex: "1 1 13rem" }}
          />
          <select
            aria-label="账户类型筛选"
            value={accountTypeFilter}
            onChange={(e) => setAccountTypeFilter(e.currentTarget.value as AccountTypeFilter)}
          >
            <option value="all">全部账户类型</option>
            <option value="user">个人账户</option>
            <option value="organization">组织账户</option>
          </select>
          <select
            aria-label="授权状态筛选"
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.currentTarget.value as StatusFilter)}
          >
            <option value="all">全部授权状态</option>
            <option value="active">仅正常授权</option>
            <option value="attention">仅异常 / 待处理</option>
          </select>
        </FilterToolbar>

        {installations.isError ? (
          <ApiErrorAlert error={installations.error} title="无法加载 Installation" />
        ) : null}
        {updateInstallationScope.isError ? (
          <ApiErrorAlert error={updateInstallationScope.error} title="无法保存模块作用域" />
        ) : null}

        {installations.isPending ? (
          <LoadingState rows={3} />
        ) : installationItems.length === 0 ? (
          <EmptyState
            eyebrow="等待事件"
            title="尚未收到 Installation"
            description="请先在 GitHub 安装 App，或点击上方「从 GitHub 同步仓库」拉取已有安装。"
            illustration="watchtower"
            action={
              <a
                href={GITHUB_INSTALLATIONS}
                target="_blank"
                rel="noopener noreferrer"
                title="在新窗口打开"
              >
                去 GitHub 安装 App
              </a>
            }
          />
        ) : filteredInstallations.length === 0 ? (
          <EmptyState
            eyebrow="无匹配结果"
            title="当前筛选条件下没有账户"
            description="尝试清空搜索关键词或切换账户类型与授权状态筛选。"
          />
        ) : viewMode === "list" ? (
          <DataTable
            ariaLabel="GitHub App Installation 账户与能力矩阵"
            head={
              <tr>
                <th>账户</th>
                <th>状态</th>
                <th>本地值守仓库</th>
                <th>上层作用域</th>
                <th>模块能力矩阵</th>
                <th>操作</th>
              </tr>
            }
          >
            {filteredInstallations.map((inst) => {
              const st = resolveInstallationStatus(inst);
              const repoCount = inst.repository_count ?? 0;
              return (
                <tr key={inst.installation_id}>
                  <td>
                    <div className="gh-account-cell">
                      {inst.avatar_url ? (
                        <img
                          className="gh-account-avatar"
                          src={inst.avatar_url}
                          alt=""
                          loading="lazy"
                        />
                      ) : (
                        <span className="gh-account-avatar gh-account-avatar--fallback" aria-hidden="true">
                          {(inst.account_login || "?").slice(0, 1).toUpperCase()}
                        </span>
                      )}
                      <div className="gh-account-meta">
                        <div className="gh-account-name-row">
                          <span className="gh-account-login">{inst.account_login || "（未知账号）"}</span>
                          <span className="gh-account-type-pill">{accountTypeLabel(inst.account_type)}</span>
                        </div>
                        <span className="rs-mono rs-muted" style={{ fontSize: "0.75rem" }}>
                          Installation #{inst.installation_id > 0 ? inst.installation_id : "—"}
                        </span>
                      </div>
                    </div>
                  </td>
                  <td>
                    <SemanticStatus value={st} statusMap={INSTALLATION_STATUS_MAP} />
                  </td>
                  <td>
                    <span className="rs-mono">{repoCount}</span>
                    {inst.discovered_forks > 0 ? (
                      <span className="rs-muted" style={{ fontSize: "0.75rem", marginLeft: "0.35rem" }}>
                        (Fork {inst.discovered_forks})
                      </span>
                    ) : null}
                  </td>
                  <td>{renderScopeToggles(inst)}</td>
                  <td>{renderCapabilityMatrix(inst)}</td>
                  <td>
                    <div className="rs-toolbar" style={{ flexWrap: "nowrap" }}>
                      <SegmentedActions
                        items={[
                          {
                            key: "capabilities",
                            label: "能力矩阵",
                            icon: <SlidersHorizontal size={13} aria-hidden="true" />,
                            disabled: inst.installation_id <= 0,
                            onClick: () => setDrawerInstallationID(inst.installation_id),
                          },
                        ]}
                      />
                      {inst.installation_id > 0 ? (
                        <a
                          className="quiet-button"
                          href={`https://github.com/settings/installations/${inst.installation_id}`}
                          target="_blank"
                          rel="noopener noreferrer"
                          title="在 GitHub 配置此 Installation"
                        >
                          <ExternalLink size={13} aria-hidden="true" />
                          <span>配置</span>
                        </a>
                      ) : null}
                    </div>
                  </td>
                </tr>
              );
            })}
          </DataTable>
        ) : (
          <ResourceCardGrid ariaLabel="GitHub App Installation 账户卡片">
            {filteredInstallations.map((inst) => {
              const st = resolveInstallationStatus(inst);
              const hint = installationStatusHint(st);
              const repoCount = inst.repository_count ?? 0;
              return (
                <ResourceCard
                  key={inst.installation_id}
                  header={
                    <div className="gh-account-cell" style={{ justifyContent: "space-between", width: "100%" }}>
                      <div className="gh-account-cell">
                        {inst.avatar_url ? (
                          <img
                            className="gh-account-avatar"
                            src={inst.avatar_url}
                            alt=""
                            loading="lazy"
                          />
                        ) : (
                          <span className="gh-account-avatar gh-account-avatar--fallback" aria-hidden="true">
                            {(inst.account_login || "?").slice(0, 1).toUpperCase()}
                          </span>
                        )}
                        <div className="gh-account-meta">
                          <div className="gh-account-name-row">
                            <span className="gh-account-login">{inst.account_login || "（未知账号）"}</span>
                            <span className="gh-account-type-pill">{accountTypeLabel(inst.account_type)}</span>
                          </div>
                          <span className="rs-mono rs-muted" style={{ fontSize: "0.75rem" }}>
                            Installation #{inst.installation_id > 0 ? inst.installation_id : "—"}
                          </span>
                        </div>
                      </div>
                      <SemanticStatus value={st} statusMap={INSTALLATION_STATUS_MAP} />
                    </div>
                  }
                  footerLeft={
                    <button
                      type="button"
                      className="quiet-button"
                      disabled={inst.installation_id <= 0}
                      onClick={() => setDrawerInstallationID(inst.installation_id)}
                    >
                      <SlidersHorizontal size={13} aria-hidden="true" />
                      <span>配置能力矩阵</span>
                    </button>
                  }
                  footerActions={
                    inst.installation_id > 0 ? (
                      <a
                        className="quiet-button"
                        href={`https://github.com/settings/installations/${inst.installation_id}`}
                        target="_blank"
                        rel="noopener noreferrer"
                        title="在 GitHub 配置此 Installation"
                      >
                        <ExternalLink size={13} aria-hidden="true" />
                        <span>GitHub 配置</span>
                      </a>
                    ) : null
                  }
                >
                  <div className="rs-stack" style={{ gap: "0.65rem" }}>
                    <div className="gh-card-stats">
                      <span>本地值守仓库：<strong className="rs-mono">{repoCount}</strong></span>
                      <span>Fork 仓库：<strong className="rs-mono">{inst.discovered_forks}</strong></span>
                    </div>
                    {hint ? <PermissionNotice tone="warning">{hint}</PermissionNotice> : null}
                    {renderScopeToggles(inst)}
                    {renderCapabilityMatrix(inst)}
                  </div>
                </ResourceCard>
              );
            })}
          </ResourceCardGrid>
        )}
          </section>

          <MonitorCleanupPanel />
        </>
      ) : null}

      {(activeTab === "all" || activeTab === "setup") ? (
        <>
          <SettingsSection legend="运行时配置">
            <p className="field-hint">
              {cfg?.note || "支持通过环境变量或下方表单配置 GitHub App 凭据，保存后安全加密入库并立即生效。"}
            </p>

        <div className="gh-manifest-box">
          <div className="gh-manifest-head">
            <div>
              <strong style={{ fontSize: "0.875rem", display: "inline-flex", alignItems: "center", gap: "0.4rem" }}>
                <Zap size={15} style={{ color: "var(--warning)" }} aria-hidden="true" />
                <span>60 秒免手填配置向导 (Manifest Flow)</span>
              </strong>
              <p className="rs-muted" style={{ marginTop: "0.2rem", fontSize: "0.78rem" }}>
                一键向 GitHub 预填全部 Webhook URL、权限与事件清单，在 GitHub 确认后自动换取并加密保存凭据。
              </p>
            </div>
            <button
              type="button"
              className="primary-button primary-button--inline"
              onClick={handleManifestLaunch}
              disabled={manifestLoading || cfg?.can_edit_in_ui === false}
              aria-label="启动 GitHub 官方向导"
            >
              <Rocket size={14} aria-hidden="true" />
              <span>{manifestLoading ? "正在启动 GitHub 向导…" : "启动 GitHub 官方向导"}</span>
            </button>
          </div>
          <label className="check-row">
            <input
              type="checkbox"
              checked={forkSyncWrite}
              disabled={manifestLoading || cfg?.can_edit_in_ui === false}
              onChange={(event) => {
                setForkSyncWrite(event.target.checked);
                if (!event.target.checked) setForkSyncWorkflows(false);
              }}
            />
            <span>授予 Fork Sync 所需的 Contents 写权限</span>
          </label>
          {forkSyncWrite ? (
            <label className="check-row">
              <input
                type="checkbox"
                checked={forkSyncWorkflows}
                disabled={manifestLoading || cfg?.can_edit_in_ui === false}
                onChange={(event) => setForkSyncWorkflows(event.target.checked)}
              />
              <span>允许同步 GitHub 工作流变更（Workflows 写权限）</span>
            </label>
          ) : null}
          {manifestError ? (
            <p style={{ fontSize: "0.75rem", color: "var(--danger)" }}>{manifestError}</p>
          ) : null}
        </div>

        <div className="form-grid">
          <label className="field--plain">
            <span>App ID {cfg?.app_id_locked ? <em className="field-lock">环境变量锁定</em> : null}</span>
            <input
              size={12}
              inputMode="numeric"
              value={appID}
              disabled={cfg?.app_id_locked}
              onChange={(e) => setAppID(e.target.value.replace(/[^\d]/g, ""))}
              placeholder="123456"
              autoComplete="off"
            />
          </label>
          <label className="field--plain">
            <span>Client ID {cfg?.client_id_locked ? <em className="field-lock">环境变量锁定</em> : null}</span>
            <input
              size={24}
              value={clientID}
              disabled={cfg?.client_id_locked}
              onChange={(e) => setClientID(e.target.value)}
              placeholder="Iv1.xxxxxxxx"
              autoComplete="off"
            />
          </label>
          <label className="field--plain field--wide">
            <span>Public Base URL {cfg?.public_base_url_locked ? <em className="field-lock">环境变量锁定</em> : null}</span>
            <input
              size={30}
              value={publicBaseURL}
              disabled={cfg?.public_base_url_locked}
              onChange={(e) => setPublicBaseURL(e.target.value)}
              placeholder="https://monitor.example.com"
              autoComplete="off"
            />
          </label>
          <label className="field--plain field--wide">
            <span>Webhook Secret {cfg?.webhook_secret_locked ? <em className="field-lock">环境变量锁定</em> : null}</span>
            <input
              size={32}
              type="password"
              value={webhookSecret}
              disabled={cfg?.webhook_secret_locked}
              onChange={(e) => setWebhookSecret(e.target.value)}
              placeholder={cfg?.webhook_secret_configured ? "已配置 · 留空保留" : "与 GitHub App Secret 相同"}
              autoComplete="off"
            />
          </label>
        </div>
        <label className="field--plain">
          <span>私钥 PEM 粘贴 {cfg?.private_key_locked ? <em className="field-lock">环境变量锁定</em> : null}</span>
          <textarea
            className="field-textarea"
            rows={5}
            value={privateKeyPEM}
            disabled={cfg?.private_key_locked}
            onChange={(e) => setPrivateKeyPEM(e.target.value)}
            placeholder={
              cfg?.private_key_configured
                ? "已配置 · 留空保留"
                : "-----BEGIN RSA PRIVATE KEY-----\n...\n-----END RSA PRIVATE KEY-----"
            }
            autoComplete="off"
            spellCheck={false}
          />
        </label>
        <label className="field--plain">
          <span>或：服务器上的私钥路径（二选一）</span>
          <input
            size={26}
            value={privateKeyPath}
            disabled={cfg?.private_key_locked || Boolean(privateKeyPEM.trim())}
            onChange={(e) => setPrivateKeyPath(e.target.value)}
            placeholder="/secrets/github-app.pem"
            autoComplete="off"
          />
        </label>
        <p className="field-hint">
          推荐直接粘贴私钥内容（安全加密存储，无需挂载宿主文件）。
          {privateKeyPEM.trim() && !cfg?.private_key_locked
            ? " 已输入私钥文本，若需改用文件路径请先清空文本框。"
            : null}
        </p>
        <div>
          <button
            className="primary-button primary-button--inline"
            type="button"
            disabled={saveConfig.isPending || cfg?.can_edit_in_ui === false}
            onClick={() => {
              saveConfig.mutate();
            }}
          >
            {saveConfig.isPending ? "保存中…" : "保存 GitHub 配置"}
          </button>
        </div>
        {saveConfig.isError ? <ApiErrorAlert error={saveConfig.error} title="保存失败" /> : null}

        <ul className="status-checklist">
          {checklist.map((item) => (
            <li key={item.label} data-ok={item.ok ? "true" : "false"}>
              {item.ok ? (
                <CheckCircle2 size={18} aria-hidden="true" />
              ) : (
                <Circle size={18} aria-hidden="true" />
              )}
              <div>
                <strong>{item.label}</strong>
                <span className="muted">
                  {item.ok ? "已配置" : "未配置"} · {item.hint}
                </span>
              </div>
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
      </SettingsSection>

      <SettingsSection legend="Webhook URL 与创建要点">
        <p className="field-hint">
          在 GitHub App 设置中填入下方 Webhook URL，Content type 选 <code>application/json</code>。
        </p>
        <div className="copy-row">
          <code className="copy-row__value">{webhookURL}</code>
          <button
            className="quiet-button"
            type="button"
            onClick={() => void copyText("webhook", webhookURL)}
            aria-live="polite"
            aria-label={
              copiedWebhook("webhook")
                ? "Webhook URL 已复制"
                : copyWebhookFailed("webhook")
                  ? "复制失败，请手动复制"
                  : "复制 Webhook URL"
            }
          >
            <Copy size={15} aria-hidden="true" />
            {copiedWebhook("webhook") ? "已复制" : copyWebhookFailed("webhook") ? "复制失败" : "复制"}
          </button>
        </div>
        <div className="link-row">
          <a className="quiet-button" href={GITHUB_NEW_APP} target="_blank" rel="noopener noreferrer" title="在新窗口打开">
            <ExternalLink size={14} aria-hidden="true" /> 创建 GitHub App
          </a>
          <a className="quiet-button" href={GITHUB_APPS_SETTINGS} target="_blank" rel="noopener noreferrer" title="在新窗口打开">
            <ExternalLink size={14} aria-hidden="true" /> 我的 GitHub Apps
          </a>
          <a className="quiet-button" href={DOCS_GITHUB_APP} target="_blank" rel="noopener noreferrer" title="在新窗口打开">
            <ExternalLink size={14} aria-hidden="true" /> 部署文档
          </a>
        </div>
        <details className="collapse-section">
          <summary>展开查看创建 GitHub App 详细填写指南</summary>
          <div className="collapse-body">
            <p className="field-hint">
              本产品<strong>不使用</strong> OAuth 登录，只用 App 私钥换 Installation Token。
            </p>
            <h3 className="section-subtitle">Webhook（必填）</h3>
            <p className="field-hint">
              Active <strong>必须勾选</strong>。URL 填上方复制框。Secret 用 <code>openssl rand -hex 32</code> 生成。
            </p>
            <h3 className="section-subtitle">Repository permissions → 监控使用 Read-only</h3>
            <p className="field-hint">
              Metadata、Contents、Issues、Pull requests、Checks、Commit statuses、Actions；安全告警按需开启 Dependabot alerts、Code scanning alerts、Secret scanning alerts。
            </p>
            <p className="field-hint">
              评论回写、Issue 标签与关闭操作需 Issues: Read and write；ChatOps 快捷批准 PR 需 Pull requests: Read and write；重跑工作流需 Actions: Read and write。修改权限后，须在安装所属账号或组织中批准新增权限，并确认目标仓库在授权范围内。
            </p>
            <h3 className="section-subtitle">Subscribe to events</h3>
            <p className="field-hint">
              勾选：Issues / Pull request / Workflow run / Dependabot alert / Code scanning alert / Secret scanning alert / Installation / Installation repositories / Repository
            </p>
          </div>
        </details>
      </SettingsSection>
        </>
      ) : null}

      {(activeTab === "all" || activeTab === "external") ? (
        <SettingsSection legend="登记外部公开仓库">
        <p className="field-hint">
          关注非本 App 安装范围内的<strong>公开</strong>仓（最多 20 个）。
        </p>
        {formMessage ? (
          <p className="success-banner" role="status">
            {formMessage}
          </p>
        ) : null}
        <label className="field--plain">
          <span>仓库全名</span>
          <input
            size={24}
            value={externalName}
            onChange={(e) => setExternalName(e.target.value)}
            placeholder="owner/repo"
            autoComplete="off"
          />
        </label>
        <div>
          <button
            className="primary-button primary-button--inline"
            type="button"
            disabled={addExternal.isPending || !externalName.trim()}
            onClick={() => {
              setFormMessage("");
              addExternal.mutate();
            }}
          >
            {addExternal.isPending ? "登记中…" : "添加外部仓"}
          </button>
        </div>
        {addExternal.isError ? <ApiErrorAlert error={addExternal.error} title="无法添加" /> : null}
        </SettingsSection>
      ) : null}

      <CapabilityDrawer
        installation={activeDrawerInstallation}
        onClose={() => setDrawerInstallationID(null)}
      />
    </div>
  );
}
