import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  Archive,
  ArchiveRestore,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  Eye,
  GitPullRequest,
  RefreshCw,
  Trash2,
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
  LoadingState,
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
import { RelativeTime } from "../../components/relative-time";
import { toast } from "../../components/toast";
import { apiRequest } from "../../lib/api/client";
import { toApiError } from "../../lib/api/errors";
import { parseSearchSyntax, serializeSearchSyntax } from "../../lib/search-syntax";
import { parseIgnoredMode, useUrlState } from "../../lib/use-url-state";
import {
  batchSetWorkItemIgnored,
  deleteWorkItem,
  setWorkItemIgnored,
} from "../monitor/api";
import {
  BotBadge,
  FeatureGuard,
  IgnoredToggle,
  useActiveRepos,
  useIgnoreMutation,
  type IgnoredMode,
} from "../monitor/list-shared";
import {
  type WorkItem,
  filterWorkItemsByText,
  isBotAuthor,
  resolveRepoId,
} from "../monitor/work-item-helpers";
import {
  type MergeReadinessKey,
  PR_CHECK_MAP,
  PR_MERGE_READINESS_MAP,
  PR_REVIEW_MAP,
  PR_STATE_MAP,
  extractAccountFromRepoName,
  formatChecksSummary,
  resolveMergeReadiness,
  resolvePRCheckKey,
  resolvePRReviewKey,
  resolvePRStateKey,
} from "./display";
import { PRDetailDrawer } from "./pr-detail-drawer";
import { PRExpandedPanel } from "./pr-expanded-panel";
import "./pull-requests.css";

const PAGE_SIZE = 20;

interface WorkItemsResponse {
  items?: WorkItem[];
  total?: number;
  page?: number;
  per_page?: number;
}

function PullRequestsWorkspace() {
  const queryClient = useQueryClient();
  const { active: activeRepos } = useActiveRepos();

  const [searchQuery, setSearchQuery] = useUrlState("q", "");
  const [state, setState] = useUrlState<string>("state", "open");
  const [repoId, setRepoId] = useUrlState("repo", "");
  const [accountFilter, setAccountFilter] = useUrlState("account", "");
  const [author, setAuthor] = useUrlState("author", "");
  const [isBot, setIsBot] = useUrlState("is_bot", "");
  const [ignoredMode, setIgnoredMode] = useUrlState<IgnoredMode>("ignored", "active", parseIgnoredMode);
  const [reviewFilter, setReviewFilter] = useUrlState("review", "");
  const [checkFilter, setCheckFilter] = useUrlState("check", "");
  const [readinessFilter, setReadinessFilter] = useUrlState("readiness", "");
  const [pageStr, setPageStr] = useUrlState("page", "1");

  const page = Math.max(1, Number.parseInt(pageStr, 10) || 1);
  const setPage = useCallback(
    (next: number) => {
      setPageStr(next <= 1 ? "1" : String(next));
    },
    [setPageStr],
  );

  const [textQuery, setTextQuery] = useState("");
  const [inputValue, setInputValue] = useState(searchQuery);
  const lastAppliedRef = useRef(searchQuery);

  // URL q 变更时同步到控件状态
  useEffect(() => {
    if (!searchQuery.trim()) return;
    const parsed = parseSearchSyntax(searchQuery);
    setTextQuery(parsed.text ?? "");
    if (parsed.repo) {
      const resolved = resolveRepoId(activeRepos, parsed.repo);
      if (resolved && resolved !== repoId) setRepoId(resolved);
    }
    if (parsed.state && parsed.state !== state) setState(parsed.state);
    if (parsed.author !== undefined && parsed.author !== author) setAuthor(parsed.author);
    if (parsed.isBot !== undefined) {
      const nextBot = parsed.isBot ? "true" : "false";
      if (nextBot !== isBot) setIsBot(nextBot);
    }
  }, [searchQuery, activeRepos, repoId, state, author, isBot, setRepoId, setState, setAuthor, setIsBot]);

  const applySearchInput = useCallback(
    (raw: string) => {
      if (raw === lastAppliedRef.current) return;
      lastAppliedRef.current = raw;
      const trimmed = raw.trim();
      if (!trimmed) {
        setTextQuery("");
        setSearchQuery("");
        setAuthor("");
        setIsBot("");
        setRepoId("");
        setPage(1);
        return;
      }
      const parsed = parseSearchSyntax(trimmed);
      setTextQuery(parsed.text ?? "");
      setSearchQuery(trimmed);
      setRepoId(resolveRepoId(activeRepos, parsed.repo));
      setState(parsed.state ?? "");
      setAuthor(parsed.author ?? "");
      setIsBot(parsed.isBot !== undefined ? (parsed.isBot ? "true" : "false") : "");
      setPage(1);
    },
    [activeRepos, setSearchQuery, setRepoId, setState, setAuthor, setIsBot, setPage],
  );

  useEffect(() => {
    const timer = window.setTimeout(() => {
      applySearchInput(inputValue);
    }, 350);
    return () => window.clearTimeout(timer);
  }, [inputValue, applySearchInput]);

  const syncSearchFromControls = (override: { repoId?: string; state?: string; isBot?: string }) => {
    const nextRepoId = override.repoId ?? repoId;
    const nextState = override.state ?? state;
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

  const accountOptions = useMemo(() => {
    const set = new Set<string>();
    for (const r of activeRepos) {
      const owner = extractAccountFromRepoName(r.full_name);
      if (owner) set.add(owner);
    }
    return Array.from(set)
      .sort((a, b) => a.localeCompare(b))
      .map((owner) => ({ value: owner, label: owner }));
  }, [activeRepos]);

  const repoOptions = useMemo(() => {
    const list = accountFilter
      ? activeRepos.filter((r) => extractAccountFromRepoName(r.full_name) === accountFilter)
      : activeRepos;
    return list.map((r) => ({ value: r.id, label: r.full_name }));
  }, [activeRepos, accountFilter]);

  const prQuery = useQuery<WorkItemsResponse>({
    queryKey: [
      "work-items",
      "pull_request",
      state,
      repoId,
      ignoredMode,
      reviewFilter,
      checkFilter,
      author,
      isBot,
      textQuery,
      page,
    ],
    queryFn: () => {
      const params = new URLSearchParams();
      params.set("kind", "pull_request");
      params.set("page", String(page));
      params.set("per_page", String(PAGE_SIZE));
      if (state) params.set("state", state);
      if (repoId) params.set("repository_id", repoId);
      if (ignoredMode === "ignored") params.set("ignored", "true");
      if (reviewFilter) params.set("review", reviewFilter);
      if (checkFilter) params.set("check", checkFilter);
      if (author) params.set("author", author);
      if (isBot !== "") params.set("is_bot", isBot);
      if (textQuery.trim()) params.set("search", textQuery.trim());
      return apiRequest<WorkItemsResponse>(`/api/v1/work-items?${params.toString()}`);
    },
  });

  const rawItems = useMemo(() => prQuery.data?.items ?? [], [prQuery.data]);
  const backendTotal = prQuery.data?.total ?? rawItems.length;

  // 客户端文本防御过滤 + 账户筛选
  const scopedItems = useMemo(() => {
    let list = filterWorkItemsByText(rawItems, textQuery);
    if (accountFilter) {
      list = list.filter((it) => extractAccountFromRepoName(it.repository_full_name) === accountFilter);
    }
    return list;
  }, [rawItems, textQuery, accountFilter]);

  // 总览指标计数（基于当前作用域内 PR 实时计算，与点击筛选完全一致）
  const metrics = useMemo(() => {
    let ready = 0;
    let blocked = 0;
    let pending = 0;
    for (const item of scopedItems) {
      const r = resolveMergeReadiness(item).key;
      if (r === "ready") ready++;
      else if (r === "blocked") blocked++;
      else if (r === "pending") pending++;
    }
    return { total: scopedItems.length, ready, blocked, pending };
  }, [scopedItems]);

  const displayedItems = useMemo(() => {
    if (!readinessFilter) return scopedItems;
    return scopedItems.filter((it) => resolveMergeReadiness(it).key === (readinessFilter as MergeReadinessKey));
  }, [scopedItems, readinessFilter]);

  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [detailItemId, setDetailItemId] = useState<string | null>(null);
  const [confirmDeleteItem, setConfirmDeleteItem] = useState<WorkItem | null>(null);
  const [batchError, setBatchError] = useState<string | null>(null);

  useEffect(() => {
    setSelectedIds(new Set());
    setBatchError(null);
  }, [state, repoId, accountFilter, ignoredMode, reviewFilter, checkFilter, readinessFilter, author, isBot, textQuery, page]);

  const { mutation: ignoreMutation, busyId: ignoreBusyId, errorMessage: ignoreError } = useIgnoreMutation(
    setWorkItemIgnored,
    ["work-items"],
  );

  const toggleIgnoreWithToast = useCallback(
    (id: string, nextIgnored: boolean) => {
      ignoreMutation.mutate(
        { id, ignored: nextIgnored },
        {
          onSuccess: () => {
            toast.success(nextIgnored ? "已归档该 PR" : "已将 PR 移回收件箱", {
              action: {
                label: "撤销",
                onClick: async () => {
                  await setWorkItemIgnored(id, !nextIgnored);
                  await Promise.all([
                    queryClient.invalidateQueries({ queryKey: ["work-items"] }),
                    queryClient.invalidateQueries({ queryKey: ["dashboard"] }),
                  ]);
                  toast.info("已恢复该 PR 先前状态");
                },
              },
            });
          },
        },
      );
    },
    [ignoreMutation, queryClient],
  );

  const batchIgnoreMutation = useMutation({
    mutationFn: ({ ids, ignored }: { ids: string[]; ignored: boolean }) =>
      batchSetWorkItemIgnored(ids, ignored),
    onSuccess: (_res, vars) => {
      setSelectedIds(new Set());
      void queryClient.invalidateQueries({ queryKey: ["work-items"] });
      void queryClient.invalidateQueries({ queryKey: ["dashboard"] });
      toast.success(
        vars.ignored
          ? `已归档 ${vars.ids.length} 条 PR`
          : `已将 ${vars.ids.length} 条 PR 移回收件箱`,
        {
          action: {
            label: "撤销",
            onClick: async () => {
              await batchSetWorkItemIgnored(vars.ids, !vars.ignored);
              await Promise.all([
                queryClient.invalidateQueries({ queryKey: ["work-items"] }),
                queryClient.invalidateQueries({ queryKey: ["dashboard"] }),
              ]);
              toast.info("已恢复批量操作前的状态");
            },
          },
        },
      );
    },
    onError: (err) => setBatchError(toApiError(err).message || "批量操作失败"),
  });

  const [deleteBusyId, setDeleteBusyId] = useState<string | null>(null);
  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteWorkItem(id),
    onMutate: (id) => setDeleteBusyId(id),
    onSuccess: (_, id) => {
      if (detailItemId === id) setDetailItemId(null);
      setConfirmDeleteItem(null);
      toast.success("已从本地删除 PR 记录");
    },
    onSettled: () => {
      setDeleteBusyId(null);
      void queryClient.invalidateQueries({ queryKey: ["work-items"] });
      void queryClient.invalidateQueries({ queryKey: ["dashboard"] });
    },
  });

  const detailItem = useMemo(
    () => (detailItemId ? displayedItems.find((it) => it.id === detailItemId) ?? rawItems.find((it) => it.id === detailItemId) ?? null : null),
    [detailItemId, displayedItems, rawItems],
  );

  const filtersActive =
    repoId !== "" ||
    accountFilter !== "" ||
    reviewFilter !== "" ||
    checkFilter !== "" ||
    readinessFilter !== "" ||
    author !== "" ||
    isBot !== "" ||
    searchQuery !== "" ||
    state !== "open";

  const clearFilters = () => {
    setRepoId("");
    setAccountFilter("");
    setState("open");
    setReviewFilter("");
    setCheckFilter("");
    setReadinessFilter("");
    setAuthor("");
    setIsBot("");
    setTextQuery("");
    setInputValue("");
    setSearchQuery("");
    lastAppliedRef.current = "";
    setPage(1);
  };

  const allSelected = displayedItems.length > 0 && displayedItems.every((it) => selectedIds.has(it.id));
  const toggleSelectAll = () => {
    if (allSelected) {
      setSelectedIds(new Set());
    } else {
      setSelectedIds(new Set(displayedItems.map((it) => it.id)));
    }
  };

  return (
    <div className="pr-page">
      <ModulePageHeader
        icon={<GitPullRequest size={20} aria-hidden="true" />}
        title="Pull Requests"
        actions={
          <>
            <ModuleStatusIndicator
              active={metrics.blocked === 0}
              label={
                prQuery.isFetching
                  ? "同步中…"
                  : `共 ${backendTotal} 条 · 本页 ${displayedItems.length} 条`
              }
            />
            <button
              type="button"
              className="secondary-button"
              onClick={() => prQuery.refetch()}
              disabled={prQuery.isFetching}
            >
              <RefreshCw size={14} className={prQuery.isFetching ? "spin" : ""} aria-hidden="true" />
              刷新
            </button>
          </>
        }
      />

      <MetricGrid>
        <MetricFilterLink
          label="当前视图 PR"
          value={metrics.total}
          caption={ignoredMode === "ignored" ? "已归档列表" : undefined}
          rail="accent"
          active={readinessFilter === ""}
          onClick={() => setReadinessFilter("")}
        />
        <MetricFilterLink
          label="可合入"
          value={metrics.ready}
          rail="success"
          active={readinessFilter === "ready"}
          onClick={() => setReadinessFilter(readinessFilter === "ready" ? "" : "ready")}
        />
        <MetricFilterLink
          label="受阻 / 需关注"
          value={metrics.blocked}
          rail="danger"
          active={readinessFilter === "blocked"}
          onClick={() => setReadinessFilter(readinessFilter === "blocked" ? "" : "blocked")}
        />
        <MetricFilterLink
          label="等待审核 / 检查"
          value={metrics.pending}
          rail="warning"
          active={readinessFilter === "pending"}
          onClick={() => setReadinessFilter(readinessFilter === "pending" ? "" : "pending")}
        />
      </MetricGrid>

      <FilterToolbar>
        <form
          className="pr-search-form"
          role="search"
          onSubmit={(e) => {
            e.preventDefault();
            applySearchInput(inputValue);
          }}
        >
          <input
            type="search"
            className="pr-search-input"
            placeholder="搜索 PR（支持 repo: is:open author: is:bot，按 / 聚焦）"
            value={inputValue}
            onChange={(e) => setInputValue(e.target.value)}
            onBlur={() => applySearchInput(inputValue)}
            aria-label="搜索 Pull Requests"
          />
          {inputValue ? (
            <button
              type="button"
              className="pr-search-clear"
              aria-label="清除搜索输入"
              onClick={() => {
                setInputValue("");
                applySearchInput("");
              }}
            >
              ×
            </button>
          ) : null}
        </form>

        <AccountSelector
          value={accountFilter}
          onChange={(next) => {
            setAccountFilter(next);
            if (next && repoId) {
              const target = activeRepos.find((r) => r.id === repoId);
              if (target && extractAccountFromRepoName(target.full_name) !== next) {
                setRepoId("");
              }
            }
            setPage(1);
          }}
          options={accountOptions}
        />

        <RepositorySelector
          value={repoId}
          onChange={(next) => {
            setRepoId(next);
            syncSearchFromControls({ repoId: next });
            setPage(1);
          }}
          options={repoOptions}
        />

        <select
          aria-label="PR 状态"
          value={state}
          onChange={(e) => {
            setState(e.target.value);
            syncSearchFromControls({ state: e.target.value });
            setPage(1);
          }}
        >
          <option value="">全部状态</option>
          <option value="open">未关闭</option>
          <option value="closed">已关闭</option>
        </select>

        <select
          aria-label="审核状态"
          value={reviewFilter}
          onChange={(e) => {
            setReviewFilter(e.target.value);
            setPage(1);
          }}
        >
          <option value="">全部审核</option>
          <option value="approved">已通过</option>
          <option value="changes_requested">需修改</option>
          <option value="pending">待审核</option>
        </select>

        <select
          aria-label="检查状态"
          value={checkFilter}
          onChange={(e) => {
            setCheckFilter(e.target.value);
            setPage(1);
          }}
        >
          <option value="">全部检查</option>
          <option value="passed">已通过</option>
          <option value="failed">未通过</option>
          <option value="pending">进行中</option>
        </select>

        <select
          aria-label="Merge Readiness"
          value={readinessFilter}
          onChange={(e) => setReadinessFilter(e.target.value)}
        >
          <option value="">全部合入状态</option>
          <option value="ready">可合入</option>
          <option value="blocked">受阻</option>
          <option value="pending">等待中</option>
          <option value="draft">草稿</option>
          <option value="unchecked">待评估</option>
        </select>

        <select
          aria-label="作者过滤"
          value={isBot}
          onChange={(e) => {
            setIsBot(e.target.value);
            syncSearchFromControls({ isBot: e.target.value });
            setPage(1);
          }}
        >
          <option value="">全部作者</option>
          <option value="false">仅真人</option>
          <option value="true">仅机器人</option>
        </select>

        <IgnoredToggle
          mode={ignoredMode}
          onChange={(next) => {
            setIgnoredMode(next);
            setPage(1);
          }}
        />

        {filtersActive ? (
          <button type="button" className="quiet-button" onClick={clearFilters}>
            清除筛选
          </button>
        ) : null}
      </FilterToolbar>

      {ignoreError ? <ErrorAlert title="归档操作失败" message={ignoreError} /> : null}
      {batchError ? <ErrorAlert title="操作失败" message={batchError} /> : null}

      {selectedIds.size > 0 ? (
        <BatchActionBar countLabel={`已选择 ${selectedIds.size} 条 PR`}>
          <button
            type="button"
            className="secondary-button"
            disabled={batchIgnoreMutation.isPending}
            onClick={() =>
              batchIgnoreMutation.mutate({
                ids: Array.from(selectedIds),
                ignored: ignoredMode !== "ignored",
              })
            }
          >
            {ignoredMode === "ignored" ? "批量移回收件箱" : "批量归档"}
          </button>
          <button type="button" className="quiet-button" onClick={() => setSelectedIds(new Set())}>
            取消选择
          </button>
        </BatchActionBar>
      ) : null}

      {prQuery.isPending ? (
        <LoadingState rows={6} />
      ) : prQuery.isError ? (
        <ErrorAlert
          title="加载 Pull Requests 失败"
          message={toApiError(prQuery.error).message || "请稍后重试"}
        />
      ) : displayedItems.length === 0 ? (
        <EmptyState
          illustration={filtersActive ? "clearing" : ignoredMode === "ignored" ? "clearing" : "mailbox"}
          title={
            filtersActive
              ? "没有符合筛选条件的 Pull Request"
              : ignoredMode === "ignored"
                ? "没有已归档的 Pull Request"
                : "收件箱暂无 Pull Request"
          }
          description={
            filtersActive
              ? "可尝试调整或清除筛选条件后重试。"
              : ignoredMode === "ignored"
                ? "已归档的 PR 会显示在这里，收到新的审核请求或重新打开时会自动唤醒。"
                : "安装 GitHub App 并完成仓库对账后，Pull Request 会自动同步到这里。"
          }
          action={
            filtersActive ? (
              <button type="button" className="primary-button" onClick={clearFilters}>
                清除筛选
              </button>
            ) : (
              <Link to="/">返回仪表盘</Link>
            )
          }
          actionArrow={!filtersActive}
        />
      ) : (
        <>
          <DataTable
            ariaLabel="Pull Requests 列表"
            tableClassName="pr-table"
            head={
              <tr>
                <th className="pr-col-select">
                  <input
                    type="checkbox"
                    aria-label="全选本页 PR"
                    checked={allSelected}
                    onChange={toggleSelectAll}
                  />
                </th>
                <th className="pr-col-title">Pull Request</th>
                <th className="pr-col-status">状态</th>
                <th className="pr-col-review">Review</th>
                <th className="pr-col-checks">Checks</th>
                <th className="pr-col-readiness">Merge Readiness</th>
                <th className="pr-col-updated">更新时间</th>
                <th className="pr-col-actions">操作</th>
              </tr>
            }
          >
            {displayedItems.map((it) => {
              const isExpanded = Boolean(expanded[it.id]);
              const stateKey = resolvePRStateKey(it);
              const reviewKey = resolvePRReviewKey(it);
              const checkKey = resolvePRCheckKey(it);
              const readiness = resolveMergeReadiness(it);
              const titleText = (it.title || "").trim() || "（无标题）";
              const isIgnored = Boolean(it.ignored || ignoredMode === "ignored");

              return (
                <Fragment key={it.id}>
                  <tr>
                    <td className="pr-col-select">
                      <span className="pr-select-cell">
                        <input
                          type="checkbox"
                          aria-label={`选择 #${it.number}`}
                          checked={selectedIds.has(it.id)}
                          onChange={(e) => {
                            setSelectedIds((prev) => {
                              const next = new Set(prev);
                              if (e.target.checked) next.add(it.id);
                              else next.delete(it.id);
                              return next;
                            });
                          }}
                        />
                        <button
                          type="button"
                          className="pr-expand-btn"
                          aria-expanded={isExpanded}
                          aria-label={isExpanded ? `收起 #${it.number} 详情` : `展开 #${it.number} 详情`}
                          onClick={() => setExpanded((prev) => ({ ...prev, [it.id]: !prev[it.id] }))}
                        >
                          {isExpanded ? <ChevronDown size={14} aria-hidden="true" /> : <ChevronRight size={14} aria-hidden="true" />}
                        </button>
                      </span>
                    </td>
                    <td className="pr-col-title">
                      <div className="pr-title-cell">
                        <div className="pr-title-row">
                          <span className="pr-number">#{it.number}</span>
                          <button
                            type="button"
                            className="pr-title-btn"
                            title={titleText}
                            onClick={() => setDetailItemId(it.id)}
                          >
                            {titleText}
                          </button>
                        </div>
                        <div className="pr-meta-row">
                          {it.repository_full_name ? (
                            <span className="pr-repo-name" title={it.repository_full_name}>
                              {it.repository_full_name}
                            </span>
                          ) : null}
                          {it.author ? (
                            <span>
                              @{it.author}
                              {isBotAuthor(it.author, it.author_is_bot) ? <BotBadge /> : null}
                            </span>
                          ) : null}
                          {it.labels && it.labels.length > 0 ? (
                            <span className="pr-labels-inline">
                              {it.labels.slice(0, 2).map((label) => (
                                <span key={label} className="pr-label-chip" title={label}>
                                  {label}
                                </span>
                              ))}
                              {it.labels.length > 2 ? (
                                <span className="pr-label-chip">+{it.labels.length - 2}</span>
                              ) : null}
                            </span>
                          ) : null}
                        </div>
                      </div>
                    </td>
                    <td className="pr-col-status">
                      <SemanticStatus value={stateKey} statusMap={PR_STATE_MAP} />
                    </td>
                    <td className="pr-col-review">
                      <SemanticStatus value={reviewKey} statusMap={PR_REVIEW_MAP} />
                      {it.reviewers && it.reviewers.length > 0 ? (
                        <span className="pr-cell-sub" title={it.reviewers.join(", ")}>
                          {it.reviewers.slice(0, 2).join(", ")}
                        </span>
                      ) : null}
                    </td>
                    <td className="pr-col-checks">
                      <SemanticStatus value={checkKey} statusMap={PR_CHECK_MAP} />
                      <span className="pr-cell-sub">{formatChecksSummary(it)}</span>
                    </td>
                    <td className="pr-col-readiness">
                      <SemanticStatus value={readiness.key} statusMap={PR_MERGE_READINESS_MAP} />
                      <span className="pr-cell-sub" title={readiness.reason}>
                        {readiness.reason}
                      </span>
                    </td>
                    <td className="pr-col-updated">
                      {it.source_updated_at ? <RelativeTime date={it.source_updated_at} /> : <span className="rs-muted">—</span>}
                    </td>
                    <td className="pr-col-actions">
                      <SegmentedActions
                        items={[
                          {
                            key: "detail",
                            label: "详情",
                            icon: <Eye size={13} aria-hidden="true" />,
                            accent: true,
                            onClick: () => setDetailItemId(it.id),
                          },
                          ...(it.html_url
                            ? [
                                {
                                  key: "github",
                                  label: "GitHub",
                                  icon: <ExternalLink size={13} aria-hidden="true" />,
                                  onClick: () => window.open(it.html_url, "_blank", "noopener,noreferrer"),
                                },
                              ]
                            : []),
                          {
                            key: "ignore",
                            label: isIgnored ? "恢复" : "归档",
                            icon: isIgnored ? <ArchiveRestore size={13} aria-hidden="true" /> : <Archive size={13} aria-hidden="true" />,
                            disabled: ignoreBusyId === it.id,
                            onClick: () => toggleIgnoreWithToast(it.id, !isIgnored),
                          },
                          {
                            key: "delete",
                            label: "删除",
                            icon: <Trash2 size={13} aria-hidden="true" />,
                            disabled: deleteBusyId === it.id,
                            onClick: () => setConfirmDeleteItem(it),
                          },
                        ]}
                      />
                    </td>
                  </tr>
                  {isExpanded ? (
                    <ExpandableTableRow colSpan={8}>
                      <PRExpandedPanel
                        item={it}
                        onChatOpsSuccess={() => queryClient.invalidateQueries({ queryKey: ["work-items"] })}
                      />
                    </ExpandableTableRow>
                  ) : null}
                </Fragment>
              );
            })}
          </DataTable>

          <Pagination
            page={page}
            total={backendTotal}
            size={PAGE_SIZE}
            setPage={setPage}
          />
        </>
      )}

      <PRDetailDrawer
        item={detailItem}
        ignored={Boolean(detailItem?.ignored || ignoredMode === "ignored")}
        ignoreBusy={detailItem !== null && ignoreBusyId === detailItem.id}
        deleteBusy={detailItem !== null && deleteBusyId === detailItem.id}
        navigation={buildDrawerNavigation(displayedItems, detailItemId, (it) => it.id, setDetailItemId)}
        onClose={() => setDetailItemId(null)}
        onToggleIgnore={(target) =>
          toggleIgnoreWithToast(target.id, !(target.ignored || ignoredMode === "ignored"))
        }
        onRequestDelete={(target) => setConfirmDeleteItem(target)}
        onChatOpsSuccess={() => queryClient.invalidateQueries({ queryKey: ["work-items"] })}
      />

      <ConfirmDialog
        open={confirmDeleteItem !== null}
        title="删除本地 PR 记录"
        message={
          confirmDeleteItem
            ? `确定要从本地彻底删除 #${confirmDeleteItem.number} ${(confirmDeleteItem.title || "").trim() || "（无标题）"} 吗？此操作不会删除 GitHub 远端 PR。`
            : ""
        }
        confirmLabel="确认删除"
        busyLabel="删除中…"
        danger={true}
        busy={confirmDeleteItem !== null && deleteBusyId === confirmDeleteItem.id}
        onConfirm={async () => {
          if (confirmDeleteItem) {
            await deleteMutation.mutateAsync(confirmDeleteItem.id);
          }
        }}
        onCancel={() => setConfirmDeleteItem(null)}
      />
    </div>
  );
}

export function PullRequestsPage() {
  return (
    <FeatureGuard
      featureKey="feature.pull_requests"
      featureName="Pull Requests"
      description="自有仓与外部公开仓的 PR 审查工作台。默认显示未关闭，已归档仓库与已忽略项不计入。"
    >
      <PullRequestsWorkspace />
    </FeatureGuard>
  );
}
