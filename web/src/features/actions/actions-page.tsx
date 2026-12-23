import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  Archive,
  ArchiveRestore,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  PanelRightOpen,
  PlayCircle,
  RefreshCw,
} from "lucide-react";
import { Fragment, useCallback, useMemo, useState } from "react";

import {
  AccountSelector,
  DataTable,
  EmptyState,
  ErrorAlert,
  ExpandableTableRow,
  FilterToolbar,
  MetricCard,
  MetricFilterLink,
  MetricGrid,
  ModulePageHeader,
  ModuleStatusIndicator,
  Pagination,
  RepositorySelector,
  SegmentedActions,
  SemanticStatus,
  buildDrawerNavigation,
} from "../../components/module";
import { QueryGate } from "../../components/query-gate";
import { RelativeTime } from "../../components/relative-time";
import { toast } from "../../components/toast";
import { toApiError } from "../../lib/api/errors";
import { useUrlState } from "../../lib/use-url-state";
import { ListFooter } from "../monitor/components/list-primitives";
import { FeatureGuard } from "../monitor/list-shared";
import { ActionDetailDrawer } from "./action-detail-drawer";
import { ActionExpandedPanel } from "./action-expanded-panel";
import {
  type Installation,
  type Repository,
  type WorkflowRun,
  actionsInsightsQueryOptions,
  installationsQueryOptions,
  repositoriesQueryOptions,
  setWorkflowRunIgnored,
  useWorkflowRunsList,
} from "./api";
import {
  ACTION_STATUS_MAP,
  type TimeRangeFilter,
  computeActionsMetrics,
  formatDurationSeconds,
  isWithinTimeRange,
  resolveActionAccount,
  resolveActionSemanticStatus,
  resolveFailureAttribution,
  resolveRetryLabel,
  resolveRunDurationSeconds,
} from "./display";
import "./actions.css";

const PAGE_SIZE = 20;

type StatusFilter = "all" | "failure" | "success" | "in_progress" | "cancelled" | "ignored";

function parseStatusFilter(raw: string): StatusFilter {
  switch (raw) {
    case "failure":
    case "success":
    case "in_progress":
    case "cancelled":
    case "ignored":
      return raw;
    default:
      return "all";
  }
}

function parseTimeRange(raw: string): TimeRangeFilter {
  switch (raw) {
    case "24h":
    case "7d":
    case "30d":
      return raw;
    default:
      return "";
  }
}

function parsePage(raw: string): number {
  const n = Number.parseInt(raw, 10);
  return Number.isFinite(n) && n >= 1 ? n : 1;
}

function ActionsWorkspace() {
  const queryClient = useQueryClient();

  const [searchQuery, setSearchQuery] = useUrlState("q", "");
  const [repoId, setRepoId] = useUrlState("repo", "");
  const [accountFilter, setAccountFilter] = useUrlState("account", "");
  const [workflowFilter, setWorkflowFilter] = useUrlState("workflow", "");
  const [statusFilter, setStatusFilterUrl] = useUrlState<StatusFilter>(
    "status",
    "all",
    parseStatusFilter,
  );
  const [timeRange, setTimeRangeUrl] = useUrlState<TimeRangeFilter>(
    "range",
    "",
    parseTimeRange,
  );
  const [pageStr, setPageStr] = useUrlState("page", "1");
  const page = parsePage(pageStr);
  const setPage = useCallback(
    (next: number) => setPageStr(String(Math.max(1, next))),
    [setPageStr],
  );

  const [nowMs] = useState(() => Date.now());
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [detailRunId, setDetailRunId] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [busyIgnoreId, setBusyIgnoreId] = useState<string | null>(null);

  const reposQuery = useQuery(repositoriesQueryOptions);
  const installationsQuery = useQuery(installationsQueryOptions);
  const { q: runsQuery, items: rawRuns, total: loadedScopeTotal } = useWorkflowRunsList(repoId);
  const insightsQuery = useQuery(actionsInsightsQueryOptions(repoId));

  const allRepos = useMemo(
    () => reposQuery.data?.items ?? [],
    [reposQuery.data?.items],
  );
  const activeRepos = useMemo(
    () => allRepos.filter((r) => !r.is_archived),
    [allRepos],
  );
  const installations = useMemo(
    () => installationsQuery.data?.items ?? [],
    [installationsQuery.data?.items],
  );

  const repoById = useMemo(() => {
    const map = new Map<string, Repository>();
    for (const r of allRepos) map.set(r.id, r);
    return map;
  }, [allRepos]);

  const installationById = useMemo(() => {
    const map = new Map<string, Installation>();
    for (const inst of installations) map.set(String(inst.installation_id), inst);
    return map;
  }, [installations]);

  const accountOptions = useMemo(() => {
    const map = new Map<string, { value: string; label: string }>();
    for (const inst of installations) {
      const key = `inst:${inst.installation_id}`;
      map.set(key, {
        value: key,
        label: `${inst.account_login} (${inst.account_type === "Organization" ? "组织" : "个人"})`,
      });
    }
    for (const run of rawRuns) {
      const info = resolveActionAccount(run, repoById, installationById);
      if (!map.has(info.key)) {
        map.set(info.key, {
          value: info.key,
          label: `${info.label} (${info.kindLabel})`,
        });
      }
    }
    return Array.from(map.values());
  }, [installations, rawRuns, repoById, installationById]);

  const repositoryOptions = useMemo(
    () =>
      activeRepos.map((r) => ({
        value: r.id,
        label: r.full_name,
      })),
    [activeRepos],
  );

  const workflowOptions = useMemo(() => {
    const set = new Set<string>();
    for (const run of rawRuns) {
      const name = (run.workflow_name || "").trim();
      if (name) set.add(name);
    }
    return Array.from(set).sort((a, b) => a.localeCompare(b));
  }, [rawRuns]);

  // 作用域过滤（不含状态筛选）：总览指标与表格共用同一数据源，保证指标点击与列表结果严格一致。
  const scopedRuns = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return rawRuns.filter((run) => {
      if (accountFilter) {
        const info = resolveActionAccount(run, repoById, installationById);
        if (info.key !== accountFilter) return false;
      }
      if (workflowFilter) {
        if ((run.workflow_name || "").trim() !== workflowFilter) return false;
      }
      if (timeRange && !isWithinTimeRange(run, timeRange, nowMs)) {
        return false;
      }
      if (q) {
        const haystack = [
          run.workflow_name,
          run.repository_full_name,
          run.head_branch,
          run.actor,
          run.event,
          String(run.run_number ?? ""),
        ]
          .filter(Boolean)
          .join(" ")
          .toLowerCase();
        if (!haystack.includes(q)) return false;
      }
      return true;
    });
  }, [rawRuns, accountFilter, workflowFilter, timeRange, nowMs, searchQuery, repoById, installationById]);

  const metrics = useMemo(() => computeActionsMetrics(scopedRuns), [scopedRuns]);

  // 状态过滤后的最终展示列表
  const filteredRuns = useMemo(() => {
    return scopedRuns.filter((run) => {
      const st = resolveActionSemanticStatus(run);
      if (statusFilter === "ignored") return st === "ignored";
      if (st === "ignored") return false;
      if (statusFilter === "all") return true;
      if (statusFilter === "in_progress") return st === "in_progress" || st === "queued";
      return st === statusFilter;
    });
  }, [scopedRuns, statusFilter]);

  const totalPages = Math.max(1, Math.ceil(filteredRuns.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);
  const pagedRuns = useMemo(() => {
    const start = (safePage - 1) * PAGE_SIZE;
    return filteredRuns.slice(start, start + PAGE_SIZE);
  }, [filteredRuns, safePage]);

  // 近期耗时趋势（基于当前 scopedRuns 中非忽略且有真实耗时的记录，按时间正序最多 16 条）
  const trendRuns = useMemo(() => {
    const withDur = scopedRuns
      .filter((r) => !r.ignored)
      .map((r) => ({ run: r, duration: resolveRunDurationSeconds(r) }))
      .filter((item): item is { run: WorkflowRun; duration: number } => item.duration !== null);
    const recent = withDur.slice(0, 16).reverse();
    const maxDur = recent.reduce((m, item) => Math.max(m, item.duration), 1);
    return { items: recent, maxDur };
  }, [scopedRuns]);

  // 当前作用域下的 Top 需关注工作流
  const topFailingWorkflows = useMemo(() => {
    const map = new Map<string, { name: string; total: number; failed: number }>();
    for (const run of scopedRuns) {
      if (run.ignored) continue;
      const name = (run.workflow_name || "").trim() || "未命名工作流";
      const cur = map.get(name) ?? { name, total: 0, failed: 0 };
      cur.total++;
      if (resolveActionSemanticStatus(run) === "failure") {
        cur.failed++;
      }
      map.set(name, cur);
    }
    return Array.from(map.values())
      .filter((w) => w.failed > 0)
      .sort((a, b) => b.failed - a.failed || b.failed / b.total - a.failed / a.total)
      .slice(0, 5);
  }, [scopedRuns]);

  const ignoreMutation = useMutation({
    mutationFn: async ({ id, ignored }: { id: string; ignored: boolean }) => {
      setBusyIgnoreId(id);
      setActionError(null);
      await setWorkflowRunIgnored(id, ignored);
    },
    onSuccess: (_res, vars) => {
      void queryClient.invalidateQueries({ queryKey: ["workflow-runs"] });
      void queryClient.invalidateQueries({ queryKey: ["actions-insights"] });
      toast.success(vars.ignored ? "已忽略该运行记录" : "已恢复显示该运行记录", {
        action: {
          label: "撤销",
          onClick: async () => {
            await setWorkflowRunIgnored(vars.id, !vars.ignored);
            await Promise.all([
              queryClient.invalidateQueries({ queryKey: ["workflow-runs"] }),
              queryClient.invalidateQueries({ queryKey: ["actions-insights"] }),
            ]);
            toast.info("已恢复运行记录状态");
          },
        },
      });
    },
    onError: (err) => {
      setActionError(toApiError(err).message);
    },
    onSettled: () => {
      setBusyIgnoreId(null);
    },
  });

  const handleStatusChange = useCallback(
    (next: StatusFilter) => {
      setStatusFilterUrl(next);
      setPage(1);
    },
    [setStatusFilterUrl, setPage],
  );

  const handleClearFilters = useCallback(() => {
    setSearchQuery("");
    setRepoId("");
    setAccountFilter("");
    setWorkflowFilter("");
    setStatusFilterUrl("all");
    setTimeRangeUrl("");
    setPage(1);
  }, [
    setSearchQuery,
    setRepoId,
    setAccountFilter,
    setWorkflowFilter,
    setStatusFilterUrl,
    setTimeRangeUrl,
    setPage,
  ]);

  const filtersActive =
    searchQuery.trim() !== "" ||
    repoId !== "" ||
    accountFilter !== "" ||
    workflowFilter !== "" ||
    statusFilter !== "all" ||
    timeRange !== "";

  const detailRun = useMemo(
    () => rawRuns.find((r) => r.id === detailRunId) ?? null,
    [rawRuns, detailRunId],
  );
  const detailAccount = useMemo(
    () => (detailRun ? resolveActionAccount(detailRun, repoById, installationById) : null),
    [detailRun, repoById, installationById],
  );

  const handleRefresh = () => {
    void runsQuery.refetch();
    void insightsQuery.refetch();
  };

  return (
    <div className="actions-page rs-module-page">
      <ModulePageHeader
        icon={<PlayCircle size={20} aria-hidden="true" />}
        title="Actions"
        actions={
          <>
            <ModuleStatusIndicator
              active={metrics.total > 0 && metrics.failed === 0}
              label={
                metrics.failed > 0
                  ? `${metrics.failed} 次失败待关注`
                  : metrics.total > 0
                    ? "CI 运行正常"
                    : "暂无运行记录"
              }
            />
            <button
              type="button"
              className="secondary-button"
              onClick={handleRefresh}
              disabled={runsQuery.isFetching}
            >
              <RefreshCw size={14} aria-hidden="true" />
              刷新
            </button>
            <Link to="/github" className="secondary-button">
              GitHub App 权限
            </Link>
          </>
        }
      />

      {runsQuery.hasNextPage ? (
        <p className="rs-muted">指标和筛选结果基于已加载记录，更多记录可在列表底部加载。</p>
      ) : null}
      <MetricGrid>
        <MetricFilterLink
          label="全部运行"
          value={metrics.total}
          caption={metrics.retryRuns > 0 ? `含 ${metrics.retryRuns} 次重试` : undefined}
          rail="info"
          active={statusFilter === "all"}
          onClick={() => handleStatusChange("all")}
        />
        <MetricFilterLink
          label="失败运行"
          value={metrics.failed}
          rail={metrics.failed > 0 ? "danger" : undefined}
          active={statusFilter === "failure"}
          onClick={() => handleStatusChange("failure")}
        />
        <MetricFilterLink
          label="成功运行"
          value={metrics.success}
          caption={
            metrics.successRate !== null
              ? `成功率 ${metrics.successRate.toFixed(1)}%`
              : undefined
          }
          rail="success"
          active={statusFilter === "success"}
          onClick={() => handleStatusChange("success")}
        />
        <MetricFilterLink
          label="运行中 / 排队"
          value={metrics.inProgress}
          caption={metrics.cancelled > 0 ? `已取消 ${metrics.cancelled} 次` : undefined}
          rail={metrics.inProgress > 0 ? "info" : undefined}
          active={statusFilter === "in_progress"}
          onClick={() => handleStatusChange("in_progress")}
        />
        <MetricCard
          label="平均 / P95 耗时"
          value={
            metrics.avgDurationSeconds !== null
              ? formatDurationSeconds(metrics.avgDurationSeconds)
              : "—"
          }
          caption={
            metrics.p95DurationSeconds !== null
              ? `P95 ${formatDurationSeconds(metrics.p95DurationSeconds)} · ${metrics.durationSampleCount} 样本`
              : undefined
          }
        />
      </MetricGrid>

      <div className="actions-insights-grid">
        <section className="actions-panel" aria-label="执行耗时趋势">
          <div className="actions-panel__head">
            <h3 className="actions-panel__title">近期执行耗时趋势</h3>
            <span className="actions-panel__meta">
              {trendRuns.items.length > 0
                ? `最近 ${trendRuns.items.length} 次有效耗时 · 峰值 ${formatDurationSeconds(trendRuns.maxDur)}`
                : "无数据"}
            </span>
          </div>
          {trendRuns.items.length > 0 ? (
            <>
              <div className="actions-trend-bars" role="list" aria-label="耗时柱状图">
                {trendRuns.items.map(({ run, duration }) => {
                  const st = resolveActionSemanticStatus(run);
                  const heightPct = Math.max(8, Math.round((duration / trendRuns.maxDur) * 100));
                  const barTone =
                    st === "success"
                      ? "success"
                      : st === "failure"
                        ? "failure"
                        : st === "cancelled"
                          ? "cancelled"
                          : "neutral";
                  return (
                    <button
                      key={run.id}
                      type="button"
                      className="actions-trend-bar-btn"
                      title={`${run.workflow_name || "workflow"} #${run.run_number} · ${formatDurationSeconds(duration)} (${ACTION_STATUS_MAP[st].label})`}
                      onClick={() => setDetailRunId(run.id)}
                    >
                      <span
                        className={`actions-trend-bar actions-trend-bar--${barTone}`}
                        style={{ height: `${heightPct}%` }}
                      />
                    </button>
                  );
                })}
              </div>
              <div className="actions-trend-legend">
                <span>点击柱条可查看对应运行详情</span>
                <span>
                  {insightsQuery.data && insightsQuery.data.total_runs > 0
                    ? `全局中位耗时 ${formatDurationSeconds(insightsQuery.data.median_duration_seconds)}`
                    : `当前样本 ${metrics.durationSampleCount} 条`}
                </span>
              </div>
            </>
          ) : (
            <p className="actions-panel__empty">
              无数据：当前筛选范围内尚无同时包含开始与完成时间的运行记录。
            </p>
          )}
        </section>

        <section className="actions-panel" aria-label="高频失败工作流">
          <div className="actions-panel__head">
            <h3 className="actions-panel__title">需关注工作流</h3>
            <span className="actions-panel__meta">
              {topFailingWorkflows.length > 0
                ? `共 ${topFailingWorkflows.length} 个存在失败`
                : "无失败记录"}
            </span>
          </div>
          {topFailingWorkflows.length > 0 ? (
            <ul className="actions-failing-list">
              {topFailingWorkflows.map((wf) => {
                const failRate = Math.round((wf.failed / wf.total) * 100);
                return (
                  <li key={wf.name} className="actions-failing-item">
                    <button
                      type="button"
                      className="actions-failing-btn"
                      title={`筛选工作流：${wf.name}`}
                      onClick={() => {
                        setWorkflowFilter(wf.name);
                        setStatusFilterUrl("failure");
                        setPage(1);
                      }}
                    >
                      <span className="actions-failing-name">{wf.name}</span>
                    </button>
                    <span className="actions-failing-stat">
                      {wf.failed}/{wf.total} 失败 ({failRate}%)
                    </span>
                  </li>
                );
              })}
            </ul>
          ) : (
            <p className="actions-panel__empty">
              当前筛选范围内暂无失败工作流。
            </p>
          )}
        </section>
      </div>

      <FilterToolbar>
        <input
          type="search"
          aria-label="搜索 Actions 运行"
          placeholder="搜索工作流、仓库、分支、触发者或 Run #…"
          value={searchQuery}
          onChange={(e) => {
            setSearchQuery(e.target.value);
            setPage(1);
          }}
        />
        <AccountSelector
          value={accountFilter}
          onChange={(v) => {
            setAccountFilter(v);
            setPage(1);
          }}
          options={accountOptions}
        />
        <RepositorySelector
          value={repoId}
          onChange={(v) => {
            setRepoId(v);
            setPage(1);
          }}
          options={repositoryOptions}
        />
        <select
          aria-label="筛选 Workflow"
          value={workflowFilter}
          onChange={(e) => {
            setWorkflowFilter(e.target.value);
            setPage(1);
          }}
        >
          <option value="">全部 Workflow</option>
          {workflowOptions.map((name) => (
            <option key={name} value={name}>
              {name}
            </option>
          ))}
        </select>
        <select
          aria-label="筛选运行状态"
          value={statusFilter}
          onChange={(e) => handleStatusChange(parseStatusFilter(e.target.value))}
        >
          <option value="all">全部状态</option>
          <option value="failure">失败</option>
          <option value="success">成功</option>
          <option value="in_progress">运行中 / 排队</option>
          <option value="cancelled">已取消</option>
          <option value="ignored">已忽略 ({metrics.ignored})</option>
        </select>
        <select
          aria-label="筛选时间范围"
          value={timeRange}
          onChange={(e) => {
            setTimeRangeUrl(parseTimeRange(e.target.value));
            setPage(1);
          }}
        >
          <option value="">全部时间</option>
          <option value="24h">近 24 小时</option>
          <option value="7d">近 7 天</option>
          <option value="30d">近 30 天</option>
        </select>
        {filtersActive ? (
          <button
            type="button"
            className="secondary-button"
            onClick={handleClearFilters}
          >
            清除筛选
          </button>
        ) : null}
      </FilterToolbar>

      {actionError ? <ErrorAlert title="操作失败" message={actionError} /> : null}

      <QueryGate
        query={{ ...runsQuery, isError: runsQuery.isError && !runsQuery.isFetchNextPageError }}
        isEmpty={filteredRuns.length === 0}
        emptyState={
          <EmptyState
            illustration={filtersActive ? "clearing" : "watchtower"}
            title={
              filtersActive
                ? "没有符合筛选条件的 Actions 运行"
                : "暂无 Actions 运行记录"
            }
            description={
              filtersActive
                ? "可尝试放宽搜索词、状态或时间范围后重试。"
                : "常见原因：① GitHub App 未授予 Actions 只读权限；② 未订阅 workflow_run 事件；③ 仓库尚未对账同步。"
            }
            action={
              filtersActive ? (
                <button
                  type="button"
                  className="primary-button"
                  onClick={handleClearFilters}
                >
                  清除筛选
                </button>
              ) : (
                <Link to="/github">检查 GitHub App 权限</Link>
              )
            }
            actionArrow={!filtersActive}
          />
        }
      >
        <>
          <DataTable
              ariaLabel="Actions 运行历史"
              tableClassName="actions-table"
              head={
                <tr>
                  <th>Workflow / Run</th>
                  <th>仓库 / 账户</th>
                  <th>状态与归因</th>
                  <th>耗时</th>
                  <th>重试</th>
                  <th>开始时间</th>
                  <th>操作</th>
                </tr>
              }
            >
              {pagedRuns.map((run) => {
                const wfName = (run.workflow_name || "").trim() || "未命名工作流";
                const statusKey = resolveActionSemanticStatus(run);
                const statusSpec = ACTION_STATUS_MAP[statusKey];
                const attribution = resolveFailureAttribution(run);
                const duration = resolveRunDurationSeconds(run);
                const account = resolveActionAccount(run, repoById, installationById);
                const isExpanded = Boolean(expanded[run.id]);
                const isRetried = Boolean(run.run_attempt && run.run_attempt > 1);

                return (
                  <Fragment key={run.id}>
                    <tr>
                      <td className="actions-cell-workflow">
                        <div className="actions-workflow-row">
                          <button
                            type="button"
                            className="actions-expand-btn"
                            aria-expanded={isExpanded}
                            aria-label={isExpanded ? "收起运行详情" : "展开运行详情"}
                            onClick={() =>
                              setExpanded((prev) => ({
                                ...prev,
                                [run.id]: !prev[run.id],
                              }))
                            }
                          >
                            {isExpanded ? (
                              <ChevronDown size={14} aria-hidden="true" />
                            ) : (
                              <ChevronRight size={14} aria-hidden="true" />
                            )}
                          </button>
                          <button
                            type="button"
                            className="actions-workflow-btn"
                            title={`${wfName} #${run.run_number ?? 0}`}
                            onClick={() => setDetailRunId(run.id)}
                          >
                            <span className="actions-workflow-name">{wfName}</span>
                            <span className="actions-run-number">#{run.run_number ?? 0}</span>
                          </button>
                        </div>
                        <div className="actions-submeta">
                          <span className="actions-chip" title={run.head_branch || "—"}>
                            {run.head_branch || "—"}
                          </span>
                          {run.event ? (
                            <span className="actions-chip">{run.event}</span>
                          ) : null}
                        </div>
                      </td>
                      <td className="actions-cell-repo">
                        <span
                          className="actions-repo-name"
                          title={run.repository_full_name || "未知仓库"}
                        >
                          {run.repository_full_name || "未知仓库"}
                        </span>
                        <span className="actions-account-sub">
                          {account.label} · {account.kindLabel}
                        </span>
                      </td>
                      <td className="actions-cell-nowrap">
                        <SemanticStatus tone={statusSpec.tone} label={statusSpec.label} />
                        {attribution ? (
                          <span className="actions-account-sub">{attribution.label}</span>
                        ) : null}
                      </td>
                      <td className="actions-cell-nowrap">
                        <span className="actions-duration">
                          {formatDurationSeconds(duration)}
                        </span>
                      </td>
                      <td className="actions-cell-nowrap">
                        <span
                          className={`actions-retry${isRetried ? " actions-retry--retried" : ""}`}
                        >
                          {resolveRetryLabel(run)}
                        </span>
                      </td>
                      <td className="actions-cell-nowrap">
                        {run.run_started_at ? (
                          <RelativeTime date={run.run_started_at} />
                        ) : (
                          <span className="actions-account-sub">无数据</span>
                        )}
                      </td>
                      <td className="actions-cell-nowrap">
                        <SegmentedActions
                          items={[
                            {
                              key: "detail",
                              label: "详情",
                              icon: <PanelRightOpen size={13} aria-hidden="true" />,
                              onClick: () => setDetailRunId(run.id),
                            },
                            {
                              key: "ignore",
                              label: run.ignored ? "恢复" : "忽略",
                              icon: run.ignored ? (
                                <ArchiveRestore size={13} aria-hidden="true" />
                              ) : (
                                <Archive size={13} aria-hidden="true" />
                              ),
                              disabled: busyIgnoreId === run.id,
                              onClick: () =>
                                ignoreMutation.mutate({
                                  id: run.id,
                                  ignored: !run.ignored,
                                }),
                            },
                            ...(run.html_url
                              ? [
                                  {
                                    key: "github",
                                    label: "GitHub",
                                    icon: <ExternalLink size={13} aria-hidden="true" />,
                                    onClick: () => {
                                      window.open(run.html_url, "_blank", "noopener,noreferrer");
                                    },
                                  },
                                ]
                              : []),
                          ]}
                        />
                      </td>
                    </tr>
                    {isExpanded ? (
                      <ExpandableTableRow colSpan={7}>
                        <ActionExpandedPanel
                          run={run}
                          account={account}
                          onOpenDetail={(target) => setDetailRunId(target.id)}
                        />
                      </ExpandableTableRow>
                    ) : null}
                  </Fragment>
                );
              })}
            </DataTable>

            <Pagination
              page={safePage}
              total={filteredRuns.length}
              size={PAGE_SIZE}
              setPage={setPage}
            />
          </>
      </QueryGate>

      {runsQuery.hasNextPage ? (
        <ListFooter
          countLabel="已加载"
          shown={rawRuns.length}
          total={loadedScopeTotal}
          hasNextPage
          fetchingNextPage={runsQuery.isFetching}
          loadError={runsQuery.isFetchNextPageError ? runsQuery.error : undefined}
          onLoadMore={() => void runsQuery.fetchNextPage()}
        />
      ) : null}

      <ActionDetailDrawer
        run={detailRun}
        account={detailAccount}
        busyIgnore={Boolean(detailRun && busyIgnoreId === detailRun.id)}
        navigation={buildDrawerNavigation(pagedRuns, detailRunId, (r) => r.id, setDetailRunId)}
        onClose={() => setDetailRunId(null)}
        onToggleIgnore={(target) =>
          ignoreMutation.mutate({
            id: target.id,
            ignored: !target.ignored,
          })
        }
      />
    </div>
  );
}

export function ActionsPage() {
  return (
    <FeatureGuard
      featureKey="feature.actions"
      featureName="Actions"
      description="Workflow Run 运行历史、失败归因、重试记录与 CI 耗时效能分析。"
    >
      <ActionsWorkspace />
    </FeatureGuard>
  );
}
