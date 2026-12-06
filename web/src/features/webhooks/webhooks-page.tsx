import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ChevronDown,
  ChevronRight,
  Eye,
  Play,
  RefreshCw,
  RotateCcw,
  Webhook,
} from "lucide-react";
import { Fragment, useCallback, useMemo, useState } from "react";

import {
  DataTable,
  EmptyState,
  ErrorAlert,
  ExpandableTableRow,
  FilterToolbar,
  MetricFilterLink,
  MetricGrid,
  ModulePageHeader,
  ModuleStatusIndicator,
  Pagination,
  PermissionNotice,
  RepositorySelector,
  SegmentedActions,
  SemanticStatus,
} from "../../components/module";
import { QueryGate } from "../../components/query-gate";
import { RelativeTime } from "../../components/relative-time";
import { ApiError, toApiError } from "../../lib/api/errors";
import { useAutoDismiss } from "../../lib/use-auto-dismiss";
import { useUrlState } from "../../lib/use-url-state";
import {
  type Installation,
  type Repository,
  installationsQueryOptions,
  replayWebhookDelivery,
  repositoriesQueryOptions,
  webhookDeliveriesQueryOptions,
} from "./api";
import {
  SIGNATURE_STATUS_MAP,
  type SignatureFilter,
  type TimeRangeFilter,
  WEBHOOK_STATUS_MAP,
  type WebhookStatusFilter,
  computeWebhookMetrics,
  isWithinTimeRange,
  parseSignatureFilter,
  parseStatusFilter,
  parseTimeRange,
  resolveDeliveryInstallation,
  resolveSignatureStatus,
} from "./display";
import { LiveInspectorPanel } from "./live-inspector-panel";
import { WebhookDetailDrawer } from "./webhook-detail-drawer";
import { WebhookExpandedPanel } from "./webhook-expanded-panel";
import "./webhooks.css";

const PAGE_SIZE = 20;

const STATUS_OPTIONS: Array<{ label: string; value: WebhookStatusFilter }> = [
  { label: "全部", value: "" },
  { label: "已接收", value: "accepted" },
  { label: "已处理", value: "processed" },
  { label: "处理失败", value: "failed" },
];

function parsePage(raw: string): number {
  const n = Number.parseInt(raw, 10);
  return Number.isFinite(n) && n >= 1 ? n : 1;
}

export function WebhookDeliveriesPage() {
  const queryClient = useQueryClient();

  const [searchQuery, setSearchQuery] = useUrlState("q", "");
  const [statusFilter, setStatusFilterUrl] = useUrlState<WebhookStatusFilter>(
    "status",
    "",
    parseStatusFilter,
  );
  const [eventTypeFilter, setEventTypeFilter] = useUrlState("event_type", "");
  const [repoFilter, setRepoFilter] = useUrlState("repo", "");
  const [sigFilter, setSigFilterUrl] = useUrlState<SignatureFilter>(
    "sig",
    "",
    parseSignatureFilter,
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

  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [notice, setNotice] = useAutoDismiss();
  const [actionError, setActionError] = useState("");
  const [nowMs] = useState(() => Date.now());

  const listQuery = useQuery(
    webhookDeliveriesQueryOptions({
      page,
      per_page: PAGE_SIZE,
      status: statusFilter,
      event_type: eventTypeFilter,
      repository: repoFilter,
    }),
  );

  const reposQuery = useQuery(repositoriesQueryOptions);
  const installationsQuery = useQuery(installationsQueryOptions);

  const repoByFullName = useMemo(() => {
    const map = new Map<string, Repository>();
    for (const r of reposQuery.data?.items ?? []) {
      map.set(r.full_name.toLowerCase(), r);
    }
    return map;
  }, [reposQuery.data?.items]);

  const installationById = useMemo(() => {
    const map = new Map<string, Installation>();
    for (const inst of installationsQuery.data?.items ?? []) {
      map.set(inst.id, inst);
    }
    return map;
  }, [installationsQuery.data?.items]);

  const repoOptions = useMemo(
    () =>
      (reposQuery.data?.items ?? []).map((r) => ({
        value: r.full_name,
        label: r.full_name,
      })),
    [reposQuery.data?.items],
  );

  const replayMut = useMutation({
    mutationFn: (id: string) => replayWebhookDelivery(id),
    onSuccess: (data) => {
      setNotice(`Webhook 已重放并重新排队处理（ID: ${data.delivery_id}）`);
      setActionError("");
      void queryClient.invalidateQueries({ queryKey: ["webhook-deliveries"] });
    },
    onError: (err) => {
      setActionError(toApiError(err).message || "重放失败");
    },
  });

  const rawItems = useMemo(() => listQuery.data?.items ?? [], [listQuery.data?.items]);
  const total = listQuery.data?.total ?? 0;
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE));

  const filteredItems = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return rawItems.filter((item) => {
      if (sigFilter && resolveSignatureStatus(item) !== sigFilter) {
        return false;
      }
      if (timeRange && !isWithinTimeRange(item.received_at, timeRange, nowMs)) {
        return false;
      }
      if (!q) return true;
      const haystack = [
        item.delivery_id,
        item.event_type,
        item.action ?? "",
        item.repository_full_name ?? "",
        item.error_code ?? "",
        item.last_error_code ?? "",
      ]
        .join(" ")
        .toLowerCase();
      return haystack.includes(q);
    });
  }, [rawItems, searchQuery, sigFilter, timeRange, nowMs]);

  const metrics = useMemo(() => computeWebhookMetrics(rawItems, total), [rawItems, total]);

  const hasActiveFilters = Boolean(
    searchQuery || statusFilter || eventTypeFilter || repoFilter || sigFilter || timeRange,
  );

  const clearAllFilters = () => {
    setSearchQuery("");
    setStatusFilterUrl("");
    setEventTypeFilter("");
    setRepoFilter("");
    setSigFilterUrl("");
    setTimeRangeUrl("");
    setPage(1);
  };

  const toggleExpand = (id: string) => {
    setExpandedIds((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  const isForbidden =
    listQuery.isError && listQuery.error instanceof ApiError && listQuery.error.status === 403;

  return (
    <div className="webhooks-page">
      <ModulePageHeader
        icon={<Webhook size={20} aria-hidden="true" />}
        eyebrow="系统 / 排障"
        title="Webhook 投递检查与回放"
        description="查看 GitHub 投递的历史 Webhook 记录、验签与处理状态、排障错误码与脱敏载荷，支持安全门控下的一键重放。"
        actions={
          <>
            <ModuleStatusIndicator
              active={metrics.failed === 0}
              label={metrics.failed > 0 ? `当前页 ${metrics.failed} 条失败` : "投递链路正常"}
            />
            <button
              type="button"
              className="quiet-button"
              onClick={() => void listQuery.refetch()}
              disabled={listQuery.isFetching}
            >
              <RefreshCw size={14} aria-hidden="true" />
              刷新
            </button>
          </>
        }
      />

      {notice ? (
        <p className="success-banner" role="status">
          {notice}
        </p>
      ) : null}
      {actionError ? <ErrorAlert title="操作失败" message={actionError} /> : null}

      <MetricGrid>
        <MetricFilterLink
          label="投递总数"
          value={metrics.total}
          caption="查看全部记录"
          rail="info"
          onClick={() => {
            setStatusFilterUrl("");
            setPage(1);
          }}
        />
        <MetricFilterLink
          label="当前页已处理"
          value={metrics.processed}
          caption="筛选已处理"
          rail="success"
          onClick={() => {
            setStatusFilterUrl("processed");
            setPage(1);
          }}
        />
        <MetricFilterLink
          label="当前页已接收"
          value={metrics.accepted}
          caption="筛选已接收"
          rail="warning"
          onClick={() => {
            setStatusFilterUrl("accepted");
            setPage(1);
          }}
        />
        <MetricFilterLink
          label="当前页失败"
          value={metrics.failed}
          caption="筛选处理失败"
          rail="danger"
          onClick={() => {
            setStatusFilterUrl("failed");
            setPage(1);
          }}
        />
      </MetricGrid>

      <LiveInspectorPanel />

      <FilterToolbar>
        <div className="webhooks-status-pills" role="group" aria-label="按处理状态筛选">
          {STATUS_OPTIONS.map((opt) => (
            <button
              key={opt.value || "all"}
              type="button"
              className={`webhooks-status-pill${statusFilter === opt.value ? " is-active" : ""}`}
              aria-pressed={statusFilter === opt.value}
              onClick={() => {
                setStatusFilterUrl(opt.value);
                setPage(1);
              }}
            >
              {opt.label}
            </button>
          ))}
        </div>

        <input
          type="search"
          aria-label="搜索 Webhook 投递记录"
          placeholder="搜索 Delivery ID、事件、仓库或错误码…"
          value={searchQuery}
          onChange={(e) => setSearchQuery(e.target.value)}
        />

        <input
          type="search"
          aria-label="按事件类型筛选"
          placeholder="事件类型 (如 push, issues)"
          value={eventTypeFilter}
          onChange={(e) => {
            setEventTypeFilter(e.target.value);
            setPage(1);
          }}
        />

        <RepositorySelector
          value={repoFilter}
          options={repoOptions}
          onChange={(val) => {
            setRepoFilter(val);
            setPage(1);
          }}
        />

        <select
          aria-label="按验签状态筛选"
          value={sigFilter}
          onChange={(e) => setSigFilterUrl(parseSignatureFilter(e.target.value))}
        >
          <option value="">全部验签状态</option>
          <option value="verified">验签通过</option>
          <option value="replayed">手动回放</option>
          <option value="invalid">验签异常</option>
        </select>

        <select
          aria-label="按时间范围筛选"
          value={timeRange}
          onChange={(e) => setTimeRangeUrl(parseTimeRange(e.target.value))}
        >
          <option value="">全部时间</option>
          <option value="24h">近 24 小时</option>
          <option value="7d">近 7 天</option>
          <option value="30d">近 30 天</option>
        </select>

        {hasActiveFilters ? (
          <button type="button" className="quiet-button quiet-button--compact" onClick={clearAllFilters}>
            <RotateCcw size={13} aria-hidden="true" />
            重置筛选
          </button>
        ) : null}
      </FilterToolbar>

      {isForbidden ? (
        <PermissionNotice tone="warning">
          无权访问 Webhook 投递记录：当前账户缺少查看 Webhook 投递与回放记录的权限，请联系管理员确认角色配置。
        </PermissionNotice>
      ) : (
        <QueryGate
          query={listQuery}
          errorTitle="无法加载 Webhook 投递记录"
          isEmpty={filteredItems.length === 0}
          emptyState={
            <EmptyState
              illustration="mailbox"
              title={hasActiveFilters ? "未找到匹配的 Webhook 投递记录" : "暂无 Webhook 投递记录"}
              description={
                hasActiveFilters
                  ? "请尝试调整筛选条件或重置筛选后重新查看。"
                  : "GitHub 触发的 Webhook 事件将自动记录在此，供对账与排障使用。"
              }
              action={
                hasActiveFilters ? (
                  <button type="button" className="quiet-button" onClick={clearAllFilters}>
                    重置筛选
                  </button>
                ) : undefined
              }
            />
          }
        >
          <div className="webhooks-table-wrap">
            <DataTable
              ariaLabel="Webhook 投递记录列表"
              head={
                <tr>
                  <th scope="col">事件类型</th>
                  <th scope="col">Installation / 仓库</th>
                  <th scope="col">Delivery ID</th>
                  <th scope="col">验签状态</th>
                  <th scope="col">处理状态</th>
                  <th scope="col">错误原因</th>
                  <th scope="col">接收时间</th>
                  <th scope="col">操作</th>
                </tr>
              }
            >
              {filteredItems.map((item) => {
                const isExpanded = Boolean(expandedIds[item.id]);
                const sigStatus = resolveSignatureStatus(item);
                const installation = resolveDeliveryInstallation(
                  item,
                  repoByFullName,
                  installationById,
                );
                const errCode = item.error_code || item.last_error_code;
                const isReplaying = replayMut.isPending && replayMut.variables === item.id;

                return (
                  <Fragment key={item.id}>
                    <tr>
                      <td>
                        <div className="webhooks-event-cell">
                          <button
                            type="button"
                            className="webhooks-expand-btn"
                            aria-expanded={isExpanded}
                            aria-label={isExpanded ? "收起详情" : "展开详情"}
                            onClick={() => toggleExpand(item.id)}
                          >
                            {isExpanded ? (
                              <ChevronDown size={14} aria-hidden="true" />
                            ) : (
                              <ChevronRight size={14} aria-hidden="true" />
                            )}
                          </button>
                          <div className="webhooks-event-main">
                            <span className="webhooks-event-name" title={item.event_type}>
                              {item.event_type}
                            </span>
                            {item.action ? (
                              <span className="webhooks-event-action">{item.action}</span>
                            ) : null}
                          </div>
                        </div>
                      </td>
                      <td>
                        <div className="webhooks-account-cell">
                          <span className="webhooks-account-owner">
                            {installation.avatarUrl ? (
                              <img
                                src={installation.avatarUrl}
                                alt=""
                                className="webhooks-account-avatar"
                                loading="lazy"
                              />
                            ) : null}
                            <span>{installation.label}</span>
                          </span>
                          <span
                            className="webhooks-repo-name"
                            title={item.repository_full_name || "全局"}
                          >
                            {item.repository_full_name || "全局"}
                          </span>
                        </div>
                      </td>
                      <td>
                        <code className="webhooks-delivery-id" title={item.delivery_id}>
                          {item.delivery_id}
                        </code>
                      </td>
                      <td>
                        <SemanticStatus value={sigStatus} statusMap={SIGNATURE_STATUS_MAP} />
                      </td>
                      <td>
                        <SemanticStatus value={item.status} statusMap={WEBHOOK_STATUS_MAP} />
                      </td>
                      <td>
                        {errCode ? (
                          <span className="webhooks-error-code" title={errCode}>
                            {errCode}
                          </span>
                        ) : (
                          <span className="rs-muted">—</span>
                        )}
                      </td>
                      <td className="webhooks-time-cell">
                        <RelativeTime date={item.received_at} />
                      </td>
                      <td>
                        <SegmentedActions
                          items={[
                            {
                              key: "inspect",
                              label: "检查",
                              icon: <Eye size={13} aria-hidden="true" />,
                              title: "查看脱敏载荷与处理详情",
                              onClick: () => setSelectedId(item.id),
                            },
                            {
                              key: "replay",
                              label: isReplaying ? "重放中…" : "重放",
                              icon: <Play size={13} aria-hidden="true" />,
                              accent: true,
                              disabled: isReplaying,
                              title: "重放此 Webhook 触发规则评估",
                              onClick: () => replayMut.mutate(item.id),
                            },
                          ]}
                        />
                      </td>
                    </tr>
                    {isExpanded ? (
                      <ExpandableTableRow colSpan={8}>
                        <WebhookExpandedPanel
                          delivery={item}
                          installation={installation}
                          replaying={isReplaying}
                          onInspect={() => setSelectedId(item.id)}
                          onReplay={() => replayMut.mutate(item.id)}
                        />
                      </ExpandableTableRow>
                    ) : null}
                  </Fragment>
                );
              })}
            </DataTable>
          </div>

          {totalPages > 1 ? (
            <Pagination page={page} total={total} size={PAGE_SIZE} setPage={setPage} />
          ) : null}
        </QueryGate>
      )}

      <WebhookDetailDrawer
        deliveryId={selectedId}
        repoByFullName={repoByFullName}
        installationById={installationById}
        replaying={replayMut.isPending}
        onClose={() => setSelectedId(null)}
        onReplay={(id) => replayMut.mutate(id)}
      />
    </div>
  );
}
