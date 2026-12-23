import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  Archive,
  ArchiveRestore,
  ChevronDown,
  ChevronRight,
  CircleDot,
  ExternalLink,
  PanelRightOpen,
  RefreshCw,
} from "lucide-react";
import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from "react";

import {
  AccountSelector,
  BatchActionBar,
  ConfirmDialog,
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
  RepositorySelector,
  SegmentedActions,
  SemanticStatus,
  buildDrawerNavigation,
} from "../../components/module";
import { QueryGate } from "../../components/query-gate";
import { RelativeTime } from "../../components/relative-time";
import { toast } from "../../components/toast";
import { toApiError } from "../../lib/api/errors";
import { parseSearchSyntax, serializeSearchSyntax } from "../../lib/search-syntax";
import { useUrlState } from "../../lib/use-url-state";
import { ListFooter } from "../monitor/components/list-primitives";
import { FeatureGuard } from "../monitor/list-shared";
import { filterWorkItemsByText, resolveRepoId } from "../monitor/work-item-helpers";
import {
  type Installation,
  type Repository,
  type WorkItem,
  batchSetWorkItemIgnored,
  deleteWorkItem,
  installationsQueryOptions,
  repositoriesQueryOptions,
  setWorkItemIgnored,
  useIssuesList,
} from "./api";
import {
  ISSUE_PRIORITY_MAP,
  ISSUE_STATUS_MAP,
  formatStaleDays,
  isHighPriority,
  resolveIssueAccount,
  resolveIssuePriority,
  resolveIssueSemanticStatus,
  resolveStaleDays,
  resolveStaleTone,
} from "./display";
import { IssueDetailDrawer } from "./issue-detail-drawer";
import { IssueExpandedPanel } from "./issue-expanded-panel";
import "./issues.css";

const PAGE_SIZE = 20;

type StatusFilter = "open" | "closed" | "ignored" | "closed_or_ignored" | "all";
type PriorityFilter = "" | "high" | "P0" | "P1" | "P2" | "P3" | "none";
type StaleFilter = "" | "3" | "7" | "14" | "30";

function parseStatusFilter(raw: string): StatusFilter {
  switch (raw) {
    case "closed":
    case "ignored":
    case "closed_or_ignored":
    case "all":
      return raw;
    default:
      return "open";
  }
}

function parsePriorityFilter(raw: string): PriorityFilter {
  switch (raw) {
    case "high":
    case "P0":
    case "P1":
    case "P2":
    case "P3":
    case "none":
      return raw;
    default:
      return "";
  }
}

function parseStaleFilter(raw: string): StaleFilter {
  switch (raw) {
    case "3":
    case "7":
    case "14":
    case "30":
      return raw;
    default:
      return "";
  }
}

function parsePage(raw: string): number {
  const n = Number.parseInt(raw, 10);
  return Number.isFinite(n) && n >= 1 ? n : 1;
}

function IssuesWorkspace() {
  const queryClient = useQueryClient();

  const [searchQuery, setSearchQuery] = useUrlState("q", "");
  const [statusFilter, setStatusFilterUrl] = useUrlState<StatusFilter>(
    "state",
    "open",
    parseStatusFilter,
  );
  const [repoId, setRepoId] = useUrlState("repo", "");
  const [accountFilter, setAccountFilter] = useUrlState("account", "");
  const [priorityFilter, setPriorityFilter] = useUrlState<PriorityFilter>(
    "priority",
    "",
    parsePriorityFilter,
  );
  const [staleFilter, setStaleFilter] = useUrlState<StaleFilter>(
    "stale",
    "",
    parseStaleFilter,
  );
  const [author, setAuthor] = useUrlState("author", "");
  const [isBot, setIsBot] = useUrlState("is_bot", "");
  const [pageStr, setPageStr] = useUrlState("page", "1");
  const page = parsePage(pageStr);
  const setPage = useCallback((next: number) => setPageStr(String(Math.max(1, next))), [setPageStr]);

  const [inputValue, setInputValue] = useState(searchQuery);
  const [textQuery, setTextQuery] = useState(() => parseSearchSyntax(searchQuery).text ?? "");
  const lastAppliedRef = useRef(searchQuery);

  const [nowMs] = useState(() => Date.now());
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [detailIssueId, setDetailIssueId] = useState<string | null>(null);
  const [confirmDeleteItem, setConfirmDeleteItem] = useState<WorkItem | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [busyIgnoreId, setBusyIgnoreId] = useState<string | null>(null);
  const [busyDeleteId, setBusyDeleteId] = useState<string | null>(null);

  const reposQuery = useQuery(repositoriesQueryOptions);
  const installationsQuery = useQuery(installationsQueryOptions);
  const { q: issuesQuery, items: rawItems, total: loadedScopeTotal } = useIssuesList({
    repositoryId: repoId || undefined,
    author: author || undefined,
    isBot: isBot || undefined,
    searchText: textQuery || undefined,
  });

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
    for (const inst of installations) {
      map.set(String(inst.installation_id), inst);
    }
    return map;
  }, [installations]);

  // URL 中的 q 变更时同步解析到控件状态
  useEffect(() => {
    if (!searchQuery.trim()) return;
    const parsed = parseSearchSyntax(searchQuery);
    setTextQuery(parsed.text ?? "");
    if (parsed.repo) {
      const resolved = resolveRepoId(activeRepos, parsed.repo);
      if (resolved && resolved !== repoId) {
        setRepoId(resolved);
      }
    }
    if (parsed.state === "open" || parsed.state === "closed") {
      if (parsed.state !== statusFilter) {
        setStatusFilterUrl(parsed.state);
      }
    }
    if (parsed.author !== undefined && parsed.author !== author) {
      setAuthor(parsed.author);
    }
    if (parsed.isBot !== undefined) {
      const nextBot = parsed.isBot ? "true" : "false";
      if (nextBot !== isBot) setIsBot(nextBot);
    }
  }, [
    searchQuery,
    activeRepos,
    repoId,
    statusFilter,
    author,
    isBot,
    setRepoId,
    setStatusFilterUrl,
    setAuthor,
    setIsBot,
  ]);

  const applySearchInput = useCallback(
    (raw: string) => {
      if (raw === lastAppliedRef.current) return;
      lastAppliedRef.current = raw;
      const trimmed = raw.trim();
      setPage(1);
      if (!trimmed) {
        setTextQuery("");
        setSearchQuery("");
        setAuthor("");
        setIsBot("");
        setRepoId("");
        return;
      }
      const parsed = parseSearchSyntax(trimmed);
      setTextQuery(parsed.text ?? "");
      setSearchQuery(trimmed);
      if (parsed.repo !== undefined) {
        setRepoId(resolveRepoId(activeRepos, parsed.repo));
      }
      if (parsed.state === "open" || parsed.state === "closed") {
        setStatusFilterUrl(parsed.state);
      }
      if (parsed.author !== undefined) {
        setAuthor(parsed.author);
      } else {
        setAuthor("");
      }
      if (parsed.isBot !== undefined) {
        setIsBot(parsed.isBot ? "true" : "false");
      } else {
        setIsBot("");
      }
    },
    [activeRepos, setAuthor, setIsBot, setPage, setRepoId, setSearchQuery, setStatusFilterUrl],
  );

  useEffect(() => {
    const timer = window.setTimeout(() => {
      applySearchInput(inputValue);
    }, 300);
    return () => window.clearTimeout(timer);
  }, [inputValue, applySearchInput]);

  const syncSearchFromControls = (override: {
    repoId?: string;
    state?: StatusFilter;
    isBot?: string;
  }) => {
    const nextRepoId = override.repoId ?? repoId;
    const nextState = override.state ?? statusFilter;
    const nextIsBot = override.isBot ?? isBot;
    const repoObj = activeRepos.find((r) => r.id === nextRepoId);
    const newQ = serializeSearchSyntax({
      repo: repoObj?.full_name,
      state: nextState === "open" || nextState === "closed" ? nextState : undefined,
      isBot: nextIsBot === "true" ? true : nextIsBot === "false" ? false : undefined,
      author: author || undefined,
      text: textQuery || undefined,
    });
    lastAppliedRef.current = newQ;
    setInputValue(newQ);
    setSearchQuery(newQ);
  };

  // 筛选变更时清空勾选
  useEffect(() => {
    setSelectedIds(new Set());
  }, [statusFilter, repoId, accountFilter, priorityFilter, staleFilter, author, isBot, textQuery]);

  const invalidateAfterMutation = async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["work-items"] }),
      queryClient.invalidateQueries({ queryKey: ["dashboard"] }),
    ]);
  };

  const ignoreMutation = useMutation({
    mutationFn: async ({ id, ignored }: { id: string; ignored: boolean }) => {
      setActionError(null);
      setBusyIgnoreId(id);
      return setWorkItemIgnored(id, ignored);
    },
    onSettled: () => setBusyIgnoreId(null),
    onSuccess: async (_res, vars) => {
      await invalidateAfterMutation();
      toast.success(vars.ignored ? "已归档该 Issue" : "已将 Issue 移回收件箱", {
        action: {
          label: "撤销",
          onClick: async () => {
            await setWorkItemIgnored(vars.id, !vars.ignored);
            await invalidateAfterMutation();
            toast.info("已恢复该 Issue 先前状态");
          },
        },
      });
    },
    onError: (err) => setActionError(toApiError(err).message || "更新归档状态失败"),
  });

  const batchIgnoreMutation = useMutation({
    mutationFn: async ({ ids, ignored }: { ids: string[]; ignored: boolean }) => {
      setActionError(null);
      return batchSetWorkItemIgnored(ids, ignored);
    },
    onSuccess: async (_res, vars) => {
      setSelectedIds(new Set());
      await invalidateAfterMutation();
      toast.success(
        vars.ignored
          ? `已归档 ${vars.ids.length} 条 Issue`
          : `已将 ${vars.ids.length} 条 Issue 移回收件箱`,
        {
          action: {
            label: "撤销",
            onClick: async () => {
              await batchSetWorkItemIgnored(vars.ids, !vars.ignored);
              await invalidateAfterMutation();
              toast.info("已恢复批量操作前的状态");
            },
          },
        },
      );
    },
    onError: (err) => setActionError(toApiError(err).message || "批量操作失败"),
  });

  const deleteMutation = useMutation({
    mutationFn: async (id: string) => {
      setActionError(null);
      setBusyDeleteId(id);
      return deleteWorkItem(id);
    },
    onSettled: () => setBusyDeleteId(null),
    onSuccess: async (_, id) => {
      if (detailIssueId === id) setDetailIssueId(null);
      setSelectedIds((prev) => {
        if (!prev.has(id)) return prev;
        const next = new Set(prev);
        next.delete(id);
        return next;
      });
      await invalidateAfterMutation();
      toast.success("已从本地删除 Issue 记录");
    },
    onError: (err) => setActionError(toApiError(err).message || "删除 Issue 失败"),
  });

  // 为每条 Issue 预计算语义状态、优先级、停滞时长与账户归属
  const enrichedItems = useMemo(() => {
    return filterWorkItemsByText(rawItems, textQuery).map((item) => {
      const semanticStatus = resolveIssueSemanticStatus(item);
      const priority = resolveIssuePriority(item.labels);
      const staleDays = resolveStaleDays(item, nowMs);
      const account = resolveIssueAccount(item, repoById, installationById);
      return { item, semanticStatus, priority, staleDays, account };
    });
  }, [rawItems, textQuery, repoById, installationById, nowMs]);

  const accountOptions = useMemo(() => {
    const seen = new Map<string, string>();
    for (const inst of installations) {
      const key = `inst:${inst.installation_id}`;
      const suffix = inst.account_type === "Organization" ? "（组织）" : "（个人）";
      seen.set(key, `${inst.account_login}${suffix}`);
    }
    for (const entry of enrichedItems) {
      if (entry.account.key === "external") {
        seen.set("external", "外部公开仓");
      } else if (entry.account.key.startsWith("owner:") && !seen.has(entry.account.key)) {
        seen.set(entry.account.key, entry.account.label);
      }
    }
    return Array.from(seen.entries()).map(([value, label]) => ({ value, label }));
  }, [installations, enrichedItems]);

  const repoOptions = useMemo(
    () => activeRepos.map((r) => ({ value: r.id, label: r.full_name })),
    [activeRepos],
  );

  // 指标与筛选共享同一份账户作用域集合，确保点击指标后行数严格等于指标值
  const accountScopedItems = useMemo(() => {
    if (!accountFilter) return enrichedItems;
    return enrichedItems.filter((entry) => entry.account.key === accountFilter);
  }, [enrichedItems, accountFilter]);

  const metrics = useMemo(() => {
    let openCount = 0;
    let stale7Count = 0;
    let highPriorityCount = 0;
    let closedOrIgnoredCount = 0;

    for (const entry of accountScopedItems) {
      if (entry.semanticStatus === "open") {
        openCount += 1;
        if (entry.staleDays !== null && entry.staleDays >= 7) {
          stale7Count += 1;
        }
        if (isHighPriority(entry.priority)) {
          highPriorityCount += 1;
        }
      } else {
        closedOrIgnoredCount += 1;
      }
    }
    return { openCount, stale7Count, highPriorityCount, closedOrIgnoredCount };
  }, [accountScopedItems]);

  const filteredItems = useMemo(() => {
    const minStaleDays = staleFilter ? Number.parseInt(staleFilter, 10) : 0;
    return accountScopedItems.filter((entry) => {
      if (statusFilter === "open" && entry.semanticStatus !== "open") return false;
      if (statusFilter === "closed" && entry.semanticStatus !== "closed") return false;
      if (statusFilter === "ignored" && entry.semanticStatus !== "ignored") return false;
      if (
        statusFilter === "closed_or_ignored" &&
        entry.semanticStatus !== "closed" &&
        entry.semanticStatus !== "ignored"
      ) {
        return false;
      }

      if (priorityFilter === "high") {
        if (!isHighPriority(entry.priority)) return false;
      } else if (priorityFilter && entry.priority !== priorityFilter) {
        return false;
      }

      if (minStaleDays > 0) {
        if (entry.staleDays === null || entry.staleDays < minStaleDays) return false;
      }

      return true;
    });
  }, [accountScopedItems, statusFilter, priorityFilter, staleFilter]);

  const totalPages = Math.max(1, Math.ceil(filteredItems.length / PAGE_SIZE));
  const currentPage = Math.min(page, totalPages);
  const pageItems = useMemo(() => {
    const start = (currentPage - 1) * PAGE_SIZE;
    return filteredItems.slice(start, start + PAGE_SIZE);
  }, [filteredItems, currentPage]);

  const allPageSelected =
    pageItems.length > 0 && pageItems.every((entry) => selectedIds.has(entry.item.id));

  const filtersActive =
    searchQuery !== "" ||
    repoId !== "" ||
    accountFilter !== "" ||
    priorityFilter !== "" ||
    staleFilter !== "" ||
    author !== "" ||
    isBot !== "" ||
    statusFilter !== "open";

  const clearFilters = () => {
    setInputValue("");
    setTextQuery("");
    setSearchQuery("");
    setRepoId("");
    setAccountFilter("");
    setPriorityFilter("");
    setStaleFilter("");
    setAuthor("");
    setIsBot("");
    setStatusFilterUrl("open");
    setPage(1);
    lastAppliedRef.current = "";
  };

  const applyMetricFilter = (preset: "open" | "stale7" | "high" | "closed_or_ignored") => {
    setPage(1);
    if (preset === "open") {
      setStatusFilterUrl("open");
      setPriorityFilter("");
      setStaleFilter("");
    } else if (preset === "stale7") {
      setStatusFilterUrl("open");
      setPriorityFilter("");
      setStaleFilter("7");
    } else if (preset === "high") {
      setStatusFilterUrl("open");
      setPriorityFilter("high");
      setStaleFilter("");
    } else {
      setStatusFilterUrl("closed_or_ignored");
      setPriorityFilter("");
      setStaleFilter("");
    }
  };

  const detailEntry = useMemo(
    () =>
      detailIssueId
        ? enrichedItems.find((e) => e.item.id === detailIssueId) ?? null
        : null,
    [detailIssueId, enrichedItems],
  );

  const batchTargetIgnored = statusFilter !== "ignored";

  const handleDeleteIssue = (item: WorkItem) => {
    setConfirmDeleteItem(item);
  };

  return (
    <div className="rs-stack issues-page">
      <ModulePageHeader
        icon={<CircleDot size={22} aria-hidden="true" />}
        title="Issues"
        actions={
          <>
            <ModuleStatusIndicator
              active={metrics.openCount > 0}
              label={
                metrics.openCount > 0
                  ? `${metrics.openCount} 项待处理`
                  : "收件箱已清空"
              }
            />
            <button
              type="button"
              className="quiet-button"
              onClick={() => issuesQuery.refetch()}
              disabled={issuesQuery.isFetching}
            >
              <RefreshCw
                size={15}
                className={issuesQuery.isFetching ? "spin-icon" : undefined}
                aria-hidden="true"
              />
              <span>刷新</span>
            </button>
          </>
        }
      />

      {issuesQuery.hasNextPage ? (
        <p className="rs-muted">指标和筛选结果基于已加载记录，更多记录可在列表底部加载。</p>
      ) : null}
      <MetricGrid>
        <MetricFilterLink
          label="待处理"
          value={metrics.openCount}
          rail="info"
          active={statusFilter === "open" && priorityFilter === "" && staleFilter === ""}
          onClick={() => applyMetricFilter("open")}
        />
        <MetricFilterLink
          label="停滞 ≥ 7 天"
          value={metrics.stale7Count}
          rail="warning"
          active={statusFilter === "open" && priorityFilter === "" && staleFilter === "7"}
          onClick={() => applyMetricFilter("stale7")}
        />
        <MetricFilterLink
          label="高优先级"
          value={metrics.highPriorityCount}
          rail="danger"
          active={statusFilter === "open" && priorityFilter === "high" && staleFilter === ""}
          onClick={() => applyMetricFilter("high")}
        />
        <MetricFilterLink
          label="已归档 / 已关闭"
          value={metrics.closedOrIgnoredCount}
          rail="accent"
          active={statusFilter === "closed_or_ignored" && priorityFilter === "" && staleFilter === ""}
          onClick={() => applyMetricFilter("closed_or_ignored")}
        />
      </MetricGrid>

      <FilterToolbar>
        <label className="rs-toolbar__search">
          <span className="sr-only">搜索 Issue</span>
          <input
            type="search"
            className="rs-input"
            placeholder="搜索标题、编号或语法（repo: is:open author: is:bot），按 / 聚焦"
            value={inputValue}
            onChange={(e) => setInputValue(e.target.value)}
            onBlur={() => applySearchInput(inputValue)}
            aria-label="搜索 Issue"
          />
        </label>

        <AccountSelector
          value={accountFilter}
          onChange={(val) => {
            setAccountFilter(val);
            setPage(1);
          }}
          options={accountOptions}
          placeholder="全部账户"
        />

        <RepositorySelector
          value={repoId}
          onChange={(val) => {
            setRepoId(val);
            setPage(1);
            syncSearchFromControls({ repoId: val });
          }}
          options={repoOptions}
          placeholder="全部仓库"
        />

        <label className="rs-select-wrap">
          <span className="sr-only">状态筛选</span>
          <select
            className="rs-select"
            aria-label="状态筛选"
            value={statusFilter}
            onChange={(e) => {
              const next = parseStatusFilter(e.target.value);
              setStatusFilterUrl(next);
              setPage(1);
              syncSearchFromControls({ state: next });
            }}
          >
            <option value="open">待处理</option>
            <option value="closed">已关闭</option>
            <option value="ignored">已归档</option>
            <option value="closed_or_ignored">已归档 / 已关闭</option>
            <option value="all">全部状态</option>
          </select>
        </label>

        <label className="rs-select-wrap">
          <span className="sr-only">优先级筛选</span>
          <select
            className="rs-select"
            aria-label="优先级筛选"
            value={priorityFilter}
            onChange={(e) => {
              setPriorityFilter(parsePriorityFilter(e.target.value));
              setPage(1);
            }}
          >
            <option value="">全部优先级</option>
            <option value="high">高优先级 (P0/P1)</option>
            <option value="P0">P0 紧急</option>
            <option value="P1">P1 高</option>
            <option value="P2">P2 中</option>
            <option value="P3">P3 低</option>
            <option value="none">未标定</option>
          </select>
        </label>

        <label className="rs-select-wrap">
          <span className="sr-only">停滞时长筛选</span>
          <select
            className="rs-select"
            aria-label="停滞时长筛选"
            value={staleFilter}
            onChange={(e) => {
              setStaleFilter(parseStaleFilter(e.target.value));
              setPage(1);
            }}
          >
            <option value="">全部停滞时长</option>
            <option value="3">停滞 ≥ 3 天</option>
            <option value="7">停滞 ≥ 7 天</option>
            <option value="14">停滞 ≥ 14 天</option>
            <option value="30">停滞 ≥ 30 天</option>
          </select>
        </label>

        <label className="rs-select-wrap">
          <span className="sr-only">作者筛选</span>
          <select
            className="rs-select"
            aria-label="作者筛选"
            value={isBot}
            onChange={(e) => {
              setIsBot(e.target.value);
              setPage(1);
              syncSearchFromControls({ isBot: e.target.value });
            }}
          >
            <option value="">全部作者</option>
            <option value="false">仅真人</option>
            <option value="true">仅机器人</option>
          </select>
        </label>

        {filtersActive ? (
          <button type="button" className="quiet-button" onClick={clearFilters}>
            清除筛选
          </button>
        ) : null}
      </FilterToolbar>

      {actionError ? <ErrorAlert title="操作失败" message={actionError} /> : null}

      {selectedIds.size > 0 ? (
        <BatchActionBar countLabel={`已选 ${selectedIds.size} 项`}>
          <button
            type="button"
            className="quiet-button"
            disabled={batchIgnoreMutation.isPending}
            onClick={() =>
              batchIgnoreMutation.mutate({
                ids: Array.from(selectedIds),
                ignored: batchTargetIgnored,
              })
            }
          >
            {batchTargetIgnored ? (
              <Archive size={14} aria-hidden="true" />
            ) : (
              <ArchiveRestore size={14} aria-hidden="true" />
            )}
            <span>
              {batchIgnoreMutation.isPending
                ? "处理中…"
                : batchTargetIgnored
                  ? "批量归档"
                  : "批量移回收件箱"}
            </span>
          </button>
          <button
            type="button"
            className="quiet-button"
            onClick={() => setSelectedIds(new Set())}
          >
            取消选择
          </button>
        </BatchActionBar>
      ) : null}

      <QueryGate
        query={{ ...issuesQuery, isError: issuesQuery.isError && !issuesQuery.isFetchNextPageError }}
        isEmpty={filteredItems.length === 0}
        emptyState={
          <EmptyState
            illustration={filtersActive ? "clearing" : "mailbox"}
            title={
              filtersActive
                ? "没有符合筛选条件的 Issue"
                : "收件箱暂无待处理 Issue"
            }
            description={
              filtersActive
                ? "可尝试调整或清除筛选条件后重试。"
                : "安装 GitHub App 并完成对账后，仓库的 Issue 会自动同步到这里。"
            }
            action={
              filtersActive ? (
                <button
                  type="button"
                  className="primary-button"
                  onClick={clearFilters}
                >
                  清除筛选
                </button>
              ) : (
                <Link to="/">返回仪表盘</Link>
              )
            }
            actionArrow={!filtersActive}
          />
        }
      >
        <DataTable
              tableClassName="issues-table"
              ariaLabel="Issues 列表"
              head={
                <tr>
                  <th className="issues-col-check">
                    <input
                      type="checkbox"
                      aria-label="全选当前页"
                      checked={allPageSelected}
                      onChange={(e) => {
                        setSelectedIds((prev) => {
                          const next = new Set(prev);
                          for (const entry of pageItems) {
                            if (e.target.checked) next.add(entry.item.id);
                            else next.delete(entry.item.id);
                          }
                          return next;
                        });
                      }}
                    />
                  </th>
                  <th>Issue</th>
                  <th>账户</th>
                  <th>状态</th>
                  <th>优先级</th>
                  <th>停滞时长</th>
                  <th>最近更新</th>
                  <th>操作</th>
                </tr>
              }
            >
              {pageItems.map((entry) => {
                const { item, semanticStatus, priority, staleDays, account } = entry;
                const isExpanded = Boolean(expanded[item.id]);
                const titleText = (item.title || "").trim() || "（无标题）";
                const staleTone = resolveStaleTone(staleDays);
                return (
                  <Fragment key={item.id}>
                    <tr>
                      <td className="issues-col-check">
                        <input
                          type="checkbox"
                          aria-label={`选择 #${item.number}`}
                          checked={selectedIds.has(item.id)}
                          onChange={(e) => {
                            setSelectedIds((prev) => {
                              const next = new Set(prev);
                              if (e.target.checked) next.add(item.id);
                              else next.delete(item.id);
                              return next;
                            });
                          }}
                        />
                      </td>
                      <td className="issues-cell-title">
                        <div className="issues-title-row">
                          <button
                            type="button"
                            className="issues-expand-btn"
                            aria-label={
                              isExpanded
                                ? `收起 #${item.number}`
                                : `展开 #${item.number}`
                            }
                            aria-expanded={isExpanded}
                            onClick={() =>
                              setExpanded((prev) => ({
                                ...prev,
                                [item.id]: !prev[item.id],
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
                            className="issues-title-btn"
                            title={`#${item.number} ${titleText}`}
                            onClick={() => setDetailIssueId(item.id)}
                          >
                            <span className="issues-number">#{item.number}</span>
                            <span className="issues-title-text">{titleText}</span>
                          </button>
                        </div>
                        <div className="issues-submeta">
                          {item.repository_full_name ? (
                            <span
                              className="issues-repo-tag"
                              title={item.repository_full_name}
                            >
                              {item.repository_full_name}
                            </span>
                          ) : null}
                          {item.labels?.slice(0, 2).map((lbl) => (
                            <span key={lbl} className="issues-label-pill">
                              {lbl}
                            </span>
                          ))}
                          {item.labels && item.labels.length > 2 ? (
                            <span className="issues-label-pill">
                              +{item.labels.length - 2}
                            </span>
                          ) : null}
                        </div>
                      </td>
                      <td className="issues-cell-account">
                        <span title={account.label}>{account.label}</span>
                        <small>{account.kindLabel}</small>
                      </td>
                      <td className="issues-cell-status">
                        <SemanticStatus
                          value={semanticStatus}
                          statusMap={ISSUE_STATUS_MAP}
                        />
                      </td>
                      <td className="issues-cell-priority">
                        {priority !== "none" ? (
                          <span
                            className="issues-priority-badge"
                            data-tone={ISSUE_PRIORITY_MAP[priority].tone}
                          >
                            {ISSUE_PRIORITY_MAP[priority].shortLabel}
                          </span>
                        ) : (
                          <span className="rs-muted">—</span>
                        )}
                      </td>
                      <td className="issues-cell-stale">
                        {staleDays !== null ? (
                          <span
                            className="issues-stale-badge"
                            data-tone={staleTone}
                          >
                            {formatStaleDays(staleDays)}
                          </span>
                        ) : (
                          <span className="rs-muted">—</span>
                        )}
                      </td>
                      <td className="issues-cell-time">
                        {item.source_updated_at ? (
                          <RelativeTime date={item.source_updated_at} />
                        ) : (
                          "—"
                        )}
                      </td>
                      <td className="issues-cell-actions">
                        <div className="rs-row-actions">
                          <SegmentedActions
                            items={[
                              {
                                key: "detail",
                                label: "详情",
                                icon: <PanelRightOpen size={13} aria-hidden="true" />,
                                onClick: () => setDetailIssueId(item.id),
                              },
                              {
                                key: "ignore",
                                label: item.ignored ? "恢复" : "归档",
                                icon: item.ignored ? (
                                  <ArchiveRestore size={13} aria-hidden="true" />
                                ) : (
                                  <Archive size={13} aria-hidden="true" />
                                ),
                                disabled: busyIgnoreId === item.id,
                                onClick: () =>
                                  ignoreMutation.mutate({
                                    id: item.id,
                                    ignored: !item.ignored,
                                  }),
                              },
                            ]}
                          />
                          {item.html_url ? (
                            <a
                              href={item.html_url}
                              target="_blank"
                              rel="noopener noreferrer"
                              className="quiet-button quiet-button--compact"
                              aria-label={`在 GitHub 打开 #${item.number}`}
                              title="在 GitHub 打开"
                            >
                              <ExternalLink size={13} aria-hidden="true" />
                            </a>
                          ) : null}
                        </div>
                      </td>
                    </tr>
                    {isExpanded ? (
                      <ExpandableTableRow colSpan={8}>
                        <IssueExpandedPanel
                          item={item}
                          account={account}
                          staleDays={staleDays}
                        />
                      </ExpandableTableRow>
                    ) : null}
                  </Fragment>
                );
              })}
            </DataTable>

            <Pagination
              page={currentPage}
              total={filteredItems.length}
              size={PAGE_SIZE}
              setPage={setPage}
            />
      </QueryGate>

      {issuesQuery.hasNextPage ? (
        <ListFooter
          countLabel="已加载"
          shown={rawItems.length}
          total={loadedScopeTotal}
          hasNextPage
          fetchingNextPage={issuesQuery.isFetching}
          loadError={issuesQuery.isFetchNextPageError ? issuesQuery.error : undefined}
          onLoadMore={() => void issuesQuery.fetchNextPage()}
        />
      ) : null}

      <IssueDetailDrawer
        item={detailEntry?.item ?? null}
        account={detailEntry?.account ?? null}
        staleDays={detailEntry?.staleDays ?? null}
        busyIgnore={Boolean(detailEntry && busyIgnoreId === detailEntry.item.id)}
        busyDelete={Boolean(detailEntry && busyDeleteId === detailEntry.item.id)}
        navigation={buildDrawerNavigation(
          pageItems,
          detailIssueId,
          (entry) => entry.item.id,
          setDetailIssueId,
        )}
        onClose={() => setDetailIssueId(null)}
        onToggleIgnore={(item) =>
          ignoreMutation.mutate({ id: item.id, ignored: !item.ignored })
        }
        onDelete={handleDeleteIssue}
      />

      <ConfirmDialog
        open={confirmDeleteItem !== null}
        title="删除本地 Issue 记录"
        message={
          confirmDeleteItem
            ? `确定要从本地彻底删除 #${confirmDeleteItem.number} ${(confirmDeleteItem.title || "").trim() || "（无标题）"} 吗？此操作不会删除 GitHub 远端 Issue。`
            : ""
        }
        confirmLabel="确认删除"
        busyLabel="删除中…"
        danger
        busy={Boolean(confirmDeleteItem && busyDeleteId === confirmDeleteItem.id)}
        onConfirm={async () => {
          if (!confirmDeleteItem) return;
          await deleteMutation.mutateAsync(confirmDeleteItem.id);
          setConfirmDeleteItem(null);
        }}
        onCancel={() => setConfirmDeleteItem(null)}
      />
    </div>
  );
}

export function IssuesPage() {
  return (
    <FeatureGuard
      featureKey="feature.issues"
      featureName="Issues"
      description="自有仓与外部公开仓的 Issue 分诊收件箱。默认显示待处理项，已归档仓库与已忽略项不计入。"
    >
      <IssuesWorkspace />
    </FeatureGuard>
  );
}
