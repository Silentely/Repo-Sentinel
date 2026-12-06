import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  Archive,
  ArchiveRestore,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  Eye,
  RefreshCw,
  ShieldAlert,
} from "lucide-react";
import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from "react";

import {
  AccountSelector,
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
  RepositorySelector,
  SegmentedActions,
  SemanticStatus,
} from "../../components/module";
import { RelativeTime } from "../../components/relative-time";
import { toApiError } from "../../lib/api/errors";
import { useUrlState } from "../../lib/use-url-state";
import { ListFooter } from "../monitor/components/list-primitives";
import { FeatureGuard } from "../monitor/list-shared";
import {
  installationsQueryOptions,
  repositoriesQueryOptions,
  setSecurityAlertIgnored,
  useSecurityAlertsList,
} from "./api";
import {
  SECURITY_KIND_MAP,
  SECURITY_SEVERITY_MAP,
  SECURITY_STATE_MAP,
  type SecurityKindFilter,
  type SecuritySeverityFilter,
  type SecurityStateFilter,
  type SecurityTimeRangeFilter,
  computeSecuritySummary,
  filterSecurityAlerts,
  normalizeSeverity,
  resolveAlertAccount,
  resolveAlertSemanticState,
  resolveAlertTimestamp,
  resolveAlertTitle,
  resolveSeverityRank,
} from "./display";
import { SecurityDetailDrawer } from "./security-detail-drawer";
import { SecurityExpandedPanel } from "./security-expanded-panel";
import "./security.css";

const PAGE_SIZE = 20;

function parseKindFilter(raw: string): SecurityKindFilter {
  switch (raw) {
    case "dependabot":
    case "code_scanning":
    case "secret_scanning":
      return raw;
    default:
      return "";
  }
}

function parseSeverityFilter(raw: string): SecuritySeverityFilter {
  switch (raw) {
    case "critical_high":
    case "medium_low":
    case "critical":
    case "high":
    case "medium":
    case "low":
      return raw;
    default:
      return "";
  }
}

function parseStateFilter(raw: string): SecurityStateFilter {
  switch (raw) {
    case "":
    case "open":
    case "fixed":
    case "dismissed":
    case "withdrawn":
    case "ignored":
      return raw;
    default:
      return "open";
  }
}

function parseTimeRangeFilter(raw: string): SecurityTimeRangeFilter {
  switch (raw) {
    case "7d":
    case "30d":
    case "90d":
      return raw;
    default:
      return "";
  }
}

function SecurityWorkspace() {
  const queryClient = useQueryClient();
  const searchInputRef = useRef<HTMLInputElement | null>(null);

  const [search, setSearch] = useUrlState("q", "");
  const [account, setAccount] = useUrlState("account", "");
  const [repositoryId, setRepositoryId] = useUrlState("repo", "");
  const [kind, setKind] = useUrlState<SecurityKindFilter>("kind", "", parseKindFilter);
  const [severity, setSeverity] = useUrlState<SecuritySeverityFilter>("severity", "", parseSeverityFilter);
  const [state, setState] = useUrlState<SecurityStateFilter>("state", "open", parseStateFilter);
  const [timeRange, setTimeRange] = useUrlState<SecurityTimeRangeFilter>("range", "", parseTimeRangeFilter);
  const [pageStr, setPageStr] = useUrlState("page", "1");

  const page = Math.max(1, Number.parseInt(pageStr, 10) || 1);
  const setPage = useCallback(
    (next: number) => {
      setPageStr(next <= 1 ? "1" : String(next));
    },
    [setPageStr],
  );

  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [selectedAlertId, setSelectedAlertId] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  // `/` 快捷键聚焦搜索框
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "/" || event.ctrlKey || event.metaKey || event.altKey) return;
      const target = event.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.tagName === "SELECT" ||
          target.isContentEditable)
      ) {
        return;
      }
      event.preventDefault();
      searchInputRef.current?.focus();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  const { q: alertsQuery, items: allAlerts, total: loadedScopeTotal } = useSecurityAlertsList(repositoryId);
  const reposQuery = useQuery(repositoriesQueryOptions);
  const installationsQuery = useQuery(installationsQueryOptions);

  const activeRepos = useMemo(() => reposQuery.data?.items ?? [], [reposQuery.data?.items]);

  const accountOptions = useMemo(() => {
    const map = new Map<string, { value: string; label: string; kind?: "org" | "user" }>();
    for (const inst of installationsQuery.data?.items ?? []) {
      if (!inst.account_login) continue;
      map.set(inst.account_login.toLowerCase(), {
        value: inst.account_login,
        label: inst.account_login,
        kind: inst.account_type === "Organization" ? "org" : "user",
      });
    }
    for (const alert of allAlerts) {
      const login = resolveAlertAccount(alert);
      if (login && !map.has(login.toLowerCase())) {
        map.set(login.toLowerCase(), { value: login, label: login });
      }
    }
    return Array.from(map.values()).sort((a, b) => a.label.localeCompare(b.label));
  }, [allAlerts, installationsQuery.data?.items]);

  const repositoryOptions = useMemo(() => {
    const filtered = account
      ? activeRepos.filter((r) => r.full_name.toLowerCase().startsWith(`${account.toLowerCase()}/`))
      : activeRepos;
    return filtered.map((r) => ({ value: r.id, label: r.full_name }));
  }, [account, activeRepos]);

  // 与列表共用同一作用域（account/repo/timeRange）的数据源计算总览指标，保证指标点击联动严格一致
  const scopedAlerts = useMemo(
    () =>
      filterSecurityAlerts(allAlerts, {
        search: "",
        account,
        repositoryId,
        kind: "",
        severity: "",
        state: "",
        timeRange,
      }),
    [allAlerts, account, repositoryId, timeRange],
  );

  const summary = useMemo(() => computeSecuritySummary(scopedAlerts), [scopedAlerts]);

  const filteredAlerts = useMemo(() => {
    const matched = filterSecurityAlerts(allAlerts, {
      search,
      account,
      repositoryId,
      kind,
      severity,
      state,
      timeRange,
    });
    return [...matched].sort((a, b) => {
      const rankDiff = resolveSeverityRank(b.severity) - resolveSeverityRank(a.severity);
      if (rankDiff !== 0) return rankDiff;
      const ta = Date.parse(resolveAlertTimestamp(a)) || 0;
      const tb = Date.parse(resolveAlertTimestamp(b)) || 0;
      return tb - ta;
    });
  }, [allAlerts, search, account, repositoryId, kind, severity, state, timeRange]);

  const totalPages = Math.max(1, Math.ceil(filteredAlerts.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);
  const pagedAlerts = useMemo(() => {
    const start = (safePage - 1) * PAGE_SIZE;
    return filteredAlerts.slice(start, start + PAGE_SIZE);
  }, [filteredAlerts, safePage]);

  const selectedAlert = useMemo(
    () => allAlerts.find((item) => item.id === selectedAlertId) ?? null,
    [allAlerts, selectedAlertId],
  );

  const ignoreMutation = useMutation({
    mutationFn: ({ id, ignored }: { id: string; ignored: boolean }) =>
      setSecurityAlertIgnored(id, ignored),
    onMutate: () => setActionError(null),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["security-alerts"] });
    },
    onError: (err) => {
      setActionError(toApiError(err).message);
    },
  });

  const busyId = ignoreMutation.isPending ? (ignoreMutation.variables?.id ?? null) : null;

  const filtersActive =
    search !== "" ||
    account !== "" ||
    repositoryId !== "" ||
    kind !== "" ||
    severity !== "" ||
    state !== "open" ||
    timeRange !== "";

  const clearFilters = () => {
    setSearch("");
    setAccount("");
    setRepositoryId("");
    setKind("");
    setSeverity("");
    setState("open");
    setTimeRange("");
    setPage(1);
  };

  const applyMetricFilter = (next: {
    state?: SecurityStateFilter;
    severity?: SecuritySeverityFilter;
    kind?: SecurityKindFilter;
  }) => {
    setSearch("");
    setState(next.state ?? "open");
    setSeverity(next.severity ?? "");
    setKind(next.kind ?? "");
    setPage(1);
  };

  const moduleActive = summary.totalOpen > 0;
  const moduleStatusLabel =
    summary.criticalAndHigh > 0
      ? `${summary.criticalAndHigh} 项严重/高危待修复`
      : summary.totalOpen > 0
        ? `${summary.totalOpen} 项待修复告警`
        : "暂无待修复风险";

  return (
    <div className="sec-page">
      <ModulePageHeader
        icon={<ShieldAlert size={20} aria-hidden="true" />}
        eyebrow="安全"
        title="安全告警"
        description="统一追踪 Dependabot、Code Scanning 与 Secret Scanning 风险，支持严重级别联动筛选与详情下钻。"
        actions={
          <>
            <ModuleStatusIndicator active={moduleActive} label={moduleStatusLabel} />
            <button
              type="button"
              className="quiet-button"
              onClick={() => void alertsQuery.refetch()}
              disabled={alertsQuery.isFetching}
            >
              <RefreshCw size={14} aria-hidden="true" />
              <span>{alertsQuery.isFetching ? "刷新中…" : "刷新"}</span>
            </button>
          </>
        }
      />

      {/* 总览风险指标：与列表共用同一作用域数据源，点击严格联动 */}
      {alertsQuery.hasNextPage ? (
        <p className="rs-muted">指标和筛选结果基于已加载记录，更多记录可在列表底部加载。</p>
      ) : null}
      <MetricGrid>
        <MetricFilterLink
          label="待修复风险总数"
          value={summary.totalOpen}
          caption={`本地已忽略 ${summary.localIgnored} 项`}
          rail={summary.totalOpen > 0 ? "danger" : "success"}
          onClick={() => applyMetricFilter({ state: "open", severity: "", kind: "" })}
        />
        <MetricFilterLink
          label="严重 / 高危"
          value={summary.criticalAndHigh}
          caption={`严重 ${summary.critical} · 高危 ${summary.high}`}
          rail="danger"
          onClick={() => applyMetricFilter({ state: "open", severity: "critical_high", kind: "" })}
        />
        <MetricFilterLink
          label="中 / 低危"
          value={summary.mediumAndLow}
          caption={`中危 ${summary.medium} · 低危 ${summary.low}`}
          rail="warning"
          onClick={() => applyMetricFilter({ state: "open", severity: "medium_low", kind: "" })}
        />
        <MetricFilterLink
          label="受影响仓库"
          value={summary.affectedRepos}
          caption={`Dep ${summary.dependabotOpen} · Code ${summary.codeScanningOpen} · Secret ${summary.secretScanningOpen}`}
          rail="info"
          onClick={() => applyMetricFilter({ state: "open", severity: "", kind: "" })}
        />
      </MetricGrid>

      {/* 醒目严重级别分布条：单点精准下钻 */}
      <div className="sec-severity-strip" role="region" aria-label="严重级别分布">
        <div className="sec-severity-strip__group">
          <span className="sec-severity-strip__label">严重级别分布（待修复）</span>
          {(
            [
              { key: "critical", label: "严重", count: summary.critical },
              { key: "high", label: "高危", count: summary.high },
              { key: "medium", label: "中危", count: summary.medium },
              { key: "low", label: "低危", count: summary.low },
            ] as const
          ).map((item) => (
            <button
              key={item.key}
              type="button"
              className={`sec-severity-chip sec-severity-chip--${item.key}${
                severity === item.key && state === "open" ? " sec-severity-chip--active" : ""
              }`}
              onClick={() =>
                applyMetricFilter({
                  state: "open",
                  severity: severity === item.key ? "" : item.key,
                  kind: "",
                })
              }
            >
              <span>{item.label}</span>
              <span className="sec-severity-chip__count">{item.count}</span>
            </button>
          ))}
        </div>
        <div className="sec-severity-strip__group">
          <span className="sec-severity-strip__label">来源</span>
          {(
            [
              { key: "dependabot", label: "Dependabot", count: summary.dependabotOpen },
              { key: "code_scanning", label: "Code Scanning", count: summary.codeScanningOpen },
              { key: "secret_scanning", label: "Secret Scanning", count: summary.secretScanningOpen },
            ] as const
          ).map((item) => (
            <button
              key={item.key}
              type="button"
              className={`sec-severity-chip${
                kind === item.key && state === "open" ? " sec-severity-chip--active" : ""
              }`}
              onClick={() =>
                applyMetricFilter({
                  state: "open",
                  severity: "",
                  kind: kind === item.key ? "" : item.key,
                })
              }
            >
              <span>{item.label}</span>
              <span className="sec-severity-chip__count">{item.count}</span>
            </button>
          ))}
        </div>
      </div>

      {/* 多维筛选工具栏 */}
      <FilterToolbar>
        <div className="sec-search-form">
          <input
            ref={searchInputRef}
            type="search"
            className="sec-search-input"
            placeholder="搜索规则、依赖、仓库或 #编号（按 / 聚焦）"
            aria-label="搜索安全告警"
            value={search}
            onChange={(event) => {
              setSearch(event.target.value);
              setPage(1);
            }}
          />
          {search ? (
            <button
              type="button"
              className="sec-search-clear"
              aria-label="清除搜索"
              onClick={() => {
                setSearch("");
                setPage(1);
              }}
            >
              ×
            </button>
          ) : null}
        </div>
        <AccountSelector
          value={account}
          options={accountOptions}
          onChange={(next) => {
            setAccount(next);
            setRepositoryId("");
            setPage(1);
          }}
        />
        <RepositorySelector
          value={repositoryId}
          options={repositoryOptions}
          onChange={(next) => {
            setRepositoryId(next);
            setPage(1);
          }}
        />
        <select
          aria-label="告警类型"
          value={kind}
          onChange={(event) => {
            setKind(parseKindFilter(event.target.value));
            setPage(1);
          }}
        >
          <option value="">全部类型</option>
          <option value="dependabot">Dependabot</option>
          <option value="code_scanning">Code Scanning</option>
          <option value="secret_scanning">Secret Scanning</option>
        </select>
        <select
          aria-label="严重级别"
          value={severity}
          onChange={(event) => {
            setSeverity(parseSeverityFilter(event.target.value));
            setPage(1);
          }}
        >
          <option value="">全部级别</option>
          <option value="critical_high">严重 + 高危</option>
          <option value="critical">严重</option>
          <option value="high">高危</option>
          <option value="medium_low">中危 + 低危</option>
          <option value="medium">中危</option>
          <option value="low">低危</option>
        </select>
        <select
          aria-label="告警状态"
          value={state}
          onChange={(event) => {
            setState(parseStateFilter(event.target.value));
            setPage(1);
          }}
        >
          <option value="open">待修复</option>
          <option value="">全部状态</option>
          <option value="fixed">已修复</option>
          <option value="dismissed">GitHub 已忽略</option>
          <option value="withdrawn">已撤回</option>
          <option value="ignored">本地已忽略</option>
        </select>
        <select
          aria-label="时间范围"
          value={timeRange}
          onChange={(event) => {
            setTimeRange(parseTimeRangeFilter(event.target.value));
            setPage(1);
          }}
        >
          <option value="">全部时间</option>
          <option value="7d">近 7 天</option>
          <option value="30d">近 30 天</option>
          <option value="90d">近 90 天</option>
        </select>
        {filtersActive ? (
          <button type="button" className="quiet-button" onClick={clearFilters}>
            清除筛选
          </button>
        ) : null}
      </FilterToolbar>

      {actionError ? <ErrorAlert title="操作失败" message={actionError} /> : null}
      {alertsQuery.isError && !alertsQuery.isFetchNextPageError ? (
        <ErrorAlert
          title="加载安全告警失败"
          message={toApiError(alertsQuery.error).message}
        />
      ) : null}

      {alertsQuery.isLoading ? (
        <LoadingState rows={6} />
      ) : pagedAlerts.length === 0 ? (
        <EmptyState
          illustration={filtersActive ? "clearing" : "shield"}
          title={filtersActive ? "没有符合筛选条件的安全告警" : "暂无安全告警"}
          description={
            filtersActive
              ? "可尝试调整或清除筛选条件后重试。"
              : "开启 GitHub 仓库的 Dependabot、Code Scanning 或 Secret Scanning 后，告警会自动同步到这里。"
          }
          action={
            filtersActive ? (
              <button type="button" className="primary-button" onClick={clearFilters}>
                清除筛选
              </button>
            ) : (
              <Link to="/github">查看权限配置</Link>
            )
          }
          actionArrow={!filtersActive}
        />
      ) : (
        <>
          <DataTable
            ariaLabel="安全告警列表"
            tableClassName="sec-table"
            head={
              <tr>
                <th className="sec-col-expand" aria-label="展开" />
                <th className="sec-col-severity">严重级别</th>
                <th className="sec-col-title">告警 / 受影响仓库</th>
                <th className="sec-col-kind">告警类型</th>
                <th className="sec-col-state">状态</th>
                <th className="sec-col-updated">更新时间</th>
                <th className="sec-col-actions">操作</th>
              </tr>
            }
          >
            {pagedAlerts.map((alert) => {
              const isExpanded = expandedId === alert.id;
              const severityKey = normalizeSeverity(alert.severity);
              const stateKey = resolveAlertSemanticState(alert);
              const title = resolveAlertTitle(alert);
              const updatedAt = resolveAlertTimestamp(alert);
              const isBusy = busyId === alert.id;

              return (
                <Fragment key={alert.id}>
                  <tr>
                    <td className="sec-col-expand">
                      <button
                        type="button"
                        className="sec-expand-btn"
                        aria-label={isExpanded ? "收起告警详情" : "展开告警详情"}
                        aria-expanded={isExpanded}
                        onClick={() => setExpandedId(isExpanded ? null : alert.id)}
                      >
                        {isExpanded ? (
                          <ChevronDown size={15} aria-hidden="true" />
                        ) : (
                          <ChevronRight size={15} aria-hidden="true" />
                        )}
                      </button>
                    </td>
                    <td className="sec-col-severity">
                      <SemanticStatus
                        value={severityKey}
                        statusMap={SECURITY_SEVERITY_MAP}
                        className={severityKey === "critical" ? "sec-severity-badge--critical" : undefined}
                      />
                    </td>
                    <td className="sec-col-title">
                      <div className="sec-title-cell">
                        <div className="sec-title-row">
                          <span className="sec-number">#{alert.alert_number ?? 0}</span>
                          <button
                            type="button"
                            className="sec-title-btn"
                            title={title}
                            onClick={() => setSelectedAlertId(alert.id)}
                          >
                            {title}
                          </button>
                        </div>
                        <div className="sec-meta-row">
                          <span className="sec-repo-name" title={alert.repository_full_name || "无数据"}>
                            {alert.repository_full_name || "无数据"}
                          </span>
                        </div>
                      </div>
                    </td>
                    <td className="sec-col-kind">
                      <SemanticStatus value={alert.alert_kind} statusMap={SECURITY_KIND_MAP} />
                    </td>
                    <td className="sec-col-state">
                      <SemanticStatus value={stateKey} statusMap={SECURITY_STATE_MAP} />
                    </td>
                    <td className="sec-col-updated">
                      {updatedAt ? <RelativeTime date={updatedAt} /> : "无数据"}
                    </td>
                    <td className="sec-col-actions">
                      <SegmentedActions
                        items={[
                          {
                            key: "detail",
                            label: "详情",
                            icon: <Eye size={14} aria-hidden="true" />,
                            onClick: () => setSelectedAlertId(alert.id),
                          },
                          {
                            key: "ignore",
                            label: alert.ignored ? "恢复" : "忽略",
                            icon: alert.ignored ? (
                              <ArchiveRestore size={14} aria-hidden="true" />
                            ) : (
                              <Archive size={14} aria-hidden="true" />
                            ),
                            disabled: isBusy,
                            onClick: () =>
                              ignoreMutation.mutate({
                                id: alert.id,
                                ignored: !alert.ignored,
                              }),
                          },
                          ...(alert.html_url
                            ? [
                                {
                                  key: "github",
                                  label: "GitHub",
                                  icon: <ExternalLink size={14} aria-hidden="true" />,
                                  onClick: () => window.open(alert.html_url, "_blank", "noopener,noreferrer"),
                                },
                              ]
                            : []),
                        ]}
                      />
                    </td>
                  </tr>
                  {isExpanded ? (
                    <ExpandableTableRow colSpan={7}>
                      <SecurityExpandedPanel
                        alert={alert}
                        onOpenDetail={(item) => setSelectedAlertId(item.id)}
                      />
                    </ExpandableTableRow>
                  ) : null}
                </Fragment>
              );
            })}
          </DataTable>

          <Pagination
            page={safePage}
            total={filteredAlerts.length}
            size={PAGE_SIZE}
            setPage={setPage}
          />
        </>
      )}

      {alertsQuery.hasNextPage ? (
        <ListFooter
          countLabel="已加载"
          shown={allAlerts.length}
          total={loadedScopeTotal}
          hasNextPage
          fetchingNextPage={alertsQuery.isFetching}
          loadError={alertsQuery.isFetchNextPageError ? alertsQuery.error : undefined}
          onLoadMore={() => void alertsQuery.fetchNextPage()}
        />
      ) : null}

      <SecurityDetailDrawer
        alert={selectedAlert}
        busy={Boolean(selectedAlert && busyId === selectedAlert.id)}
        onClose={() => setSelectedAlertId(null)}
        onToggleIgnore={(item) =>
          ignoreMutation.mutate({
            id: item.id,
            ignored: !item.ignored,
          })
        }
      />
    </div>
  );
}

export function SecurityPage() {
  return (
    <FeatureGuard
      featureKey="feature.security_alerts"
      featureName="安全告警"
      description="Dependabot / Code Scanning / Secret Scanning 安全告警。"
    >
      <SecurityWorkspace />
    </FeatureGuard>
  );
}
