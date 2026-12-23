import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  Bell,
  ChevronDown,
  ChevronRight,
  Copy,
  ExternalLink,
  History,
  Loader2,
  PanelRightOpen,
  RotateCcw,
} from "lucide-react";
import { Fragment, useCallback, useMemo, useState } from "react";

import {
  ConfirmDialog,
  DataTable,
  DetailDrawer,
  EmptyState,
  ErrorAlert,
  ExpandableTableRow,
  FilterToolbar,
  MetricFilterLink,
  MetricGrid,
  ModulePageHeader,
  OverviewPanel,
  Pagination,
  SegmentedActions,
  SemanticStatus,
  buildDrawerNavigation,
  type DrawerNavigationProps,
} from "../../components/module";
import { QueryGate } from "../../components/query-gate";
import { RelativeTime } from "../../components/relative-time";
import { toast } from "../../components/toast";
import { toApiError } from "../../lib/api/errors";
import { channelLabel, outboxErrorHint } from "../../lib/format";
import { useCopyFeedback } from "../../lib/use-copy-feedback";
import { useUrlState } from "../../lib/use-url-state";
import {
  type OutboxItem,
  outboxDeadTotalQueryOptions,
  outboxPagedQueryOptions,
  retryAllDeadOutbox,
  retryOutbox,
} from "./api";
import {
  OUTBOX_STATUS_MAP,
  type TimeRangeFilter,
  isWithinTimeRange,
  sanitizeOutboxBody,
} from "./display";
import { CHANNEL_CATALOG } from "./subscription";
import "./notifications.css";

const PAGE_SIZE = 20;

const OUTBOX_STATUS_FILTERS = [
  { label: "全部", value: "" },
  { label: "待发送", value: "pending" },
  { label: "发送中", value: "sending" },
  { label: "已发送", value: "sent" },
  { label: "投递失败", value: "dead" },
] as const;

interface BatchRetryResult {
  succeeded: number;
  failed: number;
}

function parseTimeRange(raw: string): TimeRangeFilter {
  if (raw === "24h" || raw === "7d" || raw === "30d") return raw;
  return "";
}

function parsePage(raw: string): number {
  const n = Number.parseInt(raw, 10);
  return Number.isFinite(n) && n >= 1 ? n : 1;
}

export function OutboxPage() {
  const queryClient = useQueryClient();

  const [statusFilter, setStatusFilterUrl] = useUrlState("status", "");
  const [channelFilter, setChannelFilterUrl] = useUrlState("channel", "");
  const [searchQuery, setSearchQuery] = useUrlState("q", "");
  const [timeRange, setTimeRange] = useUrlState<TimeRangeFilter>("range", "", parseTimeRange);
  const [pageStr, setPageStr] = useUrlState("page", "1");
  const page = parsePage(pageStr);
  const setPage = useCallback((next: number) => setPageStr(String(Math.max(1, next))), [setPageStr]);

  const setStatusFilter = useCallback(
    (next: string) => {
      setStatusFilterUrl(next);
      setPage(1);
    },
    [setStatusFilterUrl, setPage],
  );

  const setChannelFilter = useCallback(
    (next: string) => {
      setChannelFilterUrl(next);
      setPage(1);
    },
    [setChannelFilterUrl, setPage],
  );

  const [nowMs] = useState(() => Date.now());
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [selectedItem, setSelectedItem] = useState<OutboxItem | null>(null);
  const [retryBusyId, setRetryBusyId] = useState<string | null>(null);
  const [batchRetryResult, setBatchRetryResult] = useState<BatchRetryResult | null>(null);
  const [retryError, setRetryError] = useState<string | null>(null);
  const [retryAllConfirmOpen, setRetryAllConfirmOpen] = useState(false);

  const outbox = useQuery(
    outboxPagedQueryOptions({
      status: statusFilter,
      channelType: channelFilter,
      page,
      perPage: PAGE_SIZE,
    }),
  );

  const deadTotalQuery = useQuery(outboxDeadTotalQueryOptions(channelFilter, statusFilter !== "dead"));
  const totalDead =
    statusFilter === "dead" ? (outbox.data?.total ?? 0) : (deadTotalQuery.data ?? 0);

  const invalidateOutboxAndDashboard = async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["outbox"] }),
      queryClient.invalidateQueries({ queryKey: ["dashboard"] }),
    ]);
  };

  const retry = useMutation({
    mutationFn: (id: string) => retryOutbox(id),
    onMutate: (id) => {
      setRetryBusyId(id);
      setRetryError(null);
    },
    onSettled: () => setRetryBusyId(null),
    onSuccess: async () => {
      await invalidateOutboxAndDashboard();
      toast.success("已重新入队该通知投递");
    },
    onError: (err) => setRetryError(toApiError(err).message || "重试失败"),
  });

  const retryBatchOptions = {
    onMutate: () => setBatchRetryResult(null),
    onSuccess: async (result: BatchRetryResult) => {
      if (result.failed > 0) {
        setBatchRetryResult(result);
      } else {
        toast.success(`已重新排队 ${result.succeeded} 条失败投递。`);
      }
      await invalidateOutboxAndDashboard();
    },
  } as const;

  const rawItems = useMemo(() => outbox.data?.items ?? [], [outbox.data?.items]);

  const filteredItems = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return rawItems.filter((item) => {
      if (!isWithinTimeRange(item.created_at, timeRange, nowMs)) return false;
      if (q) {
        const haystack = [
          item.title,
          item.id,
          item.channel_type,
          item.last_error_code,
          item.body_text,
        ]
          .filter(Boolean)
          .join(" ")
          .toLowerCase();
        if (!haystack.includes(q)) return false;
      }
      return true;
    });
  }, [rawItems, searchQuery, timeRange, nowMs]);

  const retryAllDead = useMutation({
    mutationFn: async (): Promise<BatchRetryResult> => {
      const deadItems = filteredItems.filter((it) => it.status === "dead");
      let succeeded = 0;
      let failed = 0;
      for (const item of deadItems) {
        try {
          await retryOutbox(item.id);
          succeeded += 1;
        } catch {
          failed += 1;
        }
      }
      return { succeeded, failed };
    },
    ...retryBatchOptions,
  });

  const retryAllDeadAcrossPages = useMutation({
    mutationFn: async (): Promise<BatchRetryResult> => {
      const retried = await retryAllDeadOutbox(channelFilter);
      return { succeeded: retried, failed: 0 };
    },
    ...retryBatchOptions,
  });

  const anyRetryPending =
    retry.isPending || retryAllDead.isPending || retryAllDeadAcrossPages.isPending;

  const pageStats = useMemo(() => {
    let sent = 0;
    let active = 0;
    let dead = 0;
    for (const it of filteredItems) {
      if (it.status === "sent") sent += 1;
      else if (it.status === "dead") dead += 1;
      else active += 1;
    }
    return { sent, active, dead };
  }, [filteredItems]);

  const totalItems = outbox.data?.total ?? 0;
  const hasFilters = Boolean(statusFilter || channelFilter || searchQuery || timeRange);

  const clearAllFilters = () => {
    setStatusFilter("");
    setChannelFilter("");
    setSearchQuery("");
    setTimeRange("");
    setPage(1);
  };

  return (
    <div className="rs-module rs-stack">
      <ModulePageHeader
        icon={<History size={20} aria-hidden="true" />}
        title="投递记录"
        actions={
          <div className="notif-header-actions">
            {statusFilter === "dead" && pageStats.dead > 0 ? (
              <button
                type="button"
                className="secondary-button"
                disabled={anyRetryPending}
                onClick={() => retryAllDead.mutate()}
              >
                {retryAllDead.isPending ? (
                  <>
                    <Loader2 size={14} className="spin" aria-hidden="true" /> 重试中…
                  </>
                ) : (
                  <>
                    <RotateCcw size={14} aria-hidden="true" /> 重试本页失败 ({pageStats.dead})
                  </>
                )}
              </button>
            ) : null}
            {totalDead > 0 ? (
              <button
                type="button"
                className="primary-button"
                disabled={anyRetryPending}
                onClick={() => setRetryAllConfirmOpen(true)}
              >
                {retryAllDeadAcrossPages.isPending ? (
                  <>
                    <Loader2 size={14} className="spin" aria-hidden="true" /> 重新排队中…
                  </>
                ) : (
                  <>
                    <RotateCcw size={14} aria-hidden="true" /> 重试全部失败 ({totalDead})
                  </>
                )}
              </button>
            ) : null}
            <Link to="/notifications" className="quiet-button">
              <Bell size={15} aria-hidden="true" />
              渠道配置
            </Link>
          </div>
        }
      />

      <OverviewPanel title="投递状态总览">
        <MetricGrid>
          <MetricFilterLink
            label="总投递记录"
            value={totalItems}
            rail="accent"
            active={statusFilter === ""}
            onClick={() => setStatusFilter("")}
          />
          <MetricFilterLink
            label="本页已发送"
            value={pageStats.sent}
            rail="success"
            active={statusFilter === "sent"}
            onClick={() => setStatusFilter(statusFilter === "sent" ? "" : "sent")}
          />
          <MetricFilterLink
            label="本页待发/发送中"
            value={pageStats.active}
            rail="warning"
            active={statusFilter === "pending"}
            onClick={() => setStatusFilter(statusFilter === "pending" ? "" : "pending")}
          />
          <MetricFilterLink
            label="死信失败"
            value={totalDead}
            rail="danger"
            active={statusFilter === "dead"}
            onClick={() => setStatusFilter(statusFilter === "dead" ? "" : "dead")}
          />
        </MetricGrid>
      </OverviewPanel>

      <FilterToolbar>
        <div className="outbox-status-filters" role="group" aria-label="按状态筛选">
          {OUTBOX_STATUS_FILTERS.map((opt) => (
            <button
              key={opt.value || "all"}
              type="button"
              className={`quiet-button${statusFilter === opt.value ? " active" : ""}`}
              aria-pressed={statusFilter === opt.value}
              onClick={() => setStatusFilter(opt.value)}
            >
              {opt.label}
            </button>
          ))}
        </div>
        <input
          type="search"
          aria-label="搜索投递记录"
          value={searchQuery}
          onChange={(e) => setSearchQuery(e.target.value)}
          placeholder="搜索通知标题、事件关键词或错误码…"
        />
        <select
          aria-label="按渠道筛选"
          value={channelFilter}
          onChange={(e) => setChannelFilter(e.target.value)}
        >
          <option value="">全部渠道</option>
          {CHANNEL_CATALOG.map((meta) => (
            <option key={meta.type} value={meta.type}>
              {meta.title}
            </option>
          ))}
        </select>
        <select
          aria-label="按时间范围筛选"
          value={timeRange}
          onChange={(e) => setTimeRange(parseTimeRange(e.target.value))}
        >
          <option value="">全部时间</option>
          <option value="24h">近 24 小时</option>
          <option value="7d">近 7 天</option>
          <option value="30d">近 30 天</option>
        </select>
        {hasFilters ? (
          <button type="button" className="quiet-button" onClick={clearAllFilters}>
            清空筛选
          </button>
        ) : null}
      </FilterToolbar>

      {retryError ? <ErrorAlert title="重试失败" message={retryError} /> : null}
      {batchRetryResult && batchRetryResult.failed > 0 ? (
        <ErrorAlert
          title="批量重试未全部成功"
          message={`已重新排队 ${batchRetryResult.succeeded} 条，另有 ${batchRetryResult.failed} 条失败；请查看错误码后重试。`}
        />
      ) : null}

      <QueryGate
        query={outbox}
        errorTitle="无法加载投递记录"
        isEmpty={filteredItems.length === 0}
        emptyState={
          <EmptyState
            illustration="mailbox"
            title="没有投递记录"
            description={
              hasFilters
                ? "当前筛选条件下没有匹配的投递记录。"
                : "配置通知渠道后，实时通知会进入投递队列。"
            }
            action={
              hasFilters ? (
                <button type="button" className="primary-button" onClick={clearAllFilters}>
                  清空筛选
                </button>
              ) : undefined
            }
          />
        }
      >
        <DataTable
          ariaLabel="通知投递记录表"
          head={
            <tr>
              <th>状态</th>
              <th>渠道</th>
              <th>通知标题与错误</th>
              <th>尝试</th>
              <th>创建时间</th>
              <th>操作</th>
            </tr>
          }
        >
          {filteredItems.map((item) => {
            const isExpanded = expandedId === item.id;
            const sanitizedBody = sanitizeOutboxBody(item);
            const errorHint = item.last_error_code ? outboxErrorHint(item.last_error_code) : "";
            return (
              <Fragment key={item.id}>
                <tr aria-busy={retryBusyId === item.id ? "true" : undefined}>
                  <td>
                    <SemanticStatus value={item.status} statusMap={OUTBOX_STATUS_MAP} />
                  </td>
                  <td>{channelLabel(item.channel_type) || "未知"}</td>
                  <td>
                    <div className="outbox-title-cell">
                      <span className="outbox-title-main" title={item.title || item.id}>
                        {item.title || item.id}
                      </span>
                      {item.last_error_code ? (
                        <span
                          className="outbox-error-code"
                          title={errorHint || item.last_error_code}
                        >
                          {item.last_error_code}
                        </span>
                      ) : null}
                    </div>
                  </td>
                  <td className="rs-mono">{item.attempt_count} 次</td>
                  <td>
                    {item.created_at ? <RelativeTime date={item.created_at} /> : "—"}
                  </td>
                  <td>
                    <SegmentedActions
                      items={[
                        {
                          key: "expand",
                          label: isExpanded ? "收起" : "摘要",
                          icon: isExpanded ? (
                            <ChevronDown size={13} aria-hidden="true" />
                          ) : (
                            <ChevronRight size={13} aria-hidden="true" />
                          ),
                          onClick: () => setExpandedId(isExpanded ? null : item.id),
                        },
                        {
                          key: "detail",
                          label: "详情",
                          ariaLabel: `查看投递详情：${item.title || item.id}`,
                          icon: <PanelRightOpen size={13} aria-hidden="true" />,
                          onClick: () => setSelectedItem(item),
                        },
                        ...(item.status === "dead"
                          ? [
                              {
                                key: "retry",
                                label: retryBusyId === item.id ? "重试中…" : "重试",
                                ariaLabel: `重试投递：${item.title || item.id}`,
                                icon: <RotateCcw size={13} aria-hidden="true" />,
                                accent: true,
                                disabled: anyRetryPending,
                                onClick: () => retry.mutate(item.id),
                              },
                            ]
                          : []),
                      ]}
                    />
                  </td>
                </tr>
                {isExpanded ? (
                  <ExpandableTableRow colSpan={6}>
                    <div className="outbox-expanded">
                      <div className="outbox-expanded__meta">
                        <span>投递 ID: <code>{item.id}</code></span>
                        {item.last_error_code ? (
                          <span>错误归因: {errorHint || item.last_error_code}</span>
                        ) : null}
                        {item.html_url ? (
                          <a href={item.html_url} target="_blank" rel="noopener noreferrer">
                            关联链接 <ExternalLink size={12} aria-hidden="true" />
                          </a>
                        ) : null}
                      </div>
                      {sanitizedBody ? (
                        <pre className="outbox-expanded__body">{sanitizedBody}</pre>
                      ) : (
                        <span className="rs-muted">无正文摘要</span>
                      )}
                    </div>
                  </ExpandableTableRow>
                ) : null}
              </Fragment>
            );
          })}
        </DataTable>

        <Pagination
          page={page}
          total={totalItems}
          size={PAGE_SIZE}
          setPage={setPage}
        />
      </QueryGate>

      <OutboxDetailDrawer
        item={selectedItem}
        navigation={buildDrawerNavigation(
          filteredItems,
          selectedItem?.id,
          (it) => it.id,
          (id) => setSelectedItem(filteredItems.find((it) => it.id === id) ?? null),
        )}
        onClose={() => setSelectedItem(null)}
        onRetry={(id) => retry.mutate(id)}
        retryDisabled={anyRetryPending}
      />

      <ConfirmDialog
        open={retryAllConfirmOpen}
        title="重新排队全部失败投递"
        message={`确定要重新排队全部 ${totalDead} 条失败投递吗？${channelFilter ? `仅重新排队${channelLabel(channelFilter)}渠道，` : ""}一次性入队后立即进入投递队列。`}
        confirmLabel="重新排队"
        busy={retryAllDeadAcrossPages.isPending}
        busyLabel="重新排队中…"
        onConfirm={async () => {
          await retryAllDeadAcrossPages.mutateAsync();
          setRetryAllConfirmOpen(false);
        }}
        onCancel={() => setRetryAllConfirmOpen(false)}
      />
    </div>
  );
}

function OutboxDetailDrawer({
  item,
  navigation,
  onClose,
  onRetry,
  retryDisabled,
}: {
  item: OutboxItem | null;
  navigation?: DrawerNavigationProps;
  onClose: () => void;
  onRetry: (id: string) => void;
  retryDisabled: boolean;
}) {
  const { isCopied: copiedId, copy: copyText } = useCopyFeedback();

  if (!item) return null;

  const sanitizedBody = sanitizeOutboxBody(item);
  const errorHint = item.last_error_code ? outboxErrorHint(item.last_error_code) : "";

  return (
    <DetailDrawer
      open={Boolean(item)}
      ariaLabel="投递详情"
      eyebrow="通知投递记录"
      title={item.title || "（无标题）"}
      subtitle={`${channelLabel(item.channel_type) || "未知渠道"} · 尝试 ${item.attempt_count} 次`}
      bodyKey={item.id}
      navigation={navigation}
      onClose={onClose}
      footer={
        item.status === "dead" ? (
          <button
            type="button"
            className="primary-button"
            disabled={retryDisabled}
            onClick={() => onRetry(item.id)}
          >
            <RotateCcw size={14} aria-hidden="true" />
            立即重试此投递
          </button>
        ) : undefined
      }
    >
      <dl className="drawer-panel__body">
        <div className="drawer-field">
          <dt>投递状态</dt>
          <dd>
            <SemanticStatus value={item.status} statusMap={OUTBOX_STATUS_MAP} />
          </dd>
        </div>
        {item.last_error_code ? (
          <div className="drawer-field">
            <dt>错误原因</dt>
            <dd>
              <code>{item.last_error_code}</code>
              {errorHint ? <p className="field-hint">{errorHint}</p> : null}
            </dd>
          </div>
        ) : null}
        {sanitizedBody ? (
          <div className="drawer-field">
            <dt>请求摘要（已脱敏）</dt>
            <dd>
              <pre className="outbox-expanded__body">{sanitizedBody}</pre>
            </dd>
          </div>
        ) : null}
        {item.next_attempt_at ? (
          <div className="drawer-field">
            <dt>下次重试</dt>
            <dd>
              <RelativeTime date={item.next_attempt_at} />
            </dd>
          </div>
        ) : null}
        {item.html_url ? (
          <div className="drawer-field">
            <dt>关联链接</dt>
            <dd>
              <a href={item.html_url} target="_blank" rel="noopener noreferrer">
                {item.html_url}
              </a>
            </dd>
          </div>
        ) : null}
        <div className="drawer-field">
          <dt>创建时间</dt>
          <dd>{item.created_at ? new Date(item.created_at).toLocaleString("zh-CN") : "—"}</dd>
        </div>
        <div className="drawer-field">
          <dt>最后更新</dt>
          <dd>{item.updated_at ? new Date(item.updated_at).toLocaleString("zh-CN") : "—"}</dd>
        </div>
        <div className="drawer-field">
          <dt>投递 ID</dt>
          <dd>
            <code>{item.id}</code>{" "}
            <button
              type="button"
              className="quiet-button quiet-button--compact"
              onClick={() => void copyText("id", item.id)}
              aria-label="复制投递 ID"
            >
              <Copy size={12} aria-hidden="true" />
              {copiedId("id") ? "已复制" : "复制"}
            </button>
          </dd>
        </div>
      </dl>
    </DetailDrawer>
  );
}
