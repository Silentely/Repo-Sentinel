import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import {
  ArrowUpRight,
  ChevronDown,
  ChevronRight,
  ListChecks,
  PanelRightOpen,
  RefreshCw,
  RotateCcw,
  Square,
} from "lucide-react";
import { Fragment, useCallback, useMemo, useState } from "react";

import {
  ApiErrorAlert,
  ConfirmDialog,
  DataTable,
  EmptyState,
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
  SegmentedActions,
  SemanticStatus,
  buildDrawerNavigation,
  type SegmentedActionItem,
} from "../../components/module";
import { RelativeTime } from "../../components/relative-time";
import { toast } from "../../components/toast";
import { ApiError, toApiError } from "../../lib/api/errors";
import { useUrlState } from "../../lib/use-url-state";
import {
  type TaskRunSummary,
  cancelTaskRun,
  retryTaskRun,
  tasksListQueryOptions,
  tasksQueryKey,
} from "./api";
import {
  ACTIVE_STATUS_FILTER,
  FAILED_STATUS_FILTER,
  SUCCEEDED_STATUS_FILTER,
  TASK_MODULE_OPTIONS,
  TASK_STATUS_MAP,
  type TaskTimeRange,
  canCancelTask,
  canRetryTask,
  computeTaskMetrics,
  formatDurationMs,
  resolveDrilldownTarget,
  resolveTimeRangeFromIso,
  taskModuleLabel,
  taskRowKey,
  taskTriggerLabel,
} from "./display";
import { TaskDetailDrawer } from "./task-detail-drawer";
import { TaskExpandedPanel } from "./task-expanded-panel";
import "./tasks.css";

const PAGE_SIZE = 25;

function parseTimeRange(raw: string): TaskTimeRange {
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

export function TasksPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();

  const [moduleFilter, setModuleFilterUrl] = useUrlState("module", "");
  const [statusFilter, setStatusFilterUrl] = useUrlState("status", "");
  const [timeRange, setTimeRangeUrl] = useUrlState<TaskTimeRange>("range", "", parseTimeRange);
  const [pageStr, setPageStr] = useUrlState("page", "1");
  const page = parsePage(pageStr);

  const [nowMs] = useState(() => Date.now());
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [detailTaskKey, setDetailTaskKey] = useState<string | null>(null);
  const [cancelTarget, setCancelTarget] = useState<TaskRunSummary | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [busyKey, setBusyKey] = useState<string | null>(null);

  const fromIso = useMemo(() => resolveTimeRangeFromIso(timeRange, nowMs), [timeRange, nowMs]);

  const setPage = useCallback(
    (next: number) => setPageStr(String(Math.max(1, next))),
    [setPageStr],
  );

  const setModuleFilter = useCallback(
    (next: string) => {
      setModuleFilterUrl(next);
      setPage(1);
    },
    [setModuleFilterUrl, setPage],
  );

  const setStatusFilter = useCallback(
    (next: string) => {
      setStatusFilterUrl(next);
      setPage(1);
    },
    [setStatusFilterUrl, setPage],
  );

  const setTimeRange = useCallback(
    (next: TaskTimeRange) => {
      setTimeRangeUrl(next);
      setPage(1);
    },
    [setTimeRangeUrl, setPage],
  );

  const listQuery = useQuery(
    tasksListQueryOptions({
      module: moduleFilter || undefined,
      status: statusFilter || undefined,
      from: fromIso,
      page,
      pageSize: PAGE_SIZE,
    }),
  );

  const metrics = useMemo(
    () => computeTaskMetrics(listQuery.data?.items ?? [], listQuery.data?.overview),
    [listQuery.data],
  );

  const items = useMemo(() => listQuery.data?.items ?? [], [listQuery.data?.items]);
  const indexedItems = useMemo(
    () => items.map((item, idx) => ({ item, key: taskRowKey(item, idx) })),
    [items],
  );
  const total = listQuery.data?.total ?? 0;

  const detailTask: TaskRunSummary | null = useMemo(() => {
    if (!detailTaskKey) return null;
    const found = indexedItems.find((entry) => entry.key === detailTaskKey);
    return found?.item ?? null;
  }, [detailTaskKey, indexedItems]);

  const invalidateTasks = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: tasksQueryKey });
  }, [queryClient]);

  const cancelMutation = useMutation({
    mutationFn: (task: TaskRunSummary) => cancelTaskRun(task),
    onMutate: (task) => {
      setActionError(null);
      setBusyKey(task.run_id ?? task.module);
    },
    onSuccess: (_res, task) => {
      setCancelTarget(null);
      invalidateTasks();
      toast.success(`已向「${taskModuleLabel(task.module)}」发送取消信号`);
    },
    onSettled: () => {
      setBusyKey(null);
    },
  });

  const retryMutation = useMutation({
    mutationFn: (task: TaskRunSummary) => retryTaskRun(task),
    onMutate: (task) => {
      setActionError(null);
      setBusyKey(task.run_id ?? task.module);
    },
    onSuccess: (_res, task) => {
      invalidateTasks();
      toast.success(`已重新触发「${taskModuleLabel(task.module)}」失败项重试`);
    },
    onError: (err) => {
      setActionError(toApiError(err).message);
    },
    onSettled: () => {
      setBusyKey(null);
    },
  });

  const hasFilters = Boolean(moduleFilter || statusFilter || timeRange);
  const isRefreshing = listQuery.isFetching;

  const headerLabel =
    metrics.running > 0
      ? `运行中 ${metrics.running}`
      : metrics.failed > 0
        ? `异常 ${metrics.failed}`
        : "运行正常";

  const resetFilters = useCallback(() => {
    setModuleFilterUrl("");
    setStatusFilterUrl("");
    setTimeRangeUrl("");
    setPage(1);
  }, [setModuleFilterUrl, setStatusFilterUrl, setTimeRangeUrl, setPage]);

  const isForbidden =
    listQuery.error instanceof ApiError && listQuery.error.status === 403;

  return (
    <div className="tasks-page rs-stack">
      <ModulePageHeader
        icon={<ListChecks size={20} />}
        title="任务中心"
        actions={
          <>
            <ModuleStatusIndicator active={metrics.running > 0 || metrics.failed === 0} label={headerLabel} />
            <button
              type="button"
              className="quiet-button"
              disabled={isRefreshing}
              onClick={() => {
                void listQuery.refetch();
              }}
            >
              <RefreshCw size={14} aria-hidden="true" />
              <span>{isRefreshing ? "刷新中…" : "刷新"}</span>
            </button>
          </>
        }
      />

      <MetricGrid>
        <MetricFilterLink
          label="全部任务"
          value={metrics.total}
          caption={metrics.neverRun > 0 ? `含 ${metrics.neverRun} 个未运行模块` : undefined}
          rail={statusFilter === "" ? "accent" : undefined}
          active={statusFilter === ""}
          onClick={() => setStatusFilter("")}
        />
        <MetricFilterLink
          label="运行中"
          value={metrics.running}
          rail="info"
          active={statusFilter === ACTIVE_STATUS_FILTER}
          onClick={() => setStatusFilter(ACTIVE_STATUS_FILTER)}
        />
        <MetricFilterLink
          label="失败"
          value={metrics.failed}
          rail={metrics.failed > 0 ? "danger" : undefined}
          active={statusFilter === FAILED_STATUS_FILTER}
          onClick={() => setStatusFilter(FAILED_STATUS_FILTER)}
        />
        <MetricFilterLink
          label="最近成功"
          value={metrics.succeeded}
          caption={
            metrics.latestSucceededAt ? (
              <span>
                最近 <RelativeTime date={metrics.latestSucceededAt} />
              </span>
            ) : undefined
          }
          rail="success"
          active={statusFilter === SUCCEEDED_STATUS_FILTER}
          onClick={() => setStatusFilter(SUCCEEDED_STATUS_FILTER)}
        />
      </MetricGrid>

      <FilterToolbar>
        <select
          aria-label="按模块筛选"
          className="tasks-filter-select"
          value={moduleFilter}
          onChange={(e) => setModuleFilter(e.target.value)}
        >
          <option value="">全部模块</option>
          {TASK_MODULE_OPTIONS.map((opt) => (
            <option key={opt.value} value={opt.value}>
              {opt.label}
            </option>
          ))}
        </select>

        <select
          aria-label="按状态筛选"
          className="tasks-filter-select"
          value={statusFilter}
          onChange={(e) => setStatusFilter(e.target.value)}
        >
          <option value="">全部状态</option>
          <option value={ACTIVE_STATUS_FILTER}>运行中 / 排队中</option>
          <option value={FAILED_STATUS_FILTER}>失败 / 部分失败 / 中断</option>
          <option value={SUCCEEDED_STATUS_FILTER}>成功</option>
          <option value="never_run">未运行</option>
          <option value="cancelled">已取消</option>
          <option value="skipped">已跳过</option>
        </select>

        <select
          aria-label="按时间范围筛选"
          className="tasks-filter-select"
          value={timeRange}
          onChange={(e) => setTimeRange(parseTimeRange(e.target.value))}
        >
          <option value="">全部时间</option>
          <option value="24h">近 24 小时</option>
          <option value="7d">近 7 天</option>
          <option value="30d">近 30 天</option>
        </select>

        {hasFilters ? (
          <button type="button" className="quiet-button" onClick={resetFilters}>
            重置筛选
          </button>
        ) : null}
      </FilterToolbar>

      {actionError ? (
        <ErrorAlert
          title="任务操作失败"
          message={actionError}
          action={
            <button type="button" className="quiet-button" onClick={() => setActionError(null)}>
              关闭
            </button>
          }
        />
      ) : null}

      {isForbidden ? (
        <PermissionNotice tone="warning">
          无权查看任务中心：当前会话缺少访问后台任务运行状态的权限，请联系管理员确认授权。
        </PermissionNotice>
      ) : listQuery.isPending ? (
        <LoadingState rows={6} />
      ) : listQuery.isError ? (
        <ApiErrorAlert
          title="加载任务列表失败"
          error={listQuery.error}
          action={
            <button
              type="button"
              className="quiet-button"
              onClick={() => {
                void listQuery.refetch();
              }}
            >
              重试
            </button>
          }
        />
      ) : items.length === 0 ? (
        <EmptyState
          title={hasFilters ? "没有匹配的任务记录" : "暂无后台任务记录"}
          description={
            hasFilters
              ? "当前筛选条件下没有找到任务，可尝试放宽模块、状态或时间范围。"
              : "后台调度器尚未产生任何运行记录。"
          }
          action={
            hasFilters ? (
              <button type="button" className="quiet-button" onClick={resetFilters}>
                重置筛选
              </button>
            ) : undefined
          }
        />
      ) : (
        <>
          <DataTable
            ariaLabel="后台任务列表"
            head={
              <tr>
                <th style={{ width: "2.25rem" }} aria-label="展开" />
                <th>模块</th>
                <th>状态</th>
                <th>触发方式</th>
                <th>开始时间</th>
                <th>结束时间</th>
                <th>耗时</th>
                <th>进度</th>
                <th>失败原因</th>
                <th style={{ textAlign: "right" }}>操作</th>
              </tr>
            }
          >
            {items.map((task, idx) => {
              const key = taskRowKey(task, idx);
              const isExpanded = Boolean(expanded[key]);
              const drilldown = resolveDrilldownTarget(task.drilldown);
              const showCancel = canCancelTask(task);
              const showRetry = canRetryTask(task);
              const isBusy = busyKey !== null && busyKey === (task.run_id ?? task.module);

              const rowActions: SegmentedActionItem[] = [];
              if (showCancel) {
                rowActions.push({
                  key: "cancel",
                  label: "取消",
                  icon: <Square size={13} aria-hidden="true" />,
                  disabled: isBusy,
                  onClick: () => setCancelTarget(task),
                });
              }
              if (showRetry) {
                rowActions.push({
                  key: "retry",
                  label: "重试",
                  icon: <RotateCcw size={13} aria-hidden="true" />,
                  disabled: isBusy,
                  onClick: () => retryMutation.mutate(task),
                });
              }
              rowActions.push({
                key: "detail",
                label: "详情",
                icon: <PanelRightOpen size={13} aria-hidden="true" />,
                onClick: () => setDetailTaskKey(key),
              });
              rowActions.push({
                key: "drilldown",
                label: "下钻",
                icon: <ArrowUpRight size={13} aria-hidden="true" />,
                onClick: () => void navigate({ to: drilldown.to, search: drilldown.search }),
              });

              const errorSummary =
                task.error_message ||
                task.error_code ||
                ((task.failed ?? 0) > 0 ? `${task.failed} 项失败` : "");

              return (
                <Fragment key={key}>
                  <tr>
                    <td>
                      <button
                        type="button"
                        className="tasks-row-expand-btn"
                        aria-expanded={isExpanded}
                        aria-label={isExpanded ? "收起详情" : "展开详情"}
                        onClick={() =>
                          setExpanded((prev) => ({ ...prev, [key]: !prev[key] }))
                        }
                      >
                        {isExpanded ? (
                          <ChevronDown size={15} aria-hidden="true" />
                        ) : (
                          <ChevronRight size={15} aria-hidden="true" />
                        )}
                      </button>
                    </td>
                    <td>
                      <div className="tasks-module-cell">
                        <span className="tasks-module-cell__title">
                          {taskModuleLabel(task.module)}
                        </span>
                        <span className="tasks-module-cell__sub tasks-mono">
                          {task.run_id || task.module}
                        </span>
                      </div>
                    </td>
                    <td>
                      <SemanticStatus value={task.status} statusMap={TASK_STATUS_MAP} />
                    </td>
                    <td className="tasks-time-cell">{taskTriggerLabel(task.trigger)}</td>
                    <td className="tasks-time-cell">
                      {task.started_at ? <RelativeTime date={task.started_at} /> : "—"}
                    </td>
                    <td className="tasks-time-cell">
                      {task.finished_at ? <RelativeTime date={task.finished_at} /> : "—"}
                    </td>
                    <td className="tasks-time-cell tasks-mono">
                      {formatDurationMs(task.duration_ms)}
                    </td>
                    <td className="tasks-time-cell tasks-mono">
                      {task.total > 0 ? `${task.processed} / ${task.total}` : "—"}
                    </td>
                    <td>
                      {errorSummary ? (
                        <div className="tasks-error-cell" title={errorSummary}>
                          {errorSummary}
                        </div>
                      ) : (
                        <span className="tasks-error-cell tasks-error-cell--muted">—</span>
                      )}
                    </td>
                    <td style={{ textAlign: "right" }}>
                      <SegmentedActions items={rowActions} />
                    </td>
                  </tr>
                  {isExpanded ? (
                    <ExpandableTableRow colSpan={10}>
                      <TaskExpandedPanel
                        task={task}
                        onOpenDetail={() => setDetailTaskKey(key)}
                      />
                    </ExpandableTableRow>
                  ) : null}
                </Fragment>
              );
            })}
          </DataTable>

          <Pagination
            page={page}
            size={PAGE_SIZE}
            total={total}
            setPage={setPage}
          />
        </>
      )}

      <TaskDetailDrawer
        task={detailTask}
        busyKey={busyKey}
        navigation={buildDrawerNavigation(
          indexedItems,
          detailTaskKey,
          (entry) => entry.key,
          setDetailTaskKey,
        )}
        onClose={() => setDetailTaskKey(null)}
        onRequestCancel={(task) => setCancelTarget(task)}
        onRetry={(task) => retryMutation.mutate(task)}
      />

      <ConfirmDialog
        open={Boolean(cancelTarget)}
        title="确认取消任务运行？"
        message={
          cancelTarget
            ? `将向「${taskModuleLabel(cancelTarget.module)}」（${cancelTarget.run_id ?? ""}）发送取消信号，已完成的仓库不会被回滚。`
            : ""
        }
        confirmLabel="确认取消"
        cancelLabel="暂不取消"
        busyLabel="取消中…"
        danger
        busy={cancelMutation.isPending}
        onCancel={() => setCancelTarget(null)}
        onConfirm={async () => {
          if (cancelTarget) {
            await cancelMutation.mutateAsync(cancelTarget);
          }
        }}
      />
    </div>
  );
}
