import {
  DndContext,
  DragOverlay,
  KeyboardSensor,
  PointerSensor,
  closestCenter,
  useSensor,
  useSensors,
  type DragEndEvent,
  type DragStartEvent,
} from "@dnd-kit/core";
import {
  SortableContext,
  arrayMove,
  sortableKeyboardCoordinates,
  useSortable,
  verticalListSortingStrategy,
} from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import { LayoutGroup } from "motion/react";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { ArrowUpRight, GripVertical, LayoutDashboard, RefreshCw, RotateCcw } from "lucide-react";

import { CollapsiblePanel } from "../../components/collapsible-panel";
import {
  ActionFeedbackButton,
  AnimatedNumber,
  AnimatedProgressBar,
  ProgressRing,
  type ActionButtonStatus,
} from "../../components/motion";
import {
  ApiErrorAlert,
  EmptyState,
  MetricCard,
  MetricFilterLink,
  MetricGrid,
  ModulePageHeader,
  OverviewPanel,
  PermissionNotice,
  SemanticStatus,
} from "../../components/module";
import { QueryGate } from "../../components/query-gate";
import { RelativeTime } from "../../components/relative-time";
import { ApiError, toApiError } from "../../lib/api/errors";
import { BEZIER_CSS, usePrefersReducedMotion } from "../../lib/motion";
import {
  channelLabel,
  eventActionLabel,
  eventKindLabel,
  outboxErrorHint,
  outboxStatusLabel,
  severityLabel,
} from "../../lib/format";
import { TASK_STATUS_MAP, taskModuleLabel, taskRowKey } from "../tasks/display";
import {
  DASHBOARD_FEED_LIMIT,
  dashboardQueryOptions,
  eventsQueryOptions,
  forkQueryKey,
  forkSyncOverviewQueryOptions,
  githubConfigQueryOptions,
  jevConfigQueryOptions,
  outboxQueryOptions,
  repositoriesQueryOptions,
  retryOutbox,
  settingsQueryOptions,
  starTrendQueryOptions,
  systemHealthQueryOptions,
  tasksOverviewQueryOptions,
  tasksQueryKey,
} from "./api";
import {
  DASHBOARD_METRIC_LINKS,
  computeDashboardTasksSummary,
  computeForkSyncHealth,
  computeNotificationHealth,
  type DashboardRouteTarget,
} from "./display";
import { FreshnessBadge, SystemHealthBadges } from "./system-status-bar";
import "./dashboard.css";

const StarTrendChart = lazy(() =>
  import("../monitor/star-trend-chart").then((m) => ({ default: m.StarTrendChart })),
);

type PanelKey = "outbox" | "events" | "stars";

const PANEL_STORAGE_KEY = "reposentinel-dashboard-panels";
const PANEL_ORDER_STORAGE_KEY = "reposentinel-dashboard-panel-order";
const DEFAULT_PANEL_ORDER: PanelKey[] = ["stars", "events", "outbox"];

const DEFAULT_OPEN_PANELS: Record<PanelKey, boolean> = {
  outbox: true,
  events: true,
  stars: true,
};

function isPanelKey(value: unknown): value is PanelKey {
  return value === "stars" || value === "events" || value === "outbox";
}

function readPanelOrder(): PanelKey[] {
  if (typeof window === "undefined") return [...DEFAULT_PANEL_ORDER];
  try {
    const raw = window.localStorage.getItem(PANEL_ORDER_STORAGE_KEY);
    if (!raw) return [...DEFAULT_PANEL_ORDER];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [...DEFAULT_PANEL_ORDER];
    const deduped: PanelKey[] = [];
    for (const item of parsed) {
      if (isPanelKey(item) && !deduped.includes(item)) {
        deduped.push(item);
      }
    }
    for (const key of DEFAULT_PANEL_ORDER) {
      if (!deduped.includes(key)) {
        deduped.push(key);
      }
    }
    return deduped;
  } catch {
    return [...DEFAULT_PANEL_ORDER];
  }
}

function writePanelOrder(order: PanelKey[]) {
  try {
    window.localStorage.setItem(PANEL_ORDER_STORAGE_KEY, JSON.stringify(order));
  } catch {
    // 隐私模式或配额满时静默忽略。
  }
}

function SortableDashboardPanel({
  id,
  title,
  reducedMotion,
  children,
}: {
  id: PanelKey;
  title: string;
  reducedMotion: boolean;
  children: (dragHandle: ReactNode) => ReactNode;
}) {
  const {
    attributes,
    listeners,
    setNodeRef,
    setActivatorNodeRef,
    transform,
    transition,
    isDragging,
  } = useSortable({ id });

  const style = {
    transform: CSS.Transform.toString(transform),
    transition: reducedMotion ? "none" : (transition ?? `transform 220ms ${BEZIER_CSS.enter}`),
  };

  const dragHandle = (
    <button
      ref={setActivatorNodeRef}
      type="button"
      className="rs-drag-handle"
      aria-label={`拖拽调整「${title}」顺序`}
      title={`拖拽调整「${title}」顺序`}
      {...attributes}
      {...listeners}
    >
      <GripVertical size={15} aria-hidden="true" />
    </button>
  );

  return (
    <div
      ref={setNodeRef}
      style={style}
      className={`rs-sortable-panel${isDragging ? " is-dragging" : ""}`}
      data-panel-key={id}
    >
      {children(dragHandle)}
    </div>
  );
}

function readOpenPanels(): Record<PanelKey, boolean> {
  if (typeof window === "undefined") return { ...DEFAULT_OPEN_PANELS };
  try {
    const raw = window.localStorage.getItem(PANEL_STORAGE_KEY);
    if (!raw) return { ...DEFAULT_OPEN_PANELS };
    const parsed = JSON.parse(raw) as Partial<Record<PanelKey, unknown>>;
    return {
      outbox: typeof parsed.outbox === "boolean" ? parsed.outbox : DEFAULT_OPEN_PANELS.outbox,
      events: typeof parsed.events === "boolean" ? parsed.events : DEFAULT_OPEN_PANELS.events,
      stars: typeof parsed.stars === "boolean" ? parsed.stars : DEFAULT_OPEN_PANELS.stars,
    };
  } catch {
    return { ...DEFAULT_OPEN_PANELS };
  }
}

function writeOpenPanels(next: Record<PanelKey, boolean>) {
  try {
    window.localStorage.setItem(PANEL_STORAGE_KEY, JSON.stringify(next));
  } catch {
    // 隐私模式或配额满时静默忽略。
  }
}

function isForbiddenError(err: unknown): boolean {
  return err instanceof ApiError && err.status === 403;
}

export function DashboardPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();

  const dashboard = useQuery(dashboardQueryOptions);
  const repos = useQuery(repositoriesQueryOptions);
  const health = useQuery(systemHealthQueryOptions);
  const jevConfig = useQuery(jevConfigQueryOptions);
  const settings = useQuery(settingsQueryOptions);
  const githubConfig = useQuery(githubConfigQueryOptions);
  const forkOverview = useQuery(forkSyncOverviewQueryOptions);
  const tasksOverview = useQuery(tasksOverviewQueryOptions());

  const [refreshStatus, setRefreshStatus] = useState<ActionButtonStatus>("idle");
  const isRefreshing = refreshStatus === "pending";
  const refreshTimerRef = useRef<number | null>(null);

  const handleRefreshAll = useCallback(async () => {
    if (refreshTimerRef.current !== null) {
      window.clearTimeout(refreshTimerRef.current);
      refreshTimerRef.current = null;
    }
    setRefreshStatus("pending");
    const results = await Promise.allSettled([
      queryClient.invalidateQueries({ queryKey: ["system-health"] }, { throwOnError: true }),
      queryClient.invalidateQueries({ queryKey: ["dashboard"] }, { throwOnError: true }),
      queryClient.invalidateQueries({ queryKey: ["system", "jev"] }, { throwOnError: true }),
      queryClient.invalidateQueries({ queryKey: ["events"] }, { throwOnError: true }),
      queryClient.invalidateQueries({ queryKey: ["outbox"] }, { throwOnError: true }),
      queryClient.invalidateQueries({ queryKey: ["repositories"] }, { throwOnError: true }),
      queryClient.invalidateQueries({ queryKey: forkQueryKey }, { throwOnError: true }),
      queryClient.invalidateQueries({ queryKey: tasksQueryKey }, { throwOnError: true }),
    ]);
    const ok = results.every((result) => result.status === "fulfilled");
    if (refreshTimerRef.current !== null) {
      window.clearTimeout(refreshTimerRef.current);
    }
    refreshTimerRef.current = window.setTimeout(() => {
      setRefreshStatus(ok ? "success" : "error");
      refreshTimerRef.current = window.setTimeout(() => {
        setRefreshStatus("idle");
        refreshTimerRef.current = null;
      }, 1200);
    }, 320);
  }, [queryClient]);

  const reducedMotion = usePrefersReducedMotion();

  const [openPanels, setOpenPanels] = useState<Record<PanelKey, boolean>>(readOpenPanels);
  const [panelOrder, setPanelOrder] = useState<PanelKey[]>(readPanelOrder);
  const [activeDragPanel, setActiveDragPanel] = useState<PanelKey | null>(null);
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 6 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  );
  const [eventsLimit, setEventsLimit] = useState(DASHBOARD_FEED_LIMIT);
  const [outboxLimit, setOutboxLimit] = useState(DASHBOARD_FEED_LIMIT);
  const events = useQuery({ ...eventsQueryOptions(eventsLimit), enabled: openPanels.events });
  const outbox = useQuery({ ...outboxQueryOptions("", "", outboxLimit), enabled: openPanels.outbox });

  const [trendDays, setTrendDays] = useState(30);
  const featureStars = settings.data?.["feature.stars"] !== false;
  const starTrend = useQuery({
    ...starTrendQueryOptions(trendDays),
    enabled: openPanels.stars && featureStars,
  });

  const [retryBusyId, setRetryBusyId] = useState<string | null>(null);
  const [retryError, setRetryError] = useState<{ id: string; message: string } | null>(null);
  const retryTimerRef = useRef<number | null>(null);

  const clearRetryError = useCallback(() => {
    if (retryTimerRef.current !== null) {
      window.clearTimeout(retryTimerRef.current);
      retryTimerRef.current = null;
    }
    setRetryError(null);
  }, []);

  const setRetryErrorAutoDismiss = useCallback((err: { id: string; message: string }) => {
    if (retryTimerRef.current !== null) {
      window.clearTimeout(retryTimerRef.current);
    }
    setRetryError(err);
    retryTimerRef.current = window.setTimeout(() => {
      setRetryError(null);
      retryTimerRef.current = null;
    }, 6000);
  }, []);

  const retry = useMutation({
    mutationFn: retryOutbox,
    onMutate: (id) => {
      setRetryBusyId(id);
      clearRetryError();
    },
    onSettled: () => setRetryBusyId(null),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["outbox"] }),
        queryClient.invalidateQueries({ queryKey: ["dashboard"] }),
      ]);
    },
    onError: (err, id) =>
      setRetryErrorAutoDismiss({ id, message: toApiError(err).message || "重试失败" }),
  });

  useEffect(() => {
    return () => {
      if (refreshTimerRef.current !== null) {
        window.clearTimeout(refreshTimerRef.current);
      }
      if (retryTimerRef.current !== null) {
        window.clearTimeout(retryTimerRef.current);
      }
    };
  }, []);

  const goTarget = useCallback(
    (target: DashboardRouteTarget) => {
      void navigate(target);
    },
    [navigate],
  );

  const stats = dashboard.data;
  const featureIssues = settings.data?.["feature.issues"] !== false;
  const featurePRs = settings.data?.["feature.pull_requests"] !== false;
  const featureActions = settings.data?.["feature.actions"] !== false;
  const featureAlerts = settings.data?.["feature.security_alerts"] !== false;

  const repoItems = useMemo(() => repos.data?.items ?? [], [repos.data?.items]);
  const { visibleRepos, baselineRepos } = useMemo(() => {
    const visible: typeof repoItems = [];
    const baseline: typeof repoItems = [];
    for (const r of repoItems) {
      if (!r.is_archived && r.sync_status !== "archived") {
        visible.push(r);
        if (r.sync_status === "baseline_sync") {
          baseline.push(r);
        }
      }
    }
    return { visibleRepos: visible, baselineRepos: baseline };
  }, [repoItems]);

  const repoNameMap = useMemo(() => {
    const map: Record<string, string> = {};
    for (const r of repoItems) {
      map[r.id] = r.full_name || `${r.owner}/${r.name}`;
    }
    return map;
  }, [repoItems]);

  const eventItems = events.data?.items ?? [];
  const outboxItems = outbox.data?.items ?? [];
  const eventTotal = events.data?.total ?? 0;
  const outboxTotal = outbox.data?.total ?? 0;

  const kindQuickLinks = useMemo(
    () =>
      [
        featureIssues && { to: "/issues", label: "Issues" },
        featurePRs && { to: "/pull-requests", label: "Pull Requests" },
        featureActions && { to: "/actions", label: "Actions" },
        featureAlerts && { to: "/security", label: "安全告警" },
      ].filter((x): x is { to: string; label: string } => Boolean(x)),
    [featureIssues, featurePRs, featureActions, featureAlerts],
  );

  const cfg = githubConfig.data;
  const inboundReady = Boolean(cfg?.webhook_secret_configured);
  const outboundReady = Boolean(cfg?.app_id_configured && cfg?.private_key_configured);
  const hasRepos = visibleRepos.length > 0;
  const hasActiveRepo = visibleRepos.some((r) => r.sync_status === "active");
  const channelsEnabled = (stats?.channels_enabled ?? 0) > 0;

  const setupSteps = useMemo(
    () => [
      {
        id: "inbound",
        ok: inboundReady,
        label: "入站 Webhook Secret",
        hint: "GitHub → 本服务验签",
        to: "/github" as const,
        search: { tab: "setup" as const },
      },
      {
        id: "outbound",
        ok: outboundReady,
        label: "出站 App 凭据",
        hint: "App ID + 私钥，用于对账/同步",
        to: "/github" as const,
        search: { tab: "setup" as const },
      },
      {
        id: "repos",
        ok: hasRepos,
        label: "已关注仓库",
        hint: "安装 App 后点「从 GitHub 同步仓库」",
        to: "/github" as const,
        search: undefined,
      },
      {
        id: "baseline",
        ok: hasRepos && (hasActiveRepo || baselineRepos.length === 0),
        label: "基线已放行",
        hint: "对账成功会自动结束基线，也可手动「立即放行」",
        to: "/settings" as const,
        search: undefined,
      },
      {
        id: "channels",
        ok: channelsEnabled,
        label: "通知渠道",
        hint: "Telegram 或 HTTP Webhook",
        to: "/notifications" as const,
        search: undefined,
      },
    ],
    [inboundReady, outboundReady, hasRepos, hasActiveRepo, baselineRepos, channelsEnabled],
  );
  const setupDone = setupSteps.filter((s) => s.ok).length;
  const showSetup = setupDone < setupSteps.length;

  const forkHealth = useMemo(() => computeForkSyncHealth(forkOverview.data), [forkOverview.data]);
  const taskItems = useMemo(() => tasksOverview.data?.items ?? [], [tasksOverview.data?.items]);
  const tasksSummary = useMemo(
    () => computeDashboardTasksSummary(taskItems, tasksOverview.data?.overview),
    [taskItems, tasksOverview.data?.overview],
  );
  const recentTasks = useMemo(() => taskItems.slice(0, 3), [taskItems]);
  const notifyHealth = useMemo(
    () => computeNotificationHealth(stats, health.data),
    [stats, health.data],
  );

  function togglePanel(key: PanelKey) {
    setOpenPanels((prev) => {
      const next = { ...prev, [key]: !prev[key] };
      writeOpenPanels(next);
      return next;
    });
  }

  const visiblePanelOrder = useMemo(
    () => panelOrder.filter((key) => (key === "stars" ? featureStars : true)),
    [panelOrder, featureStars],
  );
  const isDefaultOrder = panelOrder.every((key, idx) => key === DEFAULT_PANEL_ORDER[idx]);

  const handlePanelDragStart = useCallback((event: DragStartEvent) => {
    const id = event.active.id;
    if (isPanelKey(id)) {
      setActiveDragPanel(id);
    }
  }, []);

  const handlePanelDragEnd = useCallback((event: DragEndEvent) => {
    setActiveDragPanel(null);
    const { active, over } = event;
    if (!over || active.id === over.id) return;
    if (!isPanelKey(active.id) || !isPanelKey(over.id)) return;
    setPanelOrder((prev) => {
      const oldIndex = prev.indexOf(active.id as PanelKey);
      const newIndex = prev.indexOf(over.id as PanelKey);
      if (oldIndex < 0 || newIndex < 0) return prev;
      const next = arrayMove(prev, oldIndex, newIndex);
      writePanelOrder(next);
      return next;
    });
  }, []);

  const handleResetPanelOrder = useCallback(() => {
    setPanelOrder([...DEFAULT_PANEL_ORDER]);
    writePanelOrder([...DEFAULT_PANEL_ORDER]);
  }, []);

  const formatMetricValue = (v?: number) => {
    if (dashboard.isPending) {
      return <span className="status-item__skeleton" aria-hidden="true" />;
    }
    return v === undefined ? "—" : v;
  };

  const panelMeta: Record<PanelKey, { title: string; count?: string | number }> = {
    stars: { title: "Star 增长" },
    events: { title: "最近事件", count: eventTotal > eventsLimit ? `${eventsLimit}+` : eventItems.length },
    outbox: { title: "通知投递", count: outboxTotal > outboxLimit ? `${outboxLimit}+` : outboxItems.length },
  };

  return (
    <div className="rs-module rs-stack rs-dashboard">
      <ModulePageHeader
        icon={<LayoutDashboard size={20} />}
        title="现在是否健康，今天发生了什么。"
        actions={
          <ActionFeedbackButton
            status={refreshStatus}
            icon={<RefreshCw size={14} />}
            idleLabel="刷新"
            pendingLabel="检测中…"
            successLabel="已刷新"
            errorLabel="刷新失败"
            className="quiet-button quiet-button--compact dashboard-refresh-btn"
            onClick={() => void handleRefreshAll()}
            disabled={isRefreshing}
            title="立即重新检测系统健康并刷新大盘数据"
            aria-label="刷新大盘数据"
            data-testid="dashboard-refresh-btn"
          />
        }
      />

      <div className="rs-dashboard-status-row">
        <FreshnessBadge freshness={stats?.freshness} />
        <SystemHealthBadges health={health.data} jev={jevConfig.data} />
      </div>

      {dashboard.isError ? (
        isForbiddenError(dashboard.error) ? (
          <PermissionNotice tone="warning">
            当前账号无权查看值守概览统计，请确认登录会话与管理员权限配置。
          </PermissionNotice>
        ) : (
          <ApiErrorAlert error={dashboard.error} title="无法加载仪表盘" />
        )
      ) : null}

      {settings.isError ? (
        <ApiErrorAlert error={settings.error} title="无法加载功能开关，功能可见性暂按全部启用展示" />
      ) : null}

      {showSetup ? (
        <section className="onboarding-card setup-progress" aria-labelledby="setup-progress-title">
          <div className="onboarding-card__header">
            <h2 id="setup-progress-title">接入进度</h2>
            <div className="setup-progress__summary">
              <ProgressRing
                value={setupDone}
                max={setupSteps.length}
                size={44}
                strokeWidth={3.5}
                showPercent
                ariaLabel={`接入完成度 ${setupSteps.length > 0 ? Math.round((setupDone / setupSteps.length) * 100) : 0}%`}
              />
              <span className="muted">
                {setupDone} / {setupSteps.length} 完成
              </span>
            </div>
          </div>
          <AnimatedProgressBar
            value={setupDone}
            max={setupSteps.length}
            active={showSetup}
            ariaLabel="接入进度条"
            className="setup-progress__bar"
          />
          {repos.isError ? <ApiErrorAlert error={repos.error} title="无法加载仓库状态" /> : null}
          <ol className="setup-progress__list">
            {setupSteps.map((step, index) => (
              <li key={step.id} className={`setup-progress__item${step.ok ? " is-done" : ""}`}>
                <span className="setup-progress__index" aria-hidden="true">
                  {step.ok ? "✓" : index + 1}
                </span>
                <div className="setup-progress__body">
                  <strong>{step.label}</strong>
                  <span className="muted">{step.hint}</span>
                </div>
                {!step.ok ? (
                  step.to === "/github" ? (
                    <Link className="quiet-button quiet-button--compact" to="/github" search={step.search}>
                      去配置
                    </Link>
                  ) : (
                    <Link className="quiet-button quiet-button--compact" to={step.to}>
                      去配置
                    </Link>
                  )
                ) : null}
              </li>
            ))}
          </ol>
        </section>
      ) : null}

      <section aria-label="关键指标">
        <MetricGrid>
          <MetricFilterLink
            label="活跃仓库"
            value={formatMetricValue(stats?.repos_active)}
            caption={(stats?.repos_baseline ?? 0) > 0 ? `${stats?.repos_baseline} 个基线中` : undefined}
            rail="accent"
            onClick={() => goTarget(DASHBOARD_METRIC_LINKS.reposActive)}
          />
          {featureIssues ? (
            <MetricFilterLink
              label="开放 Issue"
              value={formatMetricValue(stats?.open_issues)}
              rail={(stats?.open_issues ?? 0) > 0 ? "info" : undefined}
              onClick={() => goTarget(DASHBOARD_METRIC_LINKS.openIssues)}
            />
          ) : null}
          {featurePRs ? (
            <MetricFilterLink
              label="开放 PR"
              value={formatMetricValue(stats?.open_pulls)}
              rail={(stats?.open_pulls ?? 0) > 0 ? "info" : undefined}
              onClick={() => goTarget(DASHBOARD_METRIC_LINKS.openPulls)}
            />
          ) : null}
          {featureActions ? (
            <MetricFilterLink
              label="失败 Actions"
              value={formatMetricValue(stats?.failed_actions)}
              rail={(stats?.failed_actions ?? 0) > 0 ? "warning" : "success"}
              onClick={() => goTarget(DASHBOARD_METRIC_LINKS.failedActions)}
            />
          ) : null}
          {featureAlerts ? (
            <MetricFilterLink
              label="开放安全告警"
              value={formatMetricValue(stats?.open_security)}
              rail={(stats?.open_security ?? 0) > 0 ? "danger" : "success"}
              onClick={() => goTarget(DASHBOARD_METRIC_LINKS.openSecurity)}
            />
          ) : null}
          <MetricCard
            label="24h 事件"
            value={formatMetricValue(stats?.events_24h)}
          />
        </MetricGrid>
      </section>

      <div className="rs-dashboard-split">
        <OverviewPanel
          title="Fork Sync 状态"
          className="rs-dashboard-panel"
        >
          {forkOverview.isError ? (
            isForbiddenError(forkOverview.error) ? (
              <PermissionNotice tone="warning">无权查看 Fork Sync 状态</PermissionNotice>
            ) : (
              <ApiErrorAlert error={forkOverview.error} title="无法加载 Fork Sync 概览" />
            )
          ) : (
            <>
              <div className="rs-dashboard-panel-head">
                <SemanticStatus
                  tone={forkHealth.tone}
                  label={forkOverview.isPending ? "加载中…" : forkHealth.statusLabel}
                />
                <Link className="quiet-button quiet-button--compact" to="/fork-sync">
                  <span>进入 Fork Sync</span>
                  <ArrowUpRight size={14} aria-hidden="true" />
                </Link>
              </div>
              <dl className="rs-dashboard-kv-grid">
                <Link className="rs-dashboard-kv-item rs-dashboard-kv-item--link" to="/fork-sync">
                  <dt>纳管 Fork</dt>
                  <dd>{forkOverview.isPending ? "…" : <AnimatedNumber value={forkHealth.total} />}</dd>
                </Link>
                <div className="rs-dashboard-kv-item" data-tone="success">
                  <dt>已最新</dt>
                  <dd>{forkOverview.isPending ? "…" : <AnimatedNumber value={forkHealth.current} />}</dd>
                </div>
                <div
                  className="rs-dashboard-kv-item"
                  data-tone={forkHealth.behindOrDiverged > 0 ? "warning" : undefined}
                >
                  <dt>落后 / 分歧</dt>
                  <dd>{forkOverview.isPending ? "…" : <AnimatedNumber value={forkHealth.behindOrDiverged} />}</dd>
                </div>
                <div
                  className="rs-dashboard-kv-item"
                  data-tone={forkHealth.pendingPr > 0 ? "info" : undefined}
                >
                  <dt>待审 PR</dt>
                  <dd>{forkOverview.isPending ? "…" : <AnimatedNumber value={forkHealth.pendingPr} />}</dd>
                </div>
                <div
                  className="rs-dashboard-kv-item"
                  data-tone={forkHealth.failed > 0 ? "danger" : undefined}
                >
                  <dt>同步失败</dt>
                  <dd>{forkOverview.isPending ? "…" : <AnimatedNumber value={forkHealth.failed} />}</dd>
                </div>
              </dl>
              {forkHealth.disabled > 0 ? (
                <div className="rs-dashboard-panel-footer">
                  <span>已停用 {forkHealth.disabled} 个 Fork 仓库（不参与自动同步）</span>
                </div>
              ) : null}
            </>
          )}
        </OverviewPanel>

        <OverviewPanel
          title="后台任务与通知健康"
          className="rs-dashboard-panel"
        >
          <div className="rs-dashboard-panel-head">
            <div className="rs-dashboard-status-row">
              <SemanticStatus
                tone={tasksSummary.tone}
                label={tasksOverview.isPending ? "任务加载中…" : `任务: ${tasksSummary.statusLabel}`}
              />
              <SemanticStatus
                tone={notifyHealth.tone}
                label={`通知: ${notifyHealth.statusLabel}`}
              />
            </div>
            <Link className="quiet-button quiet-button--compact" to="/tasks">
              <span>任务中心</span>
              <ArrowUpRight size={14} aria-hidden="true" />
            </Link>
          </div>

          {tasksOverview.isError ? (
            <ApiErrorAlert error={tasksOverview.error} title="无法加载后台任务状态" />
          ) : null}

          <dl className="rs-dashboard-kv-grid">
            <Link
              className="rs-dashboard-kv-item rs-dashboard-kv-item--link"
              {...DASHBOARD_METRIC_LINKS.tasksRunning}
              data-tone={tasksSummary.running > 0 ? "info" : undefined}
            >
              <dt>运行中任务</dt>
              <dd>{tasksOverview.isPending ? "…" : <AnimatedNumber value={tasksSummary.running} />}</dd>
            </Link>
            <Link
              className="rs-dashboard-kv-item rs-dashboard-kv-item--link"
              {...DASHBOARD_METRIC_LINKS.tasksFailed}
              data-tone={tasksSummary.failed > 0 ? "danger" : undefined}
            >
              <dt>异常任务</dt>
              <dd>{tasksOverview.isPending ? "…" : <AnimatedNumber value={tasksSummary.failed} />}</dd>
            </Link>
            <Link
              className="rs-dashboard-kv-item rs-dashboard-kv-item--link"
              {...DASHBOARD_METRIC_LINKS.channelsEnabled}
              data-tone={notifyHealth.channelsEnabled > 0 ? "success" : undefined}
            >
              <dt>已启用渠道</dt>
              <dd>{dashboard.isPending ? "…" : <AnimatedNumber value={notifyHealth.channelsEnabled} />}</dd>
            </Link>
            <Link
              className="rs-dashboard-kv-item rs-dashboard-kv-item--link"
              {...DASHBOARD_METRIC_LINKS.outboxDead}
              data-tone={notifyHealth.deadCount > 0 ? "danger" : undefined}
            >
              <dt>投递失败</dt>
              <dd>{dashboard.isPending ? "…" : <AnimatedNumber value={notifyHealth.deadCount} />}</dd>
            </Link>
          </dl>

          {recentTasks.length > 0 ? (
            <ul className="rs-dashboard-mini-list" aria-label="最近后台任务">
              {recentTasks.map((task, idx) => (
                <li key={taskRowKey(task, idx)} className="rs-dashboard-mini-row">
                  <div className="rs-dashboard-mini-row__main">
                    <SemanticStatus value={task.status} statusMap={TASK_STATUS_MAP} />
                    <span className="rs-dashboard-mini-row__title">{taskModuleLabel(task.module)}</span>
                  </div>
                  {task.started_at ? <RelativeTime date={task.started_at} className="rs-muted" /> : null}
                </li>
              ))}
            </ul>
          ) : null}

          <div className="rs-dashboard-panel-footer">
            <span>
              Outbox 待发 {notifyHealth.pendingCount} · 累计送达 {notifyHealth.deliveredCount}
            </span>
            <Link to="/notifications/outbox">查看投递记录</Link>
          </div>
        </OverviewPanel>
      </div>

      <div className="rs-dashboard-panels-wrap">
        {!isDefaultOrder ? (
          <div className="rs-dashboard-panels-toolbar">
            <button
              type="button"
              className="quiet-button quiet-button--compact"
              onClick={handleResetPanelOrder}
            >
              <RotateCcw size={13} aria-hidden="true" />
              <span>恢复默认顺序</span>
            </button>
          </div>
        ) : null}

        <LayoutGroup id="dashboard-panels">
          <DndContext
            sensors={sensors}
            collisionDetection={closestCenter}
            onDragStart={handlePanelDragStart}
            onDragEnd={handlePanelDragEnd}
            onDragCancel={() => setActiveDragPanel(null)}
          >
            <SortableContext items={visiblePanelOrder} strategy={verticalListSortingStrategy}>
              <div className="rs-dashboard-panels-list">
                {visiblePanelOrder.map((panelKey) => {
                  if (panelKey === "stars") {
                    return (
                      <SortableDashboardPanel key="stars" id="stars" title="Star 增长" reducedMotion={reducedMotion}>
                        {(dragHandle) => (
                          <CollapsiblePanel
                            id="stars"
                            title="Star 增长"
                            open={openPanels.stars}
                            onToggle={() => togglePanel("stars")}
                            dragHandle={dragHandle}
                          >
                            {starTrend.isError ? (
                              <ApiErrorAlert error={starTrend.error} title="无法加载 Star 趋势" />
                            ) : (
                              <Suspense
                                fallback={
                                  <div className="chart-wrapper p-4 text-center text-sm text-muted">
                                    加载图表组件中…
                                  </div>
                                }
                              >
                                <StarTrendChart
                                  points={starTrend.data ?? []}
                                  days={trendDays}
                                  onDaysChange={setTrendDays}
                                  loading={starTrend.isPending}
                                />
                              </Suspense>
                            )}
                          </CollapsiblePanel>
                        )}
                      </SortableDashboardPanel>
                    );
                  }

                  if (panelKey === "events") {
                    return (
                      <SortableDashboardPanel key="events" id="events" title="最近事件" reducedMotion={reducedMotion}>
                        {(dragHandle) => (
                          <CollapsiblePanel
                            id="events"
                            title="最近事件"
                            count={eventTotal > eventsLimit ? `${eventsLimit}+` : eventItems.length}
                            open={openPanels.events}
                            onToggle={() => togglePanel("events")}
                            dragHandle={dragHandle}
                          >
                            <QueryGate
                              query={events}
                              errorTitle="无法加载事件"
                              isEmpty={eventItems.length === 0}
                              emptyState={
                                <EmptyState
                                  illustration="watchtower"
                                  title="还没有事件"
                                  description="配置 GitHub Webhook 后，Issue / PR / Actions / 安全告警会出现在这里。"
                                />
                              }
                            >
                              <ul className="feed-list">
                                {eventItems.map((ev) => {
                                  const repoName = ev.repository_id
                                    ? repoNameMap[ev.repository_id]
                                    : typeof ev.payload_summary?.repository === "string"
                                      ? ev.payload_summary.repository
                                      : undefined;
                                  const title = ev.title || "（无标题）";
                                  return (
                                    <li key={ev.id} className="feed-row">
                                      <div className="feed-row__main">
                                        <div className="feed-row__meta">
                                          <span className={`event-kind kind-${ev.kind}`}>
                                            {eventKindLabel(ev.kind)}
                                          </span>
                                          <span className="event-action">
                                            {eventActionLabel(ev.action, ev.kind)}
                                          </span>
                                          {repoName ? (
                                            <span className="event-repo" title={repoName}>
                                              {repoName}
                                            </span>
                                          ) : null}
                                          {ev.severity ? (
                                            <span className={`severity severity-${ev.severity}`}>
                                              {severityLabel(ev.severity)}
                                            </span>
                                          ) : null}
                                          {ev.occurred_at ? (
                                            <RelativeTime date={ev.occurred_at} className="event-time" />
                                          ) : null}
                                          {ev.actor ? <span className="muted">· {ev.actor}</span> : null}
                                        </div>
                                        <strong className="feed-row__title" title={title}>
                                          {title}
                                        </strong>
                                      </div>
                                      <div className="feed-row__actions">
                                        {ev.html_url ? (
                                          <a
                                            className="quiet-button quiet-button--compact"
                                            href={ev.html_url}
                                            target="_blank"
                                            rel="noopener noreferrer"
                                            title="在新窗口打开"
                                          >
                                            打开
                                          </a>
                                        ) : null}
                                      </div>
                                    </li>
                                  );
                                })}
                              </ul>
                              {eventTotal > eventItems.length ? (
                                <div className="feed-load-more">
                                  <button
                                    type="button"
                                    className="quiet-button quiet-button--compact"
                                    onClick={() => setEventsLimit((prev) => prev + 15)}
                                    disabled={events.isFetching}
                                  >
                                    {events.isFetching ? "加载中…" : "加载更多 (+15 条)"}
                                  </button>
                                </div>
                              ) : null}
                              {eventItems.length > 0 ? (
                                <p className="panel-footnote">
                                  {eventTotal > eventsLimit
                                    ? `共 ${eventTotal} 条事件，仅显示最近 ${eventsLimit} 条。`
                                    : `共 ${eventTotal} 条事件。`}
                                  {kindQuickLinks.length > 0 ? (
                                    <>
                                      {" "}
                                      分类查看：
                                      {kindQuickLinks.map((link, index) => (
                                        <span key={link.to}>
                                          {index > 0 ? " · " : null}
                                          <Link to={link.to}>{link.label}</Link>
                                        </span>
                                      ))}
                                    </>
                                  ) : null}
                                </p>
                              ) : null}
                            </QueryGate>
                          </CollapsiblePanel>
                        )}
                      </SortableDashboardPanel>
                    );
                  }

                  return (
                    <SortableDashboardPanel key="outbox" id="outbox" title="通知投递" reducedMotion={reducedMotion}>
                      {(dragHandle) => (
                        <CollapsiblePanel
                          id="outbox"
                          title="通知投递"
                          count={outboxTotal > outboxLimit ? `${outboxLimit}+` : outboxItems.length}
                          open={openPanels.outbox}
                          onToggle={() => togglePanel("outbox")}
                          dragHandle={dragHandle}
                        >
                          <QueryGate
                            query={outbox}
                            errorTitle="无法加载投递记录"
                            isEmpty={outboxItems.length === 0}
                            emptyState={
                              <EmptyState
                                illustration="mailbox"
                                title="还没有投递记录"
                                description="配置 Telegram 或 HTTP Webhook 渠道后，实时通知会进入 Outbox。"
                              />
                            }
                          >
                            <ul className="feed-list">
                              {outboxItems.map((item) => (
                                <li key={item.id} className="feed-row">
                                  <div className="feed-row__main">
                                    <div className="feed-row__meta">
                                      <span className={`event-kind status-${item.status}`}>
                                        {outboxStatusLabel(item.status)}
                                      </span>
                                      {item.channel_type ? (
                                        <span className="muted channel-tag">
                                          {channelLabel(item.channel_type)}
                                        </span>
                                      ) : null}
                                      {item.created_at ? (
                                        <RelativeTime date={item.created_at} className="event-time" />
                                      ) : null}
                                      <span className="muted">尝试 {item.attempt_count} 次</span>
                                      {item.last_error_code ? (
                                        <span
                                          className="error-code"
                                          title={outboxErrorHint(item.last_error_code) || undefined}
                                        >
                                          {item.last_error_code}
                                        </span>
                                      ) : null}
                                    </div>
                                    <strong className="feed-row__title" title={item.title || item.id}>
                                      {item.title || item.id}
                                    </strong>
                                  </div>
                                  <div className="feed-row__actions">
                                    {item.status === "dead" ? (
                                      <>
                                        <button
                                          className="quiet-button quiet-button--compact"
                                          type="button"
                                          onClick={() => retry.mutate(item.id)}
                                          disabled={retryBusyId === item.id}
                                        >
                                          {retryBusyId === item.id ? "重试中…" : "重试"}
                                        </button>
                                        {retryError?.id === item.id ? (
                                          <span className="feed-row__error" role="alert">
                                            <span>{retryError.message}</span>
                                            <button
                                              type="button"
                                              className="feed-row__error-dismiss"
                                              onClick={clearRetryError}
                                              title="关闭提示"
                                              aria-label="关闭错误提示"
                                            >
                                              ×
                                            </button>
                                          </span>
                                        ) : null}
                                      </>
                                    ) : null}
                                  </div>
                                </li>
                              ))}
                            </ul>
                            {outboxTotal > outboxItems.length ? (
                              <div className="feed-load-more">
                                <button
                                  type="button"
                                  className="quiet-button quiet-button--compact"
                                  onClick={() => setOutboxLimit((prev) => prev + 15)}
                                  disabled={outbox.isFetching}
                                >
                                  {outbox.isFetching ? "加载中…" : "加载更多 (+15 条)"}
                                </button>
                              </div>
                            ) : null}
                            {outboxTotal > outboxLimit ? (
                              <p className="panel-footnote">
                                共 {outboxTotal} 条投递记录，仅显示最近 {outboxLimit} 条。
                                <Link to="/notifications/outbox">查看全部</Link>
                              </p>
                            ) : null}
                          </QueryGate>
                        </CollapsiblePanel>
                      )}
                    </SortableDashboardPanel>
                  );
                })}
              </div>
            </SortableContext>

            <DragOverlay dropAnimation={reducedMotion ? null : { duration: 240, easing: BEZIER_CSS.enter }}>
              {activeDragPanel ? (
                <div className="onboarding-card rs-drag-overlay-card">
                  <GripVertical size={15} aria-hidden="true" className="rs-muted" />
                  <strong>{panelMeta[activeDragPanel].title}</strong>
                  {panelMeta[activeDragPanel].count != null ? (
                    <span className="collapsible-panel__count">
                      {panelMeta[activeDragPanel].count}
                    </span>
                  ) : null}
                </div>
              ) : null}
            </DragOverlay>
          </DndContext>
        </LayoutGroup>
      </div>
    </div>
  );
}
