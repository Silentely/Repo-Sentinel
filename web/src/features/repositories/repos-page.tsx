import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  ChevronDown,
  ChevronRight,
  ExternalLink,
  FolderGit2,
  Lock,
  RefreshCw,
  SlidersHorizontal,
} from "lucide-react";
import { Fragment, useDeferredValue, useMemo, useState } from "react";

import {
  AccountSelector,
  DataTable,
  EmptyState,
  EnableDisableButton,
  ErrorAlert,
  ExpandableTableRow,
  FilterToolbar,
  MetricFilterLink,
  MetricGrid,
  ModulePageHeader,
  ModuleStatusIndicator,
  Pagination,
  ResourceCard,
  ResourceCardGrid,
  SegmentedActions,
  SemanticStatus,
  ViewModeSwitch,
  type ViewMode,
} from "../../components/module";
import { QueryGate } from "../../components/query-gate";
import { RelativeTime } from "../../components/relative-time";
import { toast } from "../../components/toast";
import { toApiError } from "../../lib/api/errors";
import { repoDisplayName } from "../../lib/format";
import { useUrlState } from "../../lib/use-url-state";
import {
  type Installation,
  type InstallationCapabilitiesResponse,
  type Repository,
  type RepositorySettings,
  deleteRepository,
  getInstallationCapabilities,
  installationsQueryOptions,
  reconcileRepository,
  repositoriesQueryOptions,
  settingsQueryOptions,
  updateRepositorySettings,
} from "./api";
import {
  REPO_STATUS_MAP,
  resolveRepoCapabilities,
  resolveRepoSemanticStatus,
} from "./display";
import { RepoConfigDrawer } from "./repo-config-drawer";
import { RepoExpandedPanel } from "./repo-expanded-panel";
import "./repositories.css";

const VIEW_STORAGE_KEY = "reposentinel-repos-view";
const PAGE_SIZE = 20;

type StatusFilter =
  | "active_scope"
  | "healthy"
  | "attention"
  | "disabled_or_archived"
  | "disabled"
  | "archived"
  | "all";

type SortKey = "name" | "last_synced" | "updated";

function loadViewMode(): ViewMode {
  try {
    return localStorage.getItem(VIEW_STORAGE_KEY) === "cards" ? "cards" : "list";
  } catch {
    return "list";
  }
}

export function ReposPage() {
  const queryClient = useQueryClient();
  const reposQuery = useQuery(repositoriesQueryOptions);
  const settingsQuery = useQuery(settingsQueryOptions);
  const installationsQuery = useQuery(installationsQueryOptions);

  // 保持 ?archived=1 向后兼容
  const [archivedParam, setArchivedParam] = useUrlState("archived", "");
  const [search, setSearch] = useState("");
  const deferredSearch = useDeferredValue(search);
  const [accountFilter, setAccountFilter] = useState("");
  const [statusFilter, setStatusFilterState] = useState<StatusFilter>(() =>
    archivedParam === "1" ? "archived" : "active_scope",
  );
  const [sort, setSort] = useState<SortKey>("name");
  const [page, setPage] = useState(1);
  const [viewMode, setViewModeState] = useState<ViewMode>(loadViewMode);
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [editingRepoId, setEditingRepoId] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [savingId, setSavingId] = useState<string | null>(null);
  const [reconcilingId, setReconcilingId] = useState<string | null>(null);
  const [deletingId, setDeletingId] = useState<string | null>(null);

  const effectiveStatusFilter: StatusFilter =
    archivedParam === "1" ? "archived" : statusFilter;

  function setStatusFilter(next: StatusFilter) {
    setStatusFilterState(next);
    if (next === "archived") {
      setArchivedParam("1");
    } else if (archivedParam === "1") {
      setArchivedParam("");
    }
    setPage(1);
  }

  function setViewMode(next: ViewMode) {
    setViewModeState(next);
    try {
      localStorage.setItem(VIEW_STORAGE_KEY, next);
    } catch {
      // ignore storage errors in restricted environments
    }
  }

  const installations = useMemo(
    () => installationsQuery.data?.items ?? [],
    [installationsQuery.data?.items],
  );
  const installationById = useMemo(() => {
    const map = new Map<string, Installation>();
    for (const inst of installations) {
      map.set(String(inst.installation_id), inst);
      if (inst.id) map.set(inst.id, inst);
    }
    return map;
  }, [installations]);

  // 按已加载的 installation 并发查询账户级模块能力矩阵（只读）
  const capabilityQueries = useQueries({
    queries: installations.map((inst) => ({
      queryKey: ["installation-capabilities", inst.installation_id] as const,
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        getInstallationCapabilities(inst.installation_id, signal),
      staleTime: 30_000,
      retry: false,
    })),
  });

  const capabilitiesByInstallationId = useMemo(() => {
    const map = new Map<number, InstallationCapabilitiesResponse>();
    for (const q of capabilityQueries) {
      if (q.data) {
        map.set(q.data.installation_id, q.data);
      }
    }
    return map;
  }, [capabilityQueries]);

  const invalidateAfterMutation = async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["repositories"] }),
      queryClient.invalidateQueries({ queryKey: ["dashboard"] }),
      queryClient.invalidateQueries({ queryKey: ["work-items"] }),
      queryClient.invalidateQueries({ queryKey: ["workflow-runs"] }),
      queryClient.invalidateQueries({ queryKey: ["security-alerts"] }),
    ]);
  };

  const updateSettingsMutation = useMutation({
    mutationFn: async ({ id, settings }: { id: string; settings: RepositorySettings }) => {
      setActionError(null);
      setSavingId(id);
      return updateRepositorySettings(id, settings);
    },
    onSettled: () => setSavingId(null),
    onSuccess: invalidateAfterMutation,
  });

  const reconcileMutation = useMutation({
    mutationFn: async (id: string) => {
      setActionError(null);
      setReconcilingId(id);
      return reconcileRepository(id);
    },
    onSettled: () => setReconcilingId(null),
    onSuccess: async () => {
      await invalidateAfterMutation();
      toast.success("已触发仓库对账同步");
    },
    onError: (error) => {
      setActionError(toApiError(error).message || "触发同步失败");
    },
  });

  const deleteMutation = useMutation({
    mutationFn: async (id: string) => {
      setActionError(null);
      setDeletingId(id);
      return deleteRepository(id);
    },
    onSettled: () => setDeletingId(null),
    onSuccess: async () => {
      await invalidateAfterMutation();
      toast.success("已彻底删除本地仓库数据");
    },
    onError: (error) => {
      setActionError(toApiError(error).message || "删除仓库失败");
    },
  });

  const allRepos = useMemo(
    () => reposQuery.data?.items ?? [],
    [reposQuery.data?.items],
  );

  // 构建账户筛选选项
  const accountOptions = useMemo(() => {
    const seen = new Map<string, string>();
    for (const inst of installations) {
      const key = `inst:${inst.installation_id}`;
      const suffix = inst.account_type === "Organization" ? "（组织）" : "（个人）";
      seen.set(key, `${inst.account_login}${suffix}`);
    }
    let hasExternal = false;
    for (const repo of allRepos) {
      if (repo.type === "external_public") {
        hasExternal = true;
      } else if (!repo.installation_id && repo.owner) {
        const key = `owner:${repo.owner}`;
        if (!seen.has(key)) {
          seen.set(key, repo.owner);
        }
      }
    }
    const options = Array.from(seen.entries()).map(([value, label]) => ({
      value,
      label,
    }));
    if (hasExternal) {
      options.push({ value: "external", label: "外部公开仓" });
    }
    return options;
  }, [installations, allRepos]);

  // 计算总览指标
  const metrics = useMemo(() => {
    let activeTotal = 0;
    let healthyCount = 0;
    let attentionCount = 0;
    let disabledOrArchivedCount = 0;

    for (const repo of allRepos) {
      const inst = repo.installation_id ? installationById.get(repo.installation_id) : undefined;
      const semantic = resolveRepoSemanticStatus(repo, inst);
      if (repo.is_archived) {
        disabledOrArchivedCount += 1;
        continue;
      }
      activeTotal += 1;
      if (semantic === "healthy") {
        healthyCount += 1;
      } else if (semantic === "disabled") {
        disabledOrArchivedCount += 1;
      } else {
        attentionCount += 1;
      }
    }

    return {
      activeTotal,
      healthyCount,
      attentionCount,
      disabledOrArchivedCount,
    };
  }, [allRepos, installationById]);

  // 过滤 + 排序
  const filteredRepos = useMemo(() => {
    const needle = deferredSearch.trim().toLowerCase();
    const list = allRepos.filter((repo) => {
      const inst = repo.installation_id ? installationById.get(repo.installation_id) : undefined;
      const semantic = resolveRepoSemanticStatus(repo, inst);

      if (effectiveStatusFilter === "active_scope" && repo.is_archived) {
        return false;
      }
      if (effectiveStatusFilter === "archived" && !repo.is_archived) {
        return false;
      }
      if (effectiveStatusFilter === "healthy" && (repo.is_archived || semantic !== "healthy")) {
        return false;
      }
      if (
        effectiveStatusFilter === "attention" &&
        (repo.is_archived || semantic === "healthy" || semantic === "disabled")
      ) {
        return false;
      }
      if (
        effectiveStatusFilter === "disabled_or_archived" &&
        !repo.is_archived &&
        semantic !== "disabled"
      ) {
        return false;
      }
      if (effectiveStatusFilter === "disabled" && (repo.is_archived || semantic !== "disabled")) {
        return false;
      }

      if (accountFilter) {
        if (accountFilter === "external") {
          if (repo.type !== "external_public") return false;
        } else if (accountFilter.startsWith("inst:")) {
          const targetInst = accountFilter.slice(5);
          const installationID = inst ? String(inst.installation_id) : repo.installation_id;
          if (installationID !== targetInst) return false;
        } else if (accountFilter.startsWith("owner:")) {
          const targetOwner = accountFilter.slice(6);
          if (repo.owner !== targetOwner) return false;
        }
      }

      if (needle) {
        const hay = `${repo.full_name} ${repo.owner} ${repo.name} ${repo.default_branch ?? ""}`.toLowerCase();
        if (!hay.includes(needle)) return false;
      }

      return true;
    });

    list.sort((a, b) => {
      if (sort === "last_synced") {
        const ta = a.last_synced_at ? Date.parse(a.last_synced_at) : 0;
        const tb = b.last_synced_at ? Date.parse(b.last_synced_at) : 0;
        return tb - ta;
      }
      if (sort === "updated") {
        return Date.parse(b.updated_at || "") - Date.parse(a.updated_at || "");
      }
      return (a.full_name || a.name).localeCompare(b.full_name || b.name);
    });

    return list;
  }, [allRepos, installationById, effectiveStatusFilter, accountFilter, deferredSearch, sort]);

  const total = filteredRepos.length;
  const maxPage = Math.max(1, Math.ceil(total / PAGE_SIZE));
  const safePage = Math.min(page, maxPage);
  const pageRepos = filteredRepos.slice((safePage - 1) * PAGE_SIZE, safePage * PAGE_SIZE);

  const editingRepo = useMemo(
    () => (editingRepoId ? allRepos.find((r) => r.id === editingRepoId) ?? null : null),
    [allRepos, editingRepoId],
  );
  const editingInstallation = editingRepo?.installation_id
    ? installationById.get(editingRepo.installation_id)
    : undefined;

  const hasActiveFilters = Boolean(
    search || accountFilter || effectiveStatusFilter !== "active_scope" || sort !== "name",
  );

  function resetFilters() {
    setSearch("");
    setAccountFilter("");
    setStatusFilter("active_scope");
    setSort("name");
    setPage(1);
  }

  async function handleQuickToggle(repo: Repository) {
    const repoName = repo.full_name || repo.name;
    try {
      if (repo.is_archived) {
        await updateSettingsMutation.mutateAsync({
          id: repo.id,
          settings: { is_archived: false, monitor_enabled: true },
        });
        toast.success(`已恢复 ${repoName} 监控`, {
          action: {
            label: "撤销",
            onClick: async () => {
              await updateSettingsMutation.mutateAsync({
                id: repo.id,
                settings: { is_archived: true, monitor_enabled: false },
              });
              toast.info(`已撤销对 ${repoName} 的恢复`);
            },
          },
        });
      } else {
        const nextEnabled = !repo.monitor_enabled;
        await updateSettingsMutation.mutateAsync({
          id: repo.id,
          settings: { monitor_enabled: nextEnabled },
        });
        toast.success(nextEnabled ? `已恢复 ${repoName} 监控` : `已停用 ${repoName} 监控`, {
          action: {
            label: "撤销",
            onClick: async () => {
              await updateSettingsMutation.mutateAsync({
                id: repo.id,
                settings: { monitor_enabled: !nextEnabled },
              });
              toast.info(`已恢复 ${repoName} 先前监控状态`);
            },
          },
        });
      }
    } catch (error) {
      setActionError(toApiError(error).message || "更新仓库状态失败");
    }
  }

  return (
    <section className="rs-module rs-stack repos-page">
      <ModulePageHeader
        icon={<FolderGit2 size={20} />}
        eyebrow="REPOSITORIES"
        title="仓库管理"
        description="统一管理仓库监控开关、账户级模块能力与同步状态；点击配置可在右侧抽屉调整子能力。"
        actions={
          <>
            <ModuleStatusIndicator
              active={metrics.healthyCount > 0}
              label={`监控中 ${metrics.healthyCount} / ${metrics.activeTotal}`}
            />
            <button
              type="button"
              className="quiet-button"
              onClick={() => reposQuery.refetch()}
              disabled={reposQuery.isFetching}
            >
              <RefreshCw size={14} aria-hidden="true" /> 刷新
            </button>
            <Link to="/github" className="secondary-button">
              GitHub App
            </Link>
          </>
        }
      />

      <MetricGrid>
        <MetricFilterLink
          label="未归档仓库"
          value={metrics.activeTotal}
          caption="点击查看全部未归档"
          rail="accent"
          onClick={() => setStatusFilter("active_scope")}
        />
        <MetricFilterLink
          label="正常监控"
          value={metrics.healthyCount}
          caption="同步正常且监控开启"
          rail="success"
          onClick={() => setStatusFilter("healthy")}
        />
        <MetricFilterLink
          label="待关注 / 异常"
          value={metrics.attentionCount}
          caption="运行中、未检查或权限/同步异常"
          rail={metrics.attentionCount > 0 ? "warning" : "info"}
          onClick={() => setStatusFilter("attention")}
        />
        <MetricFilterLink
          label="已停用 / 归档"
          value={metrics.disabledOrArchivedCount}
          caption="监控关闭或本系统归档"
          rail="info"
          onClick={() => setStatusFilter("disabled_or_archived")}
        />
      </MetricGrid>

      {actionError ? <ErrorAlert title="操作失败" message={actionError} /> : null}

      <FilterToolbar>
        <input
          type="text"
          aria-label="搜索仓库"
          placeholder="搜索仓库名、Owner 或分支…"
          value={search}
          onChange={(e) => {
            setSearch(e.target.value);
            setPage(1);
          }}
        />
        <AccountSelector
          value={accountFilter}
          onChange={(next) => {
            setAccountFilter(next);
            setPage(1);
          }}
          options={accountOptions}
        />
        <select
          aria-label="状态筛选"
          value={effectiveStatusFilter}
          onChange={(e) => setStatusFilter(e.target.value as StatusFilter)}
        >
          <option value="active_scope">未归档（默认）</option>
          <option value="healthy">正常监控</option>
          <option value="attention">待关注 / 异常</option>
          <option value="disabled_or_archived">已停用 / 归档</option>
          <option value="disabled">已停用</option>
          <option value="archived">本系统已归档</option>
          <option value="all">全部仓库（含归档）</option>
        </select>
        <select
          aria-label="排序方式"
          value={sort}
          onChange={(e) => {
            setSort(e.target.value as SortKey);
            setPage(1);
          }}
        >
          <option value="name">按名称排序</option>
          <option value="last_synced">按最近同步</option>
          <option value="updated">按最近更新</option>
        </select>
        {hasActiveFilters ? (
          <button type="button" className="quiet-button" onClick={resetFilters}>
            重置筛选
          </button>
        ) : null}
        <ViewModeSwitch value={viewMode} onChange={setViewMode} />
      </FilterToolbar>

      <QueryGate
        query={reposQuery}
        errorTitle="无法加载仓库列表"
        isEmpty={pageRepos.length === 0}
        emptyState={
          <EmptyState
            illustration={effectiveStatusFilter === "archived" ? "campfire" : "watchtower"}
            title={
              hasActiveFilters
                ? "没有匹配当前筛选条件的仓库"
                : effectiveStatusFilter === "archived"
                  ? "没有本系统归档的仓库"
                  : "暂无关注的仓库"
            }
            description={
              hasActiveFilters
                ? "尝试调整搜索关键词、账户或状态筛选条件。"
                : "安装 GitHub App 后仓库会自动出现；也可在 GitHub 页登记外部公开仓。"
            }
            action={
              hasActiveFilters ? (
                <button type="button" className="secondary-button" onClick={resetFilters}>
                  重置筛选
                </button>
              ) : (
                <Link to="/github" className="secondary-button">
                  打开 GitHub App 页
                </Link>
              )
            }
          />
        }
      >
        {viewMode === "cards" ? (
          <ResourceCardGrid ariaLabel="仓库卡片列表">
            {pageRepos.map((repo) => {
              const inst = repo.installation_id
                ? installationById.get(repo.installation_id)
                : undefined;
              const instCaps = inst ? capabilitiesByInstallationId.get(inst.installation_id) : undefined;
              const semanticStatus = resolveRepoSemanticStatus(repo, inst);
              const capabilities = resolveRepoCapabilities(
                repo,
                settingsQuery.data,
                inst,
                instCaps,
              );
              const isDisabledState = repo.is_archived || !repo.monitor_enabled;
              const isExpanded = Boolean(expanded[repo.id]);

              return (
                <ResourceCard
                  key={repo.id}
                  disabled={isDisabledState}
                  header={
                    <>
                      <div style={{ minWidth: 0 }}>
                        <a
                          className="repos-repo-link"
                          href={repo.html_url || `https://github.com/${repo.full_name}`}
                          target="_blank"
                          rel="noreferrer"
                          title={repoDisplayName(repo)}
                        >
                          {repoDisplayName(repo)}
                          <ExternalLink size={12} aria-hidden="true" />
                        </a>
                        <div className="rs-muted" style={{ fontSize: "var(--text-xs)", marginTop: "0.2rem" }}>
                          {inst
                            ? `${inst.account_login} · ${inst.account_type === "Organization" ? "组织" : "个人"}`
                            : repo.type === "external_public"
                              ? "外部公开仓"
                              : repo.owner}
                          {repo.default_branch ? ` · ${repo.default_branch}` : ""}
                        </div>
                      </div>
                      <SemanticStatus value={semanticStatus} statusMap={REPO_STATUS_MAP} />
                    </>
                  }
                  badges={
                    <>
                      {capabilities.map((cap) => (
                        <span
                          key={cap.key}
                          className="repos-cap-pill"
                          data-state={cap.state}
                          title={`${cap.label}：${cap.reason ?? ""}`}
                        >
                          {cap.shortLabel}
                        </span>
                      ))}
                    </>
                  }
                  footerLeft={
                    <span className="rs-muted" style={{ fontSize: "var(--text-xs)" }}>
                      {repo.last_synced_at ? (
                        <RelativeTime date={repo.last_synced_at} prefix="同步于 " />
                      ) : (
                        "尚未同步"
                      )}
                    </span>
                  }
                  footerActions={
                    <>
                      <button
                        type="button"
                        className="quiet-button"
                        aria-expanded={isExpanded}
                        onClick={() =>
                          setExpanded((prev) => ({ ...prev, [repo.id]: !prev[repo.id] }))
                        }
                      >
                        {isExpanded ? "收起" : "详情"}
                      </button>
                      <button
                        type="button"
                        className="quiet-button"
                        onClick={() => setEditingRepoId(repo.id)}
                      >
                        <SlidersHorizontal size={13} aria-hidden="true" /> 配置
                      </button>
                      <EnableDisableButton
                        disabledState={isDisabledState}
                        pending={savingId === repo.id}
                        enableLabel="恢复"
                        disableLabel="停用"
                        onToggle={() => handleQuickToggle(repo)}
                      />
                    </>
                  }
                >
                  {isExpanded ? (
                    <RepoExpandedPanel
                      repo={repo}
                      installation={inst}
                      capabilities={capabilities}
                    />
                  ) : null}
                </ResourceCard>
              );
            })}
          </ResourceCardGrid>
        ) : (
          <DataTable
            ariaLabel="仓库列表"
            tableClassName="repos-table"
            head={
              <tr>
                <th>仓库</th>
                <th>所属账户</th>
                <th>状态</th>
                <th>模块能力</th>
                <th>最近同步</th>
                <th className="repos-cell-actions">操作</th>
              </tr>
            }
          >
            {pageRepos.map((repo) => {
              const inst = repo.installation_id
                ? installationById.get(repo.installation_id)
                : undefined;
              const instCaps = inst ? capabilitiesByInstallationId.get(inst.installation_id) : undefined;
              const semanticStatus = resolveRepoSemanticStatus(repo, inst);
              const capabilities = resolveRepoCapabilities(
                repo,
                settingsQuery.data,
                inst,
                instCaps,
              );
              const isDisabledState = repo.is_archived || !repo.monitor_enabled;
              const isExpanded = Boolean(expanded[repo.id]);

              return (
                <Fragment key={repo.id}>
                  <tr data-disabled={isDisabledState ? "true" : undefined}>
                    <td className="repos-cell-repo" data-label="仓库">
                      <div className="repos-repo-head">
                        <button
                          type="button"
                          className="repos-expand-btn"
                          aria-label={isExpanded ? `收起 ${repo.full_name} 详情` : `展开 ${repo.full_name} 详情`}
                          aria-expanded={isExpanded}
                          onClick={() =>
                            setExpanded((prev) => ({ ...prev, [repo.id]: !prev[repo.id] }))
                          }
                        >
                          {isExpanded ? (
                            <ChevronDown size={14} aria-hidden="true" />
                          ) : (
                            <ChevronRight size={14} aria-hidden="true" />
                          )}
                        </button>
                        <a
                          className="repos-repo-link"
                          href={repo.html_url || `https://github.com/${repo.full_name}`}
                          target="_blank"
                          rel="noreferrer"
                          title={repoDisplayName(repo)}
                        >
                          {repoDisplayName(repo)}
                        </a>
                      </div>
                      <div className="repos-repo-meta">
                        {repo.is_private ? (
                          <span className="repos-meta-tag">
                            <Lock size={11} aria-hidden="true" /> 私有
                          </span>
                        ) : null}
                        {repo.type === "external_public" ? (
                          <span className="repos-meta-tag">外部公开</span>
                        ) : null}
                        {repo.default_branch ? (
                          <span className="repos-meta-tag rs-mono">{repo.default_branch}</span>
                        ) : null}
                        {repo.is_archived ? (
                          <span className="repos-meta-tag">本系统已归档</span>
                        ) : null}
                      </div>
                    </td>

                    <td className="repos-cell-account" data-label="所属账户">
                      <span>{inst?.account_login ?? repo.owner}</span>
                      <small>
                        {inst
                          ? inst.account_type === "Organization"
                            ? "组织"
                            : "个人"
                          : repo.type === "external_public"
                            ? "外部"
                            : "未知"}
                      </small>
                    </td>

                    <td className="repos-cell-status" data-label="状态">
                      <SemanticStatus value={semanticStatus} statusMap={REPO_STATUS_MAP} />
                      {repo.last_sync_error_code ? (
                        <small className="repos-error-hint" title={repo.last_sync_error_code}>
                          {repo.last_sync_error_code}
                        </small>
                      ) : null}
                    </td>

                    <td data-label="模块能力">
                      <div className="repos-cap-list">
                        {capabilities.map((cap) => (
                          <span
                            key={cap.key}
                            className="repos-cap-pill"
                            data-state={cap.state}
                            title={`${cap.label}：${cap.reason ?? ""}`}
                          >
                            {cap.shortLabel}
                          </span>
                        ))}
                      </div>
                    </td>

                    <td className="rs-mono repos-cell-time" data-label="最近同步">
                      {repo.last_synced_at ? (
                        <RelativeTime date={repo.last_synced_at} />
                      ) : (
                        "—"
                      )}
                    </td>

                    <td className="repos-cell-actions" data-label="操作">
                      <div className="repos-row-actions">
                        <SegmentedActions
                          items={[
                            {
                              key: "sync",
                              label: reconcilingId === repo.id ? "同步中" : "同步",
                              icon: <RefreshCw size={13} aria-hidden="true" />,
                              disabled: isDisabledState || reconcilingId === repo.id,
                              title: "立即触发一次仓库对账同步",
                              onClick: () => reconcileMutation.mutate(repo.id),
                            },
                            {
                              key: "config",
                              label: "配置",
                              icon: <SlidersHorizontal size={13} aria-hidden="true" />,
                              onClick: () => setEditingRepoId(repo.id),
                            },
                          ]}
                        />
                        <EnableDisableButton
                          disabledState={isDisabledState}
                          pending={savingId === repo.id}
                          variant="icon"
                          enableLabel="恢复监控"
                          disableLabel="停用监控"
                          ariaLabel={
                            isDisabledState
                              ? `恢复 ${repo.full_name} 监控`
                              : `停用 ${repo.full_name} 监控`
                          }
                          onToggle={() => handleQuickToggle(repo)}
                        />
                      </div>
                    </td>
                  </tr>
                  {isExpanded ? (
                    <ExpandableTableRow colSpan={6}>
                      <RepoExpandedPanel
                        repo={repo}
                        installation={inst}
                        capabilities={capabilities}
                      />
                    </ExpandableTableRow>
                  ) : null}
                </Fragment>
              );
            })}
          </DataTable>
        )}
      </QueryGate>

      {total > PAGE_SIZE ? (
        <Pagination
          page={safePage}
          total={total}
          size={PAGE_SIZE}
          setPage={setPage}
          ariaLabel="仓库分页"
        />
      ) : null}

      <RepoConfigDrawer
        repo={editingRepo}
        installation={editingInstallation}
        globalSettings={settingsQuery.data}
        saving={Boolean(editingRepo && savingId === editingRepo.id)}
        deleting={Boolean(editingRepo && deletingId === editingRepo.id)}
        onClose={() => setEditingRepoId(null)}
        onSave={async (id, nextSettings) => {
          await updateSettingsMutation.mutateAsync({ id, settings: nextSettings });
          toast.success("仓库配置已保存");
        }}
        onDelete={async (id) => {
          await deleteMutation.mutateAsync(id);
        }}
      />
    </section>
  );
}
