import { Fragment, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronRight, ExternalLink, RefreshCw } from "lucide-react";

import {
  ApiErrorAlert,
  DataTable,
  EmptyState,
  ExpandableTableRow,
  FilterToolbar,
  LoadingState,
  Pagination,
  SemanticStatus,
  SettingsSection,
} from "../../components/module";
import type { WorkItem } from "../monitor/work-item-helpers";
import { recentPRWorkItemsQueryOptions, workItemAIReviewQueryOptions } from "./api";
import { formatDateTime, REVIEW_VERDICT_STATUS_MAP, resolveReviewVerdictKey } from "./display";

function PRReviewDetailRow({ workItem }: { workItem: WorkItem }) {
  const reviewQuery = useQuery(workItemAIReviewQueryOptions(workItem.id));

  if (reviewQuery.isLoading) {
    return <p className="field-hint">正在加载 PR #{workItem.number} 的 AI 审查报告…</p>;
  }
  if (reviewQuery.isError) {
    return <ApiErrorAlert error={reviewQuery.error} title="加载审查报告失败" />;
  }
  const review = reviewQuery.data;
  if (!review) {
    return (
      <p className="field-hint">
        该 PR 暂无 AI 审查记录（可在 Pull Requests 页面手动触发审查）。
      </p>
    );
  }

  const verdictKey = resolveReviewVerdictKey(review);

  return (
    <div className="ai-review-detail">
      <div className="ai-review-detail__header">
        <SemanticStatus value={verdictKey} statusMap={REVIEW_VERDICT_STATUS_MAP} />
        <span className="ai-review-detail__meta">
          评分：{review.score}/100 · 风险：{review.merge_risk || "—"} · 审查时间：
          {formatDateTime(review.reviewed_at)}
        </span>
        {review.decision_model ? (
          <span className="ai-review-detail__meta">模型：{review.decision_model}</span>
        ) : null}
      </div>

      {review.skip_reason ? (
        <p className="callout callout--warn" style={{ margin: "0.5rem 0" }}>
          已跳过深度审查：{review.skip_reason}
        </p>
      ) : null}

      <p className="ai-review-detail__summary">{review.summary}</p>

      {review.security_risks?.length ? (
        <div className="ai-review-detail__block">
          <strong>安全风险</strong>
          <ul>
            {review.security_risks.map((risk, idx) => (
              <li key={idx}>{risk}</li>
            ))}
          </ul>
        </div>
      ) : null}

      {review.breaking_risks?.length ? (
        <div className="ai-review-detail__block">
          <strong>破坏性变更风险</strong>
          <ul>
            {review.breaking_risks.map((risk, idx) => (
              <li key={idx}>{risk}</li>
            ))}
          </ul>
        </div>
      ) : null}
    </div>
  );
}

export function AIReviewHistorySection() {
  const [page, setPage] = useState(1);
  const [search, setSearch] = useState("");
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const perPage = 15;

  const prsQuery = useQuery(recentPRWorkItemsQueryOptions(page, perPage));
  const rawItems = useMemo(() => prsQuery.data?.items ?? [], [prsQuery.data?.items]);
  const total = prsQuery.data?.total ?? rawItems.length;

  const filteredItems = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return rawItems;
    return rawItems.filter((item) =>
      [item.title, `#${item.number}`, item.author, item.repository_full_name ?? ""]
        .join(" ")
        .toLowerCase()
        .includes(q),
    );
  }, [rawItems, search]);

  return (
    <SettingsSection legend="PR AI 审查历史（只读）">
      <div className="ai-section-head">
        <p className="field-hint" style={{ margin: 0 }}>
          展示近期纳管 PR 的真实审查记录。点击任意行按需展开查看 AI 审查报告、风险归因与门控跳过原因。
        </p>
        <button
          type="button"
          className="secondary-button"
          onClick={() => prsQuery.refetch()}
          disabled={prsQuery.isFetching}
        >
          <RefreshCw size={14} aria-hidden="true" />
          刷新
        </button>
      </div>

      <FilterToolbar>
        <input
          type="search"
          aria-label="搜索 PR 审查历史"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder="搜索 PR 标题、编号或作者…"
        />
        {search ? (
          <button type="button" className="quiet-button" onClick={() => setSearch("")}>
            清空
          </button>
        ) : null}
      </FilterToolbar>

      {prsQuery.isError ? (
        <ApiErrorAlert error={prsQuery.error} title="无法加载 PR 审查历史" />
      ) : prsQuery.isLoading ? (
        <LoadingState rows={4} />
      ) : filteredItems.length === 0 ? (
        <EmptyState
          title="无数据"
          description={search ? "没有匹配当前搜索条件的 PR 记录。" : "当前暂无纳管的 PR 审查历史记录。"}
        />
      ) : (
        <>
          <DataTable
            ariaLabel="PR AI 审查历史列表"
            head={
              <tr>
                <th style={{ width: "36px" }} aria-label="展开" />
                <th>PR</th>
                <th>作者</th>
                <th>状态</th>
                <th>更新时间</th>
                <th>外链</th>
              </tr>
            }
          >
            {filteredItems.map((item) => {
              const isExpanded = expandedId === item.id;
              return (
                <Fragment key={item.id}>
                  <tr>
                    <td>
                      <button
                        type="button"
                        className="quiet-button quiet-button--compact"
                        aria-expanded={isExpanded}
                        aria-label={isExpanded ? `收起 PR #${item.number} 审查详情` : `展开 PR #${item.number} 审查详情`}
                        onClick={() => setExpandedId(isExpanded ? null : item.id)}
                      >
                        {isExpanded ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
                      </button>
                    </td>
                    <td>
                      <div className="ai-history-title">
                        <span className="ai-history-num">#{item.number}</span>
                        <span className="ai-history-text">{item.title}</span>
                      </div>
                    </td>
                    <td>{item.author || "—"}</td>
                    <td>{item.state || "open"}</td>
                    <td>{formatDateTime(item.source_updated_at)}</td>
                    <td>
                      {item.html_url ? (
                        <a
                          href={item.html_url}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="quiet-button quiet-button--compact"
                          aria-label={`在 GitHub 打开 PR #${item.number}`}
                        >
                          <ExternalLink size={14} aria-hidden="true" />
                        </a>
                      ) : (
                        "—"
                      )}
                    </td>
                  </tr>
                  {isExpanded ? (
                    <ExpandableTableRow colSpan={6}>
                      <PRReviewDetailRow workItem={item} />
                    </ExpandableTableRow>
                  ) : null}
                </Fragment>
              );
            })}
          </DataTable>

          {total > perPage ? (
            <Pagination
              page={page}
              size={perPage}
              total={total}
              setPage={setPage}
            />
          ) : null}
        </>
      )}
    </SettingsSection>
  );
}
