import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  History,
  RefreshCw,
  SlidersHorizontal,
  Star,
  Trash2,
} from "lucide-react";
import { Fragment, useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from "react";

import {
  ApiErrorAlert,
  ConfirmDialog,
  DataTable,
  EmptyState,
  EnableDisableButton,
  ErrorAlert,
  ExpandableTableRow,
  FilterToolbar,
  LoadingState,
  MetricFilterLink,
  MetricGrid,
  ModulePageHeader,
  ModuleStatusIndicator,
  Pagination,
  PermissionNotice,
  ResourceCard,
  ResourceCardGrid,
  SegmentedActions,
  SemanticStatus,
  ViewModeSwitch,
  type ViewMode,
} from "../../components/module";
import { RelativeTime } from "../../components/relative-time";
import { toast } from "../../components/toast";
import { toApiError } from "../../lib/api/errors";
import { useUrlState } from "../../lib/use-url-state";
import {
  deleteStarredTracker,
  listStarredTrackers,
  saveStarredReleasesConfig,
  setStarredTrackerState,
  starredReleaseEventsQueryOptions,
  starredReleasesConfigQueryOptions,
  syncStarredReleases,
  type StarredReleasesConfig,
  type StarredReleasesConfigInput,
  type StarredTrackerItem,
} from "./api";
import {
  STARRED_STATUS_MAP,
  type ReleaseRecencyFilter,
  canDeleteTracker,
  extractOwner,
  formatVersionChange,
  groupReleaseEventsByRepo,
  matchesReleaseRecency,
  releaseURL,
} from "./display";
import { StarredConfigDrawer } from "./starred-config-drawer";
import { StarredExpandedPanel } from "./starred-expanded-panel";
import "./starred-releases.css";

const VIEW_STORAGE_KEY = "reposentinel-starred-releases-view";
const TRACKERS_PER_PAGE = 20;
const STAR_SYNC_POLL_MS = 2000;
const STAR_SYNC_WAIT_MS = 90_000;

function loadViewMode(): ViewMode {
  try {
    return localStorage.getItem(VIEW_STORAGE_KEY) === "cards" ? "cards" : "list";
  } catch {
    return "list";
  }
}

function parseRecency(raw: string): ReleaseRecencyFilter {
  switch (raw) {
    case "has_release":
    case "no_release":
    case "7d":
    case "30d":
      return raw;
    default:
      return "all";
  }
}

export function StarredReleasesPage() {
  const queryClient = useQueryClient();
  const configQuery = useQuery(starredReleasesConfigQueryOptions);
  const eventsQuery = useQuery(starredReleaseEventsQueryOptions(100));

  const [pageRaw, setPageRaw] = useUrlState("page", "1");
  const page = Math.max(1, Number(pageRaw) || 1);
  const setPage = useCallback((next: number) => setPageRaw(String(Math.max(1, next))), [setPageRaw]);

  const [stateFilter, setStateFilterUrl] = useUrlState("state", "");
  const [searchQuery, setSearchQuery] = useUrlState("q", "");
  const deferredSearch = useDeferredValue(searchQuery);
  const [ownerFilter, setOwnerFilterUrl] = useUrlState("owner", "");
  const [releaseFilter, setReleaseFilterUrl] = useUrlState<ReleaseRecencyFilter>(
    "release",
    "all",
    parseRecency,
  );

  const [viewMode, setViewModeState] = useState<ViewMode>(loadViewMode);
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [activeTrackerId, setActiveTrackerId] = useState<string | null>(null);
  const [confirmDeleteTracker, setConfirmDeleteTracker] = useState<{ id: string; fullName: string } | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [nowMs] = useState(() => Date.now());

  const setViewMode = useCallback((next: ViewMode) => {
    setViewModeState(next);
    try {
      localStorage.setItem(VIEW_STORAGE_KEY, next);
    } catch {
      // 忽略隐私模式存储限制
    }
  }, []);

  const trackersQuery = useQuery({
    queryKey: ["starred-releases-trackers", page, stateFilter] as const,
    queryFn: () =>
      listStarredTrackers({
        page,
        per_page: TRACKERS_PER_PAGE,
        state: stateFilter || undefined,
      }),
    staleTime: 10_000,
  });

  const total = trackersQuery.data?.total ?? 0;
  const pageCount = Math.max(1, Math.ceil(total / TRACKERS_PER_PAGE));

  useEffect(() => {
    if (total > 0 && page > pageCount) {
      setPage(pageCount);
    }
  }, [page, pageCount, total, setPage]);

  const invalidateAll = useCallback(async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["starred-releases-config"] }),
      queryClient.invalidateQueries({ queryKey: ["starred-releases-trackers"] }),
      queryClient.invalidateQueries({ queryKey: ["starred-releases-events"] }),
    ]);
  }, [queryClient]);

  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const saveMut = useMutation({
    mutationFn: (body: StarredReleasesConfigInput) => saveStarredReleasesConfig(body),
    onSuccess: async () => {
      setSaveError(null);
      setActionError(null);
      await invalidateAll();
      setDrawerOpen(false);
      setActiveTrackerId(null);
      toast.success("Star Release 追踪配置已保存。");
    },
    onError: (err) => {
      setSaveError(toApiError(err).message);
    },
  });

  const syncMut = useMutation({
    mutationFn: async () => {
      const before =
        queryClient.getQueryData<StarredReleasesConfig>(
          starredReleasesConfigQueryOptions.queryKey,
        )?.last_star_sync_at ?? "";
      const res = await syncStarredReleases();
      if (!res.started) return { started: false as const };
      const deadline = Date.now() + STAR_SYNC_WAIT_MS;
      for (;;) {
        await new Promise((resolve) => setTimeout(resolve, STAR_SYNC_POLL_MS));
        if (!mountedRef.current) return { started: true as const, unmounted: true };
        const cfg = await queryClient.fetchQuery({
          ...starredReleasesConfigQueryOptions,
          staleTime: 0,
        });
        if ((cfg.last_star_sync_at ?? "") !== before) return { started: true as const };
        if (Date.now() >= deadline) return { started: true as const, timeout: true };
      }
    },
    onSuccess: async (res) => {
      if ("unmounted" in res && res.unmounted) return;
      await invalidateAll();
      if (!res.started) {
        toast.warning("未配置用户名，无法同步。请先在追踪配置中填写 GitHub 用户名。");
      } else if ("timeout" in res && res.timeout) {
        toast.info("同步尚未完成，追踪列表请稍后刷新查看。");
      } else {
        toast.success("Star 列表已同步，追踪列表已更新。");
      }
    },
    onError: (err) => setActionError(toApiError(err).message),
  });

  const setStateMut = useMutation({
    mutationFn: ({ id, state }: { id: string; state: "disabled" | "tracking" }) =>
      setStarredTrackerState(id, state),
    onSuccess: async (_res, vars) => {
      setActionError(null);
      await invalidateAll();
      toast.success(vars.state === "disabled" ? "已停用该仓库追踪。" : "已恢复该仓库追踪。", {
        action: {
          label: "撤销",
          onClick: async () => {
            await setStarredTrackerState(
              vars.id,
              vars.state === "disabled" ? "tracking" : "disabled",
            );
            await invalidateAll();
            toast.info("已恢复仓库追踪状态");
          },
        },
      });
    },
    onError: (err) => setActionError(toApiError(err).message),
  });

  const deleteMut = useMutation({
    mutationFn: (id: string) => deleteStarredTracker(id),
    onSuccess: async () => {
      setActionError(null);
      await invalidateAll();
      setDrawerOpen(false);
      setActiveTrackerId(null);
      toast.success("追踪记录已删除；若该仓仍被 star，下次同步会重新拉回。");
    },
    onError: (err) => setActionError(toApiError(err).message),
  });

  const rawItems = useMemo(() => trackersQuery.data?.items ?? [], [trackersQuery.data?.items]);
  const eventsByRepo = useMemo(
    () => groupReleaseEventsByRepo(eventsQuery.data?.items ?? []),
    [eventsQuery.data?.items],
  );

  // 公开仓库不依赖 Installation：账户/组织选项直接从追踪仓库 owner 提取
  const ownerOptions = useMemo(() => {
    const set = new Set<string>();
    for (const item of rawItems) {
      set.add(extractOwner(item.full_name));
    }
    if (ownerFilter) set.add(ownerFilter);
    return Array.from(set).sort((a, b) => a.localeCompare(b));
  }, [rawItems, ownerFilter]);

  const filteredItems = useMemo(() => {
    const q = deferredSearch.trim().toLowerCase();
    return rawItems.filter((item) => {
      if (ownerFilter && extractOwner(item.full_name) !== ownerFilter) return false;
      if (!matchesReleaseRecency(item, releaseFilter, nowMs)) return false;
      if (q) {
        const hay = `${item.full_name} ${item.last_release_tag ?? ""}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [rawItems, ownerFilter, releaseFilter, deferredSearch, nowMs]);

  const activeTracker = useMemo(
    () => rawItems.find((it) => it.id === activeTrackerId) ?? null,
    [rawItems, activeTrackerId],
  );

  const counts = configQuery.data?.counts;
  const aiSummaryEnabled = Boolean(configQuery.data?.ai_release_summary_enabled);
  const featureEnabled = configQuery.data?.enabled !== false;

  const handleToggleExpand = useCallback((id: string) => {
    setExpanded((prev) => ({ ...prev, [id]: !prev[id] }));
  }, []);

  const handleOpenConfig = useCallback((tracker: StarredTrackerItem | null) => {
    setSaveError(null);
    setActiveTrackerId(tracker?.id ?? null);
    setDrawerOpen(true);
  }, []);

  const handleToggleState = useCallback(
    (id: string, nextState: "disabled" | "tracking") => {
      setStateMut.mutate({ id, state: nextState });
    },
    [setStateMut],
  );

  const handleDelete = useCallback(
    (id: string, fullName: string) => {
      setConfirmDeleteTracker({ id, fullName });
    },
    [],
  );

  const handleSelectStateFilter = useCallback(
    (next: string) => {
      setStateFilterUrl(next);
      setPage(1);
    },
    [setStateFilterUrl, setPage],
  );

  const isTrackerBusy = (id: string) =>
    (setStateMut.isPending && setStateMut.variables?.id === id) ||
    (deleteMut.isPending && deleteMut.variables === id);

  const configErrStatus = configQuery.isError ? toApiError(configQuery.error).status : undefined;
  const trackersErrStatus = trackersQuery.isError
    ? toApiError(trackersQuery.error).status
    : undefined;
  const isForbidden = configErrStatus === 403 || trackersErrStatus === 403;

  return (
    <div className="sr-page">
      <ModulePageHeader
        icon={<Star size={20} />}
        eyebrow="追踪"
        title="Star Release"
        description="匿名追踪公开 Star 仓库的新版本发布，展示版本变化、AI 摘要与依赖影响。"
        actions={
          <>
            <ModuleStatusIndicator
              active={featureEnabled}
              label={
                featureEnabled
                  ? configQuery.data?.username
                    ? `追踪 @${configQuery.data.username}`
                    : "已启用（待配用户名）"
                  : "已停用"
              }
            />
            <button
              type="button"
              className="secondary-button"
              disabled={syncMut.isPending || configQuery.isError}
              aria-busy={syncMut.isPending}
              onClick={() => syncMut.mutate()}
            >
              <RefreshCw size={14} aria-hidden="true" />
              {syncMut.isPending ? "同步中…" : "立即同步 Star 列表"}
            </button>
            <button
              type="button"
              className="primary-button"
              onClick={() => handleOpenConfig(null)}
            >
              <SlidersHorizontal size={14} aria-hidden="true" /> 追踪配置
            </button>
          </>
        }
      />

      {configQuery.data?.last_star_sync_at ? (
        <div className="sr-header-meta">
          <span>
            最近 Star 同步：<RelativeTime date={configQuery.data.last_star_sync_at} />
          </span>
          <span>
            Release 轮询周期：<code>{configQuery.data.release_poll_interval}</code>
          </span>
          <span>
            AI 更新速览：{aiSummaryEnabled ? "已开启" : "未开启"}
          </span>
        </div>
      ) : null}

      {actionError ? <ErrorAlert title="Star Release 操作失败" message={actionError} /> : null}
      {isForbidden ? (
        <PermissionNotice tone="danger">
          <strong>权限不足：</strong>当前账户无权访问 Star Release 追踪数据，请联系管理员检查权限配置。
        </PermissionNotice>
      ) : null}
      {!isForbidden && configQuery.isError ? (
        <ApiErrorAlert error={configQuery.error} title="无法加载 Star Release 配置" />
      ) : null}
      {!isForbidden && trackersQuery.isError ? (
        <ApiErrorAlert error={trackersQuery.error} title="无法加载追踪仓库列表" />
      ) : null}

      {!featureEnabled && !configQuery.isLoading ? (
        <PermissionNotice tone="warning">
          <span>
            <strong>Star Release 追踪已停用：</strong>当前模块不会自动轮询新版本。
          </span>
          <button
            type="button"
            className="secondary-button"
            onClick={() => handleOpenConfig(null)}
          >
            打开追踪配置
          </button>
        </PermissionNotice>
      ) : null}

      <MetricGrid>
        <MetricFilterLink
          label="追踪中"
          value={counts?.tracking ?? 0}
          rail="success"
          caption={stateFilter === "tracking" ? "已选中 · 点击取消筛选" : "正常按 ETag 轮询最新 Release"}
          onClick={() => handleSelectStateFilter(stateFilter === "tracking" ? "" : "tracking")}
        />
        <MetricFilterLink
          label="无 Release"
          value={counts?.inactive ?? 0}
          caption={stateFilter === "inactive" ? "已选中 · 点击取消筛选" : "仓库暂未发布正式 Release"}
          onClick={() => handleSelectStateFilter(stateFilter === "inactive" ? "" : "inactive")}
        />
        <MetricFilterLink
          label="已停用"
          value={counts?.disabled ?? 0}
          caption={stateFilter === "disabled" ? "已选中 · 点击取消筛选" : "已手动暂停追踪，可随时恢复"}
          onClick={() => handleSelectStateFilter(stateFilter === "disabled" ? "" : "disabled")}
        />
        <MetricFilterLink
          label="不可用"
          value={counts?.unavailable ?? 0}
          rail="danger"
          caption={stateFilter === "unavailable" ? "已选中 · 点击取消筛选" : "仓库已删除、转私有或不可访问"}
          onClick={() =>
            handleSelectStateFilter(stateFilter === "unavailable" ? "" : "unavailable")
          }
        />
      </MetricGrid>

      <FilterToolbar>
        <input
          type="search"
          aria-label="搜索追踪仓库"
          placeholder="搜索仓库名或 Release 版本号…"
          value={searchQuery}
          onChange={(e) => setSearchQuery(e.target.value)}
        />
        <select
          aria-label="按账户或组织筛选"
          value={ownerFilter}
          onChange={(e) => setOwnerFilterUrl(e.target.value)}
        >
          <option value="">全部账户/组织</option>
          {ownerOptions.map((owner) => (
            <option key={owner} value={owner}>
              {owner}
            </option>
          ))}
        </select>

        <select
          aria-label="按追踪状态筛选"
          value={stateFilter}
          onChange={(e) => handleSelectStateFilter(e.target.value)}
        >
          <option value="">全部状态</option>
          <option value="tracking">追踪中</option>
          <option value="inactive">无 Release</option>
          <option value="disabled">已停用</option>
          <option value="unavailable">不可用</option>
        </select>

        <select
          aria-label="按最近 Release 筛选"
          value={releaseFilter}
          onChange={(e) => setReleaseFilterUrl(parseRecency(e.target.value))}
        >
          <option value="all">全部 Release</option>
          <option value="has_release">已有 Release</option>
          <option value="no_release">暂无 Release</option>
          <option value="7d">近 7 天发布</option>
          <option value="30d">近 30 天发布</option>
        </select>

        <ViewModeSwitch value={viewMode} onChange={setViewMode} />
      </FilterToolbar>

      {trackersQuery.isLoading ? (
        <LoadingState rows={6} />
      ) : !trackersQuery.isError && filteredItems.length === 0 ? (
        <EmptyState
          title="暂无匹配的追踪仓库"
          description={
            rawItems.length === 0
              ? "保存 GitHub 用户名并点击「立即同步 Star 列表」后，公开 Star 仓库会出现在这里。"
              : "当前筛选条件下没有匹配结果，可调整搜索词或筛选条件。"
          }
          action={
            rawItems.length === 0 ? (
              <button
                type="button"
                className="primary-button"
                onClick={() => handleOpenConfig(null)}
              >
                配置 GitHub 用户名
              </button>
            ) : (
              <button
                type="button"
                className="secondary-button"
                onClick={() => {
                  setSearchQuery("");
                  setOwnerFilterUrl("");
                  setReleaseFilterUrl("all");
                  handleSelectStateFilter("");
                }}
              >
                重置筛选
              </button>
            )
          }
        />
      ) : !trackersQuery.isError && viewMode === "list" ? (
        <DataTable
          ariaLabel="Star Release 追踪仓库列表"
          head={
            <tr>
              <th>仓库</th>
              <th>追踪状态</th>
              <th>最近 Release / 版本变化</th>
              <th>AI 摘要 / 依赖影响</th>
              <th>最近检查</th>
              <th>操作</th>
            </tr>
          }
        >
            {filteredItems.map((item) => {
              const isExpanded = Boolean(expanded[item.id]);
              const history = eventsByRepo.get(item.full_name) ?? [];
              const latestEvent = history[0];
              const versionChange = formatVersionChange(history, item.last_release_tag);
              const busy = isTrackerBusy(item.id);
              const isDisabledLike =
                item.state === "disabled" || item.state === "unavailable";

              return (
                <Fragment key={item.id}>
                  <tr>
                    <td>
                      <div className="sr-repo-cell">
                        <button
                          type="button"
                          className="sr-expand-btn"
                          aria-expanded={isExpanded}
                          aria-label={isExpanded ? `收起 ${item.full_name} 版本历史` : `展开 ${item.full_name} 版本历史`}
                          onClick={() => handleToggleExpand(item.id)}
                        >
                          {isExpanded ? (
                            <ChevronDown size={15} aria-hidden="true" />
                          ) : (
                            <ChevronRight size={15} aria-hidden="true" />
                          )}
                        </button>
                        <div className="sr-repo-info">
                          <a
                            className="sr-repo-link"
                            href={releaseURL(item.full_name, item.last_release_tag)}
                            target="_blank"
                            rel="noopener noreferrer"
                            title={item.full_name}
                          >
                            <span className="sr-repo-name">{item.full_name}</span>
                            <ExternalLink size={12} aria-hidden="true" />
                          </a>
                          <span className="sr-repo-owner">
                            公开仓库 · {extractOwner(item.full_name)}
                          </span>
                        </div>
                      </div>
                    </td>
                    <td>
                      <SemanticStatus value={item.state} statusMap={STARRED_STATUS_MAP} />
                    </td>
                    <td>
                      <div className="sr-release-cell">
                        <span
                          className={
                            versionChange.isUpgrade
                              ? "sr-version-tag sr-version-tag--upgrade"
                              : "sr-version-tag"
                          }
                          title={versionChange.label}
                        >
                          {versionChange.label}
                        </span>
                        <span className="rs-muted" style={{ fontSize: "0.78rem" }}>
                          {item.last_release_published_at ? (
                            <RelativeTime date={item.last_release_published_at} />
                          ) : (
                            "无数据"
                          )}
                        </span>
                      </div>
                    </td>
                    <td>
                      <div className="sr-insight-cell">
                        <span
                          className="sr-insight-text"
                          title={
                            latestEvent?.aiSummary ||
                            (aiSummaryEnabled ? "无数据" : "未开启 AI 摘要")
                          }
                        >
                          {latestEvent?.aiSummary ||
                            (aiSummaryEnabled ? "无数据" : "未开启 AI 摘要")}
                        </span>
                        <div className="sr-impact-badges">
                          {latestEvent?.hasBreakingChanges ? (
                            <span className="sr-badge sr-badge--danger">
                              <AlertTriangle size={11} aria-hidden="true" /> 破坏性变更
                            </span>
                          ) : null}
                          {latestEvent && latestEvent.impactedRepos.length > 0 ? (
                            <span className="sr-badge sr-badge--warning">
                              影响 {latestEvent.impactedRepos.length} 仓
                            </span>
                          ) : !latestEvent?.hasBreakingChanges ? (
                            <span className="sr-badge">依赖影响：无数据</span>
                          ) : null}
                        </div>
                      </div>
                    </td>
                    <td>
                      <span className="rs-muted" style={{ fontSize: "0.82rem", whiteSpace: "nowrap" }}>
                        {item.last_poll_at ? (
                          <RelativeTime date={item.last_poll_at} />
                        ) : (
                          "未检查"
                        )}
                      </span>
                    </td>
                    <td>
                      <div className="sr-actions-cell">
                        <EnableDisableButton
                          variant="icon"
                          disabledState={isDisabledLike}
                          pending={busy}
                          enableLabel="恢复追踪"
                          disableLabel="停用追踪"
                          ariaLabel={
                            isDisabledLike
                              ? `恢复追踪 ${item.full_name}`
                              : `停用追踪 ${item.full_name}`
                          }
                          onToggle={() =>
                            handleToggleState(item.id, isDisabledLike ? "tracking" : "disabled")
                          }
                        />
                        <SegmentedActions
                          items={[
                            {
                              key: "history",
                              label: "历史",
                              icon: <History size={12} aria-hidden="true" />,
                              accent: isExpanded,
                              onClick: () => handleToggleExpand(item.id),
                            },
                            {
                              key: "config",
                              label: "配置",
                              icon: <SlidersHorizontal size={12} aria-hidden="true" />,
                              onClick: () => handleOpenConfig(item),
                            },
                          ]}
                        />
                        {canDeleteTracker(item) ? (
                          <button
                            type="button"
                            className="quiet-button quiet-button--compact"
                            disabled={busy}
                            aria-label={`删除 ${item.full_name}`}
                            title="删除追踪记录"
                            onClick={() => handleDelete(item.id, item.full_name)}
                          >
                            <Trash2 size={13} aria-hidden="true" />
                          </button>
                        ) : null}
                      </div>
                    </td>
                  </tr>
                  {isExpanded ? (
                    <ExpandableTableRow colSpan={6}>
                      <StarredExpandedPanel
                        item={item}
                        history={history}
                        aiSummaryEnabled={aiSummaryEnabled}
                      />
                    </ExpandableTableRow>
                  ) : null}
                </Fragment>
              );
            })}
        </DataTable>
      ) : !trackersQuery.isError ? (
        <ResourceCardGrid ariaLabel="Star Release 追踪仓库卡片视图">
          {filteredItems.map((item) => {
            const isExpanded = Boolean(expanded[item.id]);
            const history = eventsByRepo.get(item.full_name) ?? [];
            const latestEvent = history[0];
            const versionChange = formatVersionChange(history, item.last_release_tag);
            const busy = isTrackerBusy(item.id);
            const isDisabledLike =
              item.state === "disabled" || item.state === "unavailable";

            return (
              <ResourceCard
                key={item.id}
                disabled={isDisabledLike}
                header={
                  <>
                    <div className="sr-repo-info">
                      <a
                        className="sr-repo-link"
                        href={releaseURL(item.full_name, item.last_release_tag)}
                        target="_blank"
                        rel="noopener noreferrer"
                        title={item.full_name}
                      >
                        <span className="sr-repo-name">{item.full_name}</span>
                        <ExternalLink size={12} aria-hidden="true" />
                      </a>
                      <span className="sr-repo-owner">
                        公开仓库 · {extractOwner(item.full_name)}
                      </span>
                    </div>
                    <SemanticStatus value={item.state} statusMap={STARRED_STATUS_MAP} />
                  </>
                }
                footerLeft={
                  <EnableDisableButton
                    variant="icon"
                    disabledState={isDisabledLike}
                    pending={busy}
                    enableLabel="恢复追踪"
                    disableLabel="停用追踪"
                    ariaLabel={
                      isDisabledLike
                        ? `恢复追踪 ${item.full_name}`
                        : `停用追踪 ${item.full_name}`
                    }
                    onToggle={() =>
                      handleToggleState(item.id, isDisabledLike ? "tracking" : "disabled")
                    }
                  />
                }
                footerActions={
                  <div className="sr-actions-cell">
                    <SegmentedActions
                      items={[
                        {
                          key: "history",
                          label: isExpanded ? "收起历史" : "版本历史",
                          icon: <History size={12} aria-hidden="true" />,
                          accent: isExpanded,
                          onClick: () => handleToggleExpand(item.id),
                        },
                        {
                          key: "config",
                          label: "配置",
                          icon: <SlidersHorizontal size={12} aria-hidden="true" />,
                          onClick: () => handleOpenConfig(item),
                        },
                      ]}
                    />
                    {canDeleteTracker(item) ? (
                      <button
                        type="button"
                        className="quiet-button quiet-button--compact"
                        disabled={busy}
                        aria-label={`删除 ${item.full_name}`}
                        onClick={() => handleDelete(item.id, item.full_name)}
                      >
                        <Trash2 size={13} aria-hidden="true" />
                      </button>
                    ) : null}
                  </div>
                }
              >
                <div className="sr-card-meta">
                  <div className="sr-card-meta__item">
                    <span className="sr-card-meta__label">最近 Release / 版本变化</span>
                    <span className="sr-card-meta__value rs-mono" title={versionChange.label}>
                      {versionChange.label}
                    </span>
                  </div>
                  <div className="sr-card-meta__item">
                    <span className="sr-card-meta__label">最近检查</span>
                    <span className="sr-card-meta__value">
                      {item.last_poll_at ? <RelativeTime date={item.last_poll_at} /> : "未检查"}
                    </span>
                  </div>
                  <div className="sr-card-meta__item">
                    <span className="sr-card-meta__label">AI 摘要</span>
                    <span className="sr-card-meta__value">
                      {latestEvent?.aiSummary ||
                        (aiSummaryEnabled ? "无数据" : "未开启 AI 摘要")}
                    </span>
                  </div>
                  <div className="sr-card-meta__item">
                    <span className="sr-card-meta__label">依赖影响</span>
                    <span className="sr-card-meta__value">
                      {latestEvent?.hasBreakingChanges
                        ? "含破坏性变更"
                        : latestEvent && latestEvent.impactedRepos.length > 0
                          ? `影响 ${latestEvent.impactedRepos.length} 个仓库`
                          : "无数据"}
                    </span>
                  </div>
                </div>

                {isExpanded ? (
                  <StarredExpandedPanel
                    item={item}
                    history={history}
                    aiSummaryEnabled={aiSummaryEnabled}
                  />
                ) : null}
              </ResourceCard>
            );
          })}
        </ResourceCardGrid>
      ) : null}

      {total > TRACKERS_PER_PAGE ? (
        <Pagination
          page={page}
          total={total}
          size={TRACKERS_PER_PAGE}
          setPage={setPage}
        />
      ) : null}

      <StarredConfigDrawer
        open={drawerOpen}
        config={configQuery.data}
        activeTracker={activeTracker}
        saving={saveMut.isPending}
        trackerBusy={activeTracker ? isTrackerBusy(activeTracker.id) : false}
        saveError={saveError}
        onClose={() => {
          setDrawerOpen(false);
          setActiveTrackerId(null);
          setSaveError(null);
        }}
        onSave={(body) => saveMut.mutate(body)}
        onToggleTracker={handleToggleState}
        onDeleteTracker={handleDelete}
      />

      <ConfirmDialog
        open={confirmDeleteTracker !== null}
        title="删除追踪记录"
        message={
          confirmDeleteTracker
            ? `确定删除追踪记录「${confirmDeleteTracker.fullName}」？删除后若该仓仍被 star，下次同步会重新拉回。`
            : ""
        }
        confirmLabel="删除"
        busyLabel="删除中…"
        danger
        busy={deleteMut.isPending}
        onConfirm={async () => {
          if (!confirmDeleteTracker) return;
          await deleteMut.mutateAsync(confirmDeleteTracker.id);
          setConfirmDeleteTracker(null);
        }}
        onCancel={() => setConfirmDeleteTracker(null)}
      />
    </div>
  );
}
