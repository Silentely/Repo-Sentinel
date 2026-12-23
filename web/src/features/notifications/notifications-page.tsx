import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  Bell,
  Copy,
  History,
  Send,
  Settings2,
  Sparkles,
  Trash2,
} from "lucide-react";
import { useMemo, useState } from "react";

import {
  ConfirmDialog,
  DataTable,
  EmptyState,
  EnableDisableButton,
  ErrorAlert,
  FilterToolbar,
  MetricFilterLink,
  MetricGrid,
  ModulePageHeader,
  ModuleStatusIndicator,
  OverviewPanel,
  ResourceCard,
  ResourceCardGrid,
  SegmentedActions,
  SemanticStatus,
  SettingsSection,
  ViewModeSwitch,
  type ViewMode,
} from "../../components/module";
import { QueryGate } from "../../components/query-gate";
import { toast } from "../../components/toast";
import { toApiError } from "../../lib/api/errors";
import { channelLabel } from "../../lib/format";
import { useCopyFeedback } from "../../lib/use-copy-feedback";
import { useUrlState } from "../../lib/use-url-state";
import { NotificationSimulatorDrawer } from "../monitor/components/notification-simulator-drawer";
import {
  type ChannelType,
  type NotificationChannelRow,
  type TestScenario,
  channelsQueryOptions,
  deleteChannel,
  jevConfigQueryOptions,
  outboxDeadTotalQueryOptions,
  settingsQueryOptions,
  testChannel,
  toggleChannel,
} from "./api";
import { ChannelConfigDrawer } from "./channel-config-drawer";
import {
  CHANNEL_STATUS_MAP,
  resolveChannelStatus,
  resolveQuietHoursLabel,
  sanitizeTargetPreview,
} from "./display";
import { CHANNEL_CATALOG, subscriptionSummary } from "./subscription";
import "./notifications.css";

const VIEW_MODE_STORAGE_KEY = "rs.notifications.viewMode";

type ChannelStatusFilter = "all" | "enabled" | "disabled" | "unconfigured";

function parseStatusFilter(raw: string): ChannelStatusFilter {
  if (raw === "enabled" || raw === "disabled" || raw === "unconfigured") return raw;
  return "all";
}

function loadInitialViewMode(): ViewMode {
  try {
    const saved = window.localStorage.getItem(VIEW_MODE_STORAGE_KEY);
    if (saved === "list" || saved === "cards") return saved;
  } catch {
    // ignore storage errors
  }
  return "cards";
}

interface ChannelEntry {
  type: ChannelType;
  title: string;
  shortDesc: string;
  status: "enabled" | "disabled" | "unconfigured";
  row?: NotificationChannelRow;
}

export function NotificationsPage() {
  const queryClient = useQueryClient();
  const channels = useQuery(channelsQueryOptions);
  const settings = useQuery(settingsQueryOptions);
  const jevConfig = useQuery(jevConfigQueryOptions);
  const deadTotal = useQuery(outboxDeadTotalQueryOptions("", true));

  const routingEnabled = jevConfig.data
    ? jevConfig.data.enabled && jevConfig.data.routing_enabled
    : true;

  const [searchQuery, setSearchQuery] = useUrlState("q", "");
  const [typeFilter, setTypeFilter] = useUrlState("type", "");
  const [statusFilter, setStatusFilter] = useUrlState<ChannelStatusFilter>(
    "status",
    "all",
    parseStatusFilter,
  );
  const [viewMode, setViewModeState] = useState<ViewMode>(loadInitialViewMode);
  const [drawerChannelType, setDrawerChannelType] = useState<ChannelType | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<ChannelType | null>(null);
  const [simulatorOpen, setSimulatorOpen] = useState(false);
  const [error, setError] = useState("");
  const { isCopied: copiedTarget, copy: copyTarget } = useCopyFeedback();

  const setViewMode = (mode: ViewMode) => {
    setViewModeState(mode);
    try {
      window.localStorage.setItem(VIEW_MODE_STORAGE_KEY, mode);
    } catch {
      // ignore storage errors
    }
  };

  const invalidateAll = async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["channels"] }),
      queryClient.invalidateQueries({ queryKey: ["dashboard"] }),
      queryClient.invalidateQueries({ queryKey: ["system-settings"] }),
    ]);
  };

  const channelItems = useMemo(() => channels.data?.items ?? [], [channels.data?.items]);
  const channelsByType = useMemo(
    () => new Map(channelItems.map((ch) => [ch.channel_type, ch])),
    [channelItems],
  );

  const entries: ChannelEntry[] = useMemo(
    () =>
      CHANNEL_CATALOG.map((meta) => {
        const row = channelsByType.get(meta.type);
        return {
          type: meta.type,
          title: meta.title,
          shortDesc: meta.shortDesc,
          status: resolveChannelStatus(row),
          row,
        };
      }),
    [channelsByType],
  );

  const stats = useMemo(() => {
    let enabled = 0;
    let disabled = 0;
    let unconfigured = 0;
    for (const item of entries) {
      if (item.status === "enabled") enabled += 1;
      else if (item.status === "disabled") disabled += 1;
      else unconfigured += 1;
    }
    return { enabled, disabled, unconfigured };
  }, [entries]);

  const filteredEntries = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return entries.filter((entry) => {
      if (typeFilter && entry.type !== typeFilter) return false;
      if (statusFilter !== "all" && entry.status !== statusFilter) return false;
      if (q) {
        const haystack = [
          entry.title,
          entry.type,
          entry.shortDesc,
          entry.row?.target ?? "",
        ]
          .join(" ")
          .toLowerCase();
        if (!haystack.includes(q)) return false;
      }
      return true;
    });
  }, [entries, searchQuery, typeFilter, statusFilter]);

  const testMut = useMutation({
    mutationFn: ({ type, scenario }: { type: ChannelType; scenario?: TestScenario }) =>
      testChannel(type, scenario),
    onSuccess: (_data, { type, scenario }) => {
      const scenarioText =
        scenario === "security_alert"
          ? "（安全高危场景）"
          : scenario === "ci_failure"
            ? "（CI 失败场景）"
            : scenario === "periodic_digest"
              ? "（周期简报场景）"
              : "";
      toast.success(`${channelLabel(type)} 测试通知已发送${scenarioText}，请检查您的通知渠道。`);
      setError("");
    },
    onError: (err) => setError(toApiError(err).message || "测试通知发送失败"),
  });

  const toggleMut = useMutation({
    mutationFn: ({ type, enabled }: { type: ChannelType; enabled: boolean }) =>
      toggleChannel(type, enabled),
    onSuccess: async (_data, { type, enabled }) => {
      setError("");
      await invalidateAll();
      toast.success(`${channelLabel(type)} 渠道已${enabled ? "启用" : "停用"}。`, {
        action: {
          label: "撤销",
          onClick: async () => {
            await toggleChannel(type, !enabled);
            await invalidateAll();
            toast.info(`已撤销 ${channelLabel(type)} 状态切换`);
          },
        },
      });
    },
    onError: (err) => setError(toApiError(err).message || "切换渠道状态失败"),
  });

  const deleteMut = useMutation({
    mutationFn: (type: ChannelType) => deleteChannel(type),
    onSuccess: async (_data, type) => {
      toast.success(`${channelLabel(type)} 渠道已删除。`);
      setError("");
      await invalidateAll();
    },
    onError: (err) => setError(toApiError(err).message || "删除渠道失败"),
  });

  const testingType = testMut.isPending ? testMut.variables?.type : undefined;
  const togglingType = toggleMut.isPending ? toggleMut.variables?.type : undefined;
  const digestTime = String(settings.data?.["digest.local_time"] ?? "09:00");
  const digestTz = String(settings.data?.["admin.timezone"] ?? "UTC");

  const hasFilters = Boolean(searchQuery || typeFilter || statusFilter !== "all");

  return (
    <div className="rs-module rs-stack">
      <ModulePageHeader
        icon={<Bell size={20} aria-hidden="true" />}
        title="通知渠道"
        actions={
          <div className="notif-header-actions">
            <ModuleStatusIndicator
              active={stats.enabled > 0}
              label={stats.enabled > 0 ? `${stats.enabled} 个渠道运行中` : "尚未启用渠道"}
            />
            <button
              type="button"
              className="secondary-button"
              onClick={() => setSimulatorOpen(true)}
            >
              <Sparkles size={15} aria-hidden="true" />
              通知效果模拟器
            </button>
            <Link to="/notifications/outbox" className="quiet-button">
              <History size={15} aria-hidden="true" />
              投递记录
            </Link>
          </div>
        }
      />

      {error ? <ErrorAlert title="操作失败" message={error} /> : null}

      <OverviewPanel title="渠道状态总览">
        <MetricGrid>
          <MetricFilterLink
            label="已启用渠道"
            value={stats.enabled}
            rail="success"
            active={statusFilter === "enabled"}
            onClick={() => setStatusFilter(statusFilter === "enabled" ? "all" : "enabled")}
          />
          <MetricFilterLink
            label="已停用渠道"
            value={stats.disabled}
            rail="warning"
            active={statusFilter === "disabled"}
            onClick={() => setStatusFilter(statusFilter === "disabled" ? "all" : "disabled")}
          />
          <MetricFilterLink
            label="未配置渠道"
            value={stats.unconfigured}
            rail="accent"
            active={statusFilter === "unconfigured"}
            onClick={() =>
              setStatusFilter(statusFilter === "unconfigured" ? "all" : "unconfigured")
            }
          />
          <Link
            to="/notifications/outbox"
            search={{ status: "dead" }}
            className="rs-metric-card rs-metric-card--clickable"
            data-rail="danger"
            style={{ textDecoration: "none" }}
          >
            <dt>死信失败投递</dt>
            <dd>{deadTotal.data ?? 0}</dd>
          </Link>
        </MetricGrid>
      </OverviewPanel>

      <FilterToolbar>
        <input
          type="search"
          aria-label="搜索通知渠道"
          value={searchQuery}
          onChange={(e) => setSearchQuery(e.target.value)}
          placeholder="搜索渠道名称、类型或目标地址…"
        />
        <select
          aria-label="按渠道类型筛选"
          value={typeFilter}
          onChange={(e) => setTypeFilter(e.target.value)}
        >
          <option value="">全部类型</option>
          {CHANNEL_CATALOG.map((meta) => (
            <option key={meta.type} value={meta.type}>
              {meta.title}
            </option>
          ))}
        </select>
        <select
          aria-label="按状态筛选"
          value={statusFilter}
          onChange={(e) => setStatusFilter(parseStatusFilter(e.target.value))}
        >
          <option value="all">全部状态</option>
          <option value="enabled">已启用</option>
          <option value="disabled">已停用</option>
          <option value="unconfigured">未配置</option>
        </select>
        {hasFilters ? (
          <button
            type="button"
            className="quiet-button"
            onClick={() => {
              setSearchQuery("");
              setTypeFilter("");
              setStatusFilter("all");
            }}
          >
            清空筛选
          </button>
        ) : null}
        <ViewModeSwitch value={viewMode} onChange={setViewMode} />
      </FilterToolbar>

      <QueryGate
        query={channels}
        errorTitle="无法加载通知渠道"
        isEmpty={filteredEntries.length === 0}
        emptyState={
          <EmptyState
            illustration="mailbox"
            title="没有匹配的渠道"
            description="请调整搜索关键词或状态筛选条件。"
            action={
              hasFilters ? (
                <button
                  type="button"
                  className="primary-button"
                  onClick={() => {
                    setSearchQuery("");
                    setTypeFilter("");
                    setStatusFilter("all");
                  }}
                >
                  清空筛选
                </button>
              ) : undefined
            }
          />
        }
      >
        {viewMode === "cards" ? (
          <ResourceCardGrid ariaLabel="通知渠道卡片列表">
            {filteredEntries.map((entry) => {
              const row = entry.row;
              return (
                <ResourceCard
                  key={entry.type}
                  disabled={entry.status === "disabled"}
                  header={
                    <div className="notif-channel-title">
                      <span className="notif-channel-name">{entry.title}</span>
                      <span className="notif-channel-sub">{entry.shortDesc}</span>
                    </div>
                  }
                  badges={<SemanticStatus value={entry.status} statusMap={CHANNEL_STATUS_MAP} />}
                  footerLeft={
                    <SegmentedActions
                      items={[
                        {
                          key: "config",
                          label: row ? "配置" : "启用配置",
                          icon: <Settings2 size={13} aria-hidden="true" />,
                          accent: !row,
                          onClick: () => setDrawerChannelType(entry.type),
                        },
                        ...(row
                          ? [
                              {
                                key: "test",
                                label: testingType === entry.type ? "发送中…" : "测试",
                                icon: <Send size={13} aria-hidden="true" />,
                                disabled: testingType === entry.type || !row.enabled,
                                onClick: () =>
                                  testMut.mutate({ type: entry.type, scenario: "default" }),
                              },
                            ]
                          : []),
                      ]}
                    />
                  }
                  footerActions={
                    row ? (
                      <div className="notif-header-actions">
                        <EnableDisableButton
                          variant="icon"
                          disabledState={!row.enabled}
                          pending={togglingType === entry.type}
                          enableLabel={`启用 ${entry.title}`}
                          disableLabel={`停用 ${entry.title}`}
                          onToggle={() =>
                            toggleMut.mutate({ type: entry.type, enabled: !row.enabled })
                          }
                        />
                        <button
                          type="button"
                          className="quiet-button quiet-button--compact quiet-button--danger"
                          aria-label={`删除 ${entry.title}`}
                          disabled={deleteMut.isPending && deleteMut.variables === entry.type}
                          onClick={() => setDeleteTarget(entry.type)}
                        >
                          <Trash2 size={13} aria-hidden="true" />
                        </button>
                      </div>
                    ) : null
                  }
                >
                  <div className="notif-card-meta">
                    <div className="notif-card-row">
                      <span>目标</span>
                      <code title={row?.target || undefined}>
                        {row?.target ? sanitizeTargetPreview(row.target) : "未配置"}
                      </code>
                    </div>
                    <div className="notif-card-row">
                      <span>凭据</span>
                      <span>
                        {row ? (row.secret_configured ? "密钥已配置" : "无密钥") : "—"}
                      </span>
                    </div>
                    <div className="notif-card-row">
                      <span>订阅规则</span>
                      <span title={row ? subscriptionSummary(row.event_kinds, row.digest_enabled) : undefined}>
                        {row ? subscriptionSummary(row.event_kinds, row.digest_enabled) : "尚未配置"}
                      </span>
                    </div>
                    <div className="notif-card-row">
                      <span>静默时段</span>
                      <span>{resolveQuietHoursLabel(row)}</span>
                    </div>
                  </div>
                </ResourceCard>
              );
            })}
          </ResourceCardGrid>
        ) : (
          <DataTable
            ariaLabel="通知渠道列表"
            head={
              <tr>
                <th>渠道</th>
                <th>状态</th>
                <th>目标地址</th>
                <th>订阅与静默规则</th>
                <th>操作</th>
              </tr>
            }
          >
            {filteredEntries.map((entry) => {
              const row = entry.row;
              return (
                <tr key={entry.type}>
                  <td>
                    <div className="notif-channel-title">
                      <span className="notif-channel-name">{entry.title}</span>
                      <span className="notif-channel-sub">
                        {row ? (row.secret_configured ? "密钥已配置" : "无密钥") : entry.shortDesc}
                      </span>
                    </div>
                  </td>
                  <td>
                    <SemanticStatus value={entry.status} statusMap={CHANNEL_STATUS_MAP} />
                  </td>
                  <td>
                    <div className="notif-target-cell">
                      <span className="notif-target-text" title={row?.target || undefined}>
                        {row?.target ? sanitizeTargetPreview(row.target) : "—"}
                      </span>
                      {row?.target ? (
                        <button
                          type="button"
                          className="quiet-button quiet-button--compact"
                          aria-label={`复制 ${entry.title} 目标`}
                          onClick={() => void copyTarget(entry.type, row.target)}
                        >
                          <Copy size={12} aria-hidden="true" />
                          {copiedTarget(entry.type) ? "已复制" : "复制"}
                        </button>
                      ) : null}
                    </div>
                  </td>
                  <td>
                    <div className="notif-summary-cell">
                      {row ? (
                        <>
                          <div>{subscriptionSummary(row.event_kinds, row.digest_enabled)}</div>
                          <div>静默时段：{resolveQuietHoursLabel(row)}</div>
                        </>
                      ) : (
                        <span>尚未配置订阅规则</span>
                      )}
                    </div>
                  </td>
                  <td>
                    <div className="notif-header-actions">
                      <SegmentedActions
                        items={[
                          {
                            key: "config",
                            label: row ? "配置" : "启用配置",
                            icon: <Settings2 size={13} aria-hidden="true" />,
                            accent: !row,
                            onClick: () => setDrawerChannelType(entry.type),
                          },
                          ...(row
                            ? [
                                {
                                  key: "test",
                                  label: testingType === entry.type ? "发送中…" : "测试",
                                  icon: <Send size={13} aria-hidden="true" />,
                                  disabled: testingType === entry.type || !row.enabled,
                                  onClick: () =>
                                    testMut.mutate({ type: entry.type, scenario: "default" }),
                                },
                              ]
                            : []),
                        ]}
                      />
                      {row ? (
                        <>
                          <EnableDisableButton
                            variant="icon"
                            disabledState={!row.enabled}
                            pending={togglingType === entry.type}
                            enableLabel={`启用 ${entry.title}`}
                            disableLabel={`停用 ${entry.title}`}
                            onToggle={() =>
                              toggleMut.mutate({ type: entry.type, enabled: !row.enabled })
                            }
                          />
                          <button
                            type="button"
                            className="quiet-button quiet-button--compact quiet-button--danger"
                            aria-label={`删除 ${entry.title}`}
                            disabled={deleteMut.isPending && deleteMut.variables === entry.type}
                            onClick={() => setDeleteTarget(entry.type)}
                          >
                            <Trash2 size={13} aria-hidden="true" />
                          </button>
                        </>
                      ) : null}
                    </div>
                  </td>
                </tr>
              );
            })}
          </DataTable>
        )}
      </QueryGate>

      <SettingsSection legend="定期汇总调度">
        <p className="field-hint">
          每日简报将于 <strong>{digestTime}</strong>（时区 <code>{digestTz}</code>）统一合并发送；在各渠道配置抽屉中勾选「接收定期汇总」即可生效。如需调整发送时刻或时区，请前往{" "}
          <Link to="/settings">系统设置 → 运行偏好</Link>。
        </p>
      </SettingsSection>

      <ChannelConfigDrawer
        open={drawerChannelType !== null}
        channelType={drawerChannelType}
        channel={drawerChannelType ? channelsByType.get(drawerChannelType) : undefined}
        settings={settings.data}
        routingEnabled={routingEnabled}
        testPending={testingType === drawerChannelType && drawerChannelType !== null}
        onTest={(type, scenario) => testMut.mutate({ type, scenario })}
        onSaved={async (msg) => {
          toast.success(msg);
          setError("");
          await invalidateAll();
        }}
        onClose={() => setDrawerChannelType(null)}
      />

      <ConfirmDialog
        open={deleteTarget !== null}
        title="删除渠道"
        message={
          deleteTarget
            ? `确定要删除 ${channelLabel(deleteTarget)} 渠道吗？删除后该渠道的待投递记录将无法继续发送。`
            : ""
        }
        confirmLabel="删除"
        danger
        busy={deleteMut.isPending}
        busyLabel="删除中…"
        onConfirm={async () => {
          const target = deleteTarget;
          if (!target) return;
          await deleteMut.mutateAsync(target);
          setDeleteTarget(null);
        }}
        onCancel={() => setDeleteTarget(null)}
      />

      <NotificationSimulatorDrawer
        open={simulatorOpen}
        onClose={() => setSimulatorOpen(false)}
      />
    </div>
  );
}
