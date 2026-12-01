import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { EmptyState } from "../../../components/empty-state";
import { ErrorAlert } from "../../../components/error-alert";
import { RelativeTime } from "../../../components/relative-time";
import { toApiError } from "../../../lib/api/errors";
import { workItemStateLabel } from "../../../lib/format";
import { parseSearchSyntax, serializeSearchSyntax } from "../../../lib/search-syntax";
import { parseIgnoredMode, useUrlState } from "../../../lib/use-url-state";
import {
  batchSetWorkItemIgnored,
  deleteWorkItem,
  setWorkItemIgnored,
} from "../api";
import { AIReviewCard } from "../components/ai-review-card";
import { IssueTriageCard } from "../components/issue-triage-card";
import { EventListBody, ItemActions, useInfiniteList } from "../components/list-primitives";
import {
  BatchActionBar,
  BotBadge,
  ClearFiltersButton,
  FeatureGuard,
  IgnoredToggle,
  ListShell,
  RepoFilterSelect,
  StateFilterButtons,
  useActiveRepos,
  useIgnoreMutation,
  type IgnoredMode,
} from "../list-shared";
import {
  type WorkItem,
  filterWorkItemsByText,
  isBotAuthor,
  resolveRepoId,
} from "../work-item-helpers";

function WorkItemsList({ kind: defaultKind, title, description }: { kind: string; title: string; description: string }) {
  const { active: activeRepos } = useActiveRepos();

  // 筛选条件与搜索语法同步到 URL（?q=&kind=&state=&repo=&author=&is_bot=&ignored=&review=&check=）
  const [searchQuery, setSearchQuery] = useUrlState("q", "");
  const [kind, setKind] = useUrlState("kind", defaultKind);
  const [state, setState] = useUrlState<string>("state", "open");
  const [repoId, setRepoId] = useUrlState("repo", "");
  const [author, setAuthor] = useUrlState("author", "");
  const [isBot, setIsBot] = useUrlState("is_bot", "");
  const [ignoredMode, setIgnoredMode] = useUrlState<IgnoredMode>("ignored", "active", parseIgnoredMode);
  const [reviewFilter, setReviewFilter] = useUrlState("review", "");
  const [checkFilter, setCheckFilter] = useUrlState("check", "");

  const [textQuery, setTextQuery] = useState("");
  const [inputValue, setInputValue] = useState(searchQuery);
  const lastAppliedRef = useRef(searchQuery);

  // 初始化或 URL 中 q 变更时同步到控件状态。
  // 依赖包含各控件现值：每次只写差异值，值写入后即相等，effect 收敛不会循环。
  useEffect(() => {
    if (!searchQuery.trim()) return;
    const parsed = parseSearchSyntax(searchQuery);
    setTextQuery(parsed.text ?? "");
    if (parsed.repo) {
      const resolved = resolveRepoId(activeRepos, parsed.repo);
      // 仅补写命中值：URL 上的 repo 参数可能是权威来源，未命中时不清空。
      if (resolved && resolved !== repoId) {
        setRepoId(resolved);
      }
    }
    if (parsed.kind && parsed.kind !== kind) {
      setKind(parsed.kind);
    }
    if (parsed.state && parsed.state !== state) {
      setState(parsed.state);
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
    kind,
    state,
    author,
    isBot,
    setRepoId,
    setKind,
    setState,
    setAuthor,
    setIsBot,
  ]);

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
        return;
      }

      const parsed = parseSearchSyntax(trimmed);
      setTextQuery(parsed.text ?? "");
      setSearchQuery(trimmed);

      // 仓库前缀未命中任何活跃仓时清空，避免残留上一次的 repository_id 继续过滤。
      setRepoId(resolveRepoId(activeRepos, parsed.repo));

      if (parsed.kind) {
        setKind(parsed.kind);
      } else {
        setKind(defaultKind);
      }

      if (parsed.state) {
        setState(parsed.state);
      } else {
        setState("");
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
    [activeRepos, defaultKind, setTextQuery, setSearchQuery, setRepoId, setKind, setState, setAuthor, setIsBot],
  );

  // 搜索输入防抖
  useEffect(() => {
    const timer = setTimeout(() => {
      applySearchInput(inputValue);
    }, 400);
    return () => clearTimeout(timer);
  }, [inputValue, applySearchInput]);

  // 下拉与切换控件变动时，双向反写搜索框。
  // override 为本次变更的控件值，其余取当前值，避免四个控件各自复制一份序列化逻辑。
  const syncSearchFromControls = (override: {
    repoId?: string;
    kind?: string;
    state?: string;
    isBot?: string;
  }) => {
    const nextRepoId = override.repoId ?? repoId;
    const nextKind = override.kind ?? kind;
    const nextState = override.state ?? state;
    const nextIsBot = override.isBot ?? isBot;
    const repoObj = activeRepos.find((r) => r.id === nextRepoId);
    const newQ = serializeSearchSyntax({
      repo: repoObj?.full_name,
      kind: nextKind === "pull_request" || nextKind === "issue" ? nextKind : undefined,
      state: nextState === "open" || nextState === "closed" ? nextState : undefined,
      isBot: nextIsBot === "true" ? true : nextIsBot === "false" ? false : undefined,
      author: author || undefined,
      text: textQuery || undefined,
    });
    lastAppliedRef.current = newQ;
    setInputValue(newQ);
    setSearchQuery(newQ);
  };

  const handleRepoChange = (newRepoId: string) => {
    setRepoId(newRepoId);
    syncSearchFromControls({ repoId: newRepoId });
  };

  const handleKindChange = (newKind: string) => {
    setKind(newKind);
    syncSearchFromControls({ kind: newKind });
  };

  const handleStateChange = (newState: string) => {
    setState(newState);
    syncSearchFromControls({ state: newState });
  };

  const handleBotChange = (newIsBot: string) => {
    setIsBot(newIsBot);
    syncSearchFromControls({ isBot: newIsBot });
  };

  const { q, items, total } = useInfiniteList<WorkItem>({
    queryKey: [
      "work-items",
      kind,
      state,
      repoId,
      ignoredMode,
      reviewFilter,
      checkFilter,
      author,
      isBot,
      textQuery,
    ],
    endpoint: "/api/v1/work-items",
    buildParams: (params) => {
      if (kind) params.set("kind", kind);
      if (state) params.set("state", state);
      if (repoId) params.set("repository_id", repoId);
      if (ignoredMode === "ignored") params.set("ignored", "true");
      if (reviewFilter) params.set("review", reviewFilter);
      if (checkFilter) params.set("check", checkFilter);
      if (author) params.set("author", author);
      if (isBot !== "") params.set("is_bot", isBot);
      if (textQuery.trim()) params.set("search", textQuery.trim());
    },
  });

  const queryClient = useQueryClient();
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [batchError, setBatchError] = useState<string | null>(null);

  useEffect(() => {
    setSelectedIds(new Set());
    setBatchError(null);
  }, [kind, state, repoId, ignoredMode, reviewFilter, checkFilter, author, isBot, textQuery]);

  const batchIgnoreMutation = useMutation({
    mutationFn: (ids: string[]) => batchSetWorkItemIgnored(ids, ignoredMode !== "ignored"),
    onSuccess: () => {
      setSelectedIds(new Set());
      queryClient.invalidateQueries({ queryKey: ["work-items"] });
      queryClient.invalidateQueries({ queryKey: ["dashboard"] });
    },
    onError: (err) => setBatchError(toApiError(err).message || "批量操作失败"),
  });

  const { mutation: ignoreMutation, busyId, errorMessage } = useIgnoreMutation(setWorkItemIgnored, ["work-items"]);
  const [deleteBusyId, setDeleteBusyId] = useState<string | null>(null);
  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteWorkItem(id),
    onMutate: (id) => setDeleteBusyId(id),
    onSettled: () => {
      setDeleteBusyId(null);
      queryClient.invalidateQueries({ queryKey: ["work-items"] });
      queryClient.invalidateQueries({ queryKey: ["dashboard"] });
    },
    onError: (err) => setBatchError(toApiError(err).message || "删除失败"),
  });
  const filtersActive =
    repoId !== "" ||
    reviewFilter !== "" ||
    checkFilter !== "" ||
    author !== "" ||
    isBot !== "" ||
    searchQuery !== "" ||
    state !== "open" ||
    kind !== defaultKind;

  const clearFilters = () => {
    setRepoId("");
    setState("open");
    setKind(defaultKind);
    setReviewFilter("");
    setCheckFilter("");
    setAuthor("");
    setIsBot("");
    setTextQuery("");
    setInputValue("");
    setSearchQuery("");
    lastAppliedRef.current = "";
  };

  const displayedItems = useMemo(() => filterWorkItemsByText(items, textQuery), [items, textQuery]);
  const displayedTotal = total;

  return (
    <ListShell eyebrow="仓库" title={title} description={description}>
      <div className="filter-bar filter-bar--wrap">
        <form
          className="search-form"
          onSubmit={(e) => {
            e.preventDefault();
            applySearchInput(inputValue);
          }}
          role="search"
        >
          <input
            type="search"
            className="search-input"
            placeholder="搜索工作项，支持 repo: is:pr is:open author: is:bot ..."
            value={inputValue}
            onChange={(e) => setInputValue(e.target.value)}
            onBlur={() => applySearchInput(inputValue)}
            aria-label="搜索工作项"
          />
          {inputValue ? (
            <button
              type="button"
              className="search-clear-btn"
              onClick={() => {
                setInputValue("");
                applySearchInput("");
              }}
              aria-label="清除搜索输入"
            >
              ×
            </button>
          ) : null}
        </form>
        <StateFilterButtons
          options={[
            { value: "", label: "全部类型" },
            { value: "issue", label: "Issue" },
            { value: "pull_request", label: "PR" },
          ]}
          value={kind}
          onChange={handleKindChange}
        />
        <StateFilterButtons
          options={[
            { value: "", label: "全部" },
            { value: "open", label: "未关闭" },
            { value: "closed", label: "已关闭" },
          ]}
          value={state}
          onChange={handleStateChange}
        />
        <IgnoredToggle mode={ignoredMode} onChange={setIgnoredMode} />
        <span className="filter-bar__sep" />
        <RepoFilterSelect value={repoId} onChange={handleRepoChange} repos={activeRepos} />
        <label className="repo-filter">
          <span className="sr-only">作者过滤</span>
          <select
            value={isBot}
            onChange={(e) => handleBotChange(e.target.value)}
            aria-label="作者过滤"
          >
            <option value="">全部作者</option>
            <option value="false">仅真人</option>
            <option value="true">仅机器人</option>
          </select>
        </label>
        {kind === "pull_request" && (
          <>
            <span className="filter-bar__sep" />
            <label className="repo-filter">
              <span className="sr-only">审核状态</span>
              <select value={reviewFilter} onChange={(e) => setReviewFilter(e.target.value)} aria-label="审核状态">
                <option value="">全部审核</option>
                <option value="approved">已通过</option>
                <option value="changes_requested">需修改</option>
                <option value="pending">待审核</option>
              </select>
            </label>
            <label className="repo-filter">
              <span className="sr-only">检查状态</span>
              <select value={checkFilter} onChange={(e) => setCheckFilter(e.target.value)} aria-label="检查状态">
                <option value="">全部检查</option>
                <option value="passed">已通过</option>
                <option value="failed">未通过</option>
                <option value="pending">进行中</option>
              </select>
            </label>
          </>
        )}
        {filtersActive ? (
          <ClearFiltersButton onClick={clearFilters} />
        ) : null}
      </div>
      {errorMessage ? <ErrorAlert title="忽略操作失败" message={errorMessage} /> : null}
      {batchError ? <ErrorAlert title="批量操作失败" message={batchError} /> : null}
      <BatchActionBar
        selectedCount={selectedIds.size}
        onClear={() => setSelectedIds(new Set())}
        onBatchIgnore={() => batchIgnoreMutation.mutate(Array.from(selectedIds))}
        actionLabel={ignoredMode === "ignored" ? "批量移回收件箱" : "批量归档"}
        isPending={batchIgnoreMutation.isPending}
      />
      <EventListBody
        query={q}
        items={displayedItems}
        total={displayedTotal}
        emptyState={
          <EmptyState
            illustration={filtersActive ? "clearing" : ignoredMode === "ignored" ? "clearing" : "mailbox"}
            title={
              filtersActive
                ? "没有符合筛选条件的项目"
                : ignoredMode === "ignored"
                  ? "没有已归档的项目"
                  : "收件箱暂无工作项"
            }
            description={
              filtersActive
                ? "可尝试调整或清除筛选条件后重试。"
                : ignoredMode === "ignored"
                  ? "已归档的 Issues 或 PR 会显示在这里，收到人类指派、审核请求或重新打开时会自动唤醒。"
                  : "安装 GitHub App 并完成对账后，相关数据会自动同步到这里。已归档仓库的历史项默认不显示。"
            }
            action={
              filtersActive ? (
                // 清除筛选是操作而非导航：关闭右箭头，避免暗示跳转。
                <ClearFiltersButton variant="primary" onClick={clearFilters} />
              ) : (
                <Link to="/">返回仪表盘</Link>
              )
            }
            actionArrow={!filtersActive}
          />
        }
      >
        {displayedItems.map((it) => {
            const num = it.number ?? 0;
            const itemTitle = (it.title || "").trim() || "（无标题）";
            return (
              <li key={it.id}>
                  <div className="pr-header">
                    <label style={{ display: "inline-flex", alignItems: "center", cursor: "pointer", marginRight: "0.25rem" }}>
                      <input
                        type="checkbox"
                        aria-label={`选择 #${num}`}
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
                    </label>
                    <span className={`event-kind state-${it.state || "open"}`}>{workItemStateLabel(it.state)}</span>
                    {it.draft && <span className="draft-badge">Draft</span>}
                    {it.merged && <span className="merged-badge">Merged</span>}
                    {it.ignored && <span className="ignored-badge">已归档</span>}
                    {it.repository_full_name ? <span className="event-repo">{it.repository_full_name}</span> : null}
                    <strong title={itemTitle}>
                      #{num} {itemTitle}
                    </strong>
                  </div>
                  <div className="pr-meta">
                    <span className="muted">
                      {it.author ? ` · ${it.author}` : ""}
                      {isBotAuthor(it.author, it.author_is_bot) && <BotBadge />}
                    </span>
                    {it.labels && it.labels.length > 0 && (
                      <div className="labels">
                        {it.labels.slice(0, 3).map((label) => (
                          <span key={label} className="label">
                            {label}
                          </span>
                        ))}
                        {it.labels.length > 3 && <span className="label-more">+{it.labels.length - 3}</span>}
                      </div>
                    )}
                    {it.assignees && it.assignees.length > 0 && (
                      <span className="assignees">→ {it.assignees.join(", ")}</span>
                    )}
                    {it.milestone && <span className="milestone">🎯 {it.milestone}</span>}
                    {it.source_updated_at && <RelativeTime date={it.source_updated_at} className="updated-at" />}
                  </div>
                  <div className="pr-status">
                    {it.review_decision ? (
                      <span className={`review-badge review-${it.review_decision}`}>
                        {it.review_decision === "approved"
                          ? "✅ 审核通过"
                          : it.review_decision === "changes_requested"
                            ? "❌ 需要修改"
                            : it.review_state || "审核中"}
                      </span>
                    ) : it.reviewers && it.reviewers.length > 0 ? (
                      <span className="review-badge review-pending">⏳ 等待审核</span>
                    ) : null}
                    {it.reviewers && it.reviewers.length > 0 && (
                      <span className="reviewers">👀 {it.reviewers.join(", ")}</span>
                    )}
                    {it.checks_total && it.checks_total > 0 && (
                      <span className={`check-badge check-${it.check_status || "pending"}`}>
                        {it.check_status === "success" ? "✅" : it.check_status === "failure" ? "❌" : "⏳"}
                        {it.checks_passed}/{it.checks_total} 项检查通过
                      </span>
                    )}
                  </div>
                  {kind === "pull_request" && <AIReviewCard workItemId={it.id} item={it} />}
                  {kind === "issue" && <IssueTriageCard workItemId={it.id} item={it} />}
                  <ItemActions
                    htmlUrl={it.html_url}
                    ignored={it.ignored || ignoredMode === "ignored"}
                    busy={busyId === it.id}
                    onToggleIgnore={() =>
                      ignoreMutation.mutate({
                        id: it.id,
                        ignored: !(it.ignored || ignoredMode === "ignored"),
                      })
                    }
                    onDelete={() => {
                      if (window.confirm(`确定要从本地彻底删除 #${num} ${itemTitle} 吗？`)) {
                        deleteMutation.mutate(it.id);
                      }
                    }}
                    deleteBusy={deleteBusyId === it.id}
                  />
              </li>
            );
            })}
      </EventListBody>
    </ListShell>
  );
}

export function IssuesPage() {
  return (
    <FeatureGuard featureKey="feature.issues" featureName="Issues" description="自有仓与外部公开仓的 Issue 列表。默认显示未关闭，已归档仓库与已忽略项不计入。">
      <WorkItemsList
        kind="issue"
        title="Issues"
        description="自有仓与外部公开仓的 Issue 列表。默认显示未关闭，已归档仓库与已忽略项不计入。"
      />
    </FeatureGuard>
  );
}

export function PullRequestsPage() {
  return (
    <FeatureGuard featureKey="feature.pull_requests" featureName="Pull Requests" description="自有仓与外部公开仓的 PR 列表。默认显示未关闭，已归档仓库与已忽略项不计入。">
      <WorkItemsList
        kind="pull_request"
        title="Pull Requests"
        description="自有仓与外部公开仓的 PR 列表。默认显示未关闭，已归档仓库与已忽略项不计入。"
      />
    </FeatureGuard>
  );
}
