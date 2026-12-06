import { useMemo, type ReactNode } from "react";
import { RotateCcw } from "lucide-react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { QueryGate, type QueryGateQuery } from "../../../components/query-gate";
import { apiRequest } from "../../../lib/api/client";
import { type Page } from "../api";
import { IgnoreButton } from "../list-shared";

export function useInfiniteList<T>(opts: {
  queryKey: unknown[];
  endpoint: string;
  perPage?: number;
  staleTime?: number;
  buildParams?: (params: URLSearchParams) => void;
}) {
  const q = useInfiniteQuery({
    queryKey: opts.queryKey,
    staleTime: opts.staleTime,
    queryFn: ({ pageParam, signal }) => {
      const params = new URLSearchParams({ per_page: String(opts.perPage ?? 50), page: String(pageParam) });
      opts.buildParams?.(params);
      return apiRequest<Page<T>>(`${opts.endpoint}?${params.toString()}`, { signal });
    },
    initialPageParam: 1,
    getNextPageParam: (lastPage) =>
      lastPage.page * lastPage.per_page < lastPage.total ? lastPage.page + 1 : undefined,
  });
  // flatMap 仅在 pages 引用变化时重建：避免列表滚动/重渲染时反复摊平同一数据数组。
  const items = useMemo(() => q.data?.pages.flatMap((page) => page.items ?? []) ?? [], [q.data]);
  const total = q.data?.pages[q.data.pages.length - 1]?.total ?? 0;
  return { q, items, total };
}

/** 条目操作区：GitHub 查看链接 + 忽略切换 + 删除。 */
export function ItemActions({
  htmlUrl,
  ignored,
  busy,
  onToggleIgnore,
  onDelete,
  deleteBusy,
}: {
  htmlUrl?: string;
  ignored?: boolean;
  busy?: boolean;
  onToggleIgnore: () => void;
  onDelete?: () => void;
  deleteBusy?: boolean;
}) {
  return (
    <div className="item-actions">
      {htmlUrl ? (
        <a className="quiet-button quiet-button--compact" href={htmlUrl} target="_blank" rel="noopener noreferrer" title="在新窗口打开">
          在 GitHub 查看
        </a>
      ) : null}
      <IgnoreButton ignored={ignored} busy={busy} onToggle={onToggleIgnore} />
      {onDelete ? (
        <button
          type="button"
          className="quiet-button quiet-button--compact quiet-button--danger"
          disabled={deleteBusy}
          onClick={onDelete}
          title="彻底从本地删除（适用于 GitHub 已删除条目）"
        >
          {deleteBusy ? "删除中…" : "删除"}
        </button>
      ) : null}
    </div>
  );
}

/** 事件列表主体：QueryGate 三态守卫 + 事件列表 + 底部加载条。 */
export function EventListBody({
  query,
  items,
  total,
  emptyState,
  children,
}: {
  query: QueryGateQuery & {
    hasNextPage?: boolean;
    isFetchingNextPage?: boolean;
    fetchNextPage: () => void;
  };
  items: unknown[];
  total: number;
  emptyState: ReactNode;
  children: ReactNode;
}) {
  return (
    <QueryGate query={query} isEmpty={items.length === 0} emptyState={emptyState}>
      <>
        <ul className="event-list">{children}</ul>
        <ListFooter
          shown={items.length}
          total={total}
          hasNextPage={query.hasNextPage ?? false}
          fetchingNextPage={query.isFetchingNextPage ?? false}
          loadError={query.error}
          onLoadMore={() => query.fetchNextPage()}
        />
      </>
    </QueryGate>
  );
}

export function ReviewRiskList({ label, tone, items }: { label: string; tone: "danger" | "warning" | "muted"; items: string[] }) {
  const color = tone === "danger" ? "var(--danger-fg)" : tone === "warning" ? "var(--warning-fg)" : undefined;
  return (
    <div style={{ marginTop: "0.5rem" }}>
      <strong className={tone === "muted" ? "muted" : undefined} style={color ? { color } : undefined}>
        {label}
      </strong>
      <ul style={{ margin: "0.25rem 0 0 1.25rem", padding: 0, listStyleType: "disc" }}>
        {items.map((item, idx) => (
          <li key={`${idx}-${item}`} style={{ marginTop: "0.15rem", lineHeight: 1.45, color: "var(--text-secondary)" }}>{item}</li>
        ))}
      </ul>
    </div>
  );
}

/**
 * 维护者合并裁决阶梯：与后端 deriveMaintainerVerdict 同一口径。
 * 渲染与复制报告共用本函数，避免阈值在多处复制后漂移。
 */

export function ListFooter({
  shown,
  total,
  countLabel = "已显示",
  hasNextPage,
  fetchingNextPage,
  loadError,
  onLoadMore,
}: {
  shown: number;
  total: number;
  countLabel?: string;
  hasNextPage: boolean;
  fetchingNextPage: boolean;
  loadError?: unknown;
  onLoadMore: () => void;
}) {
  return (
    <div className="list-footer">
      <span className="muted">
        {countLabel} {shown} / 共 {total} 条
      </span>
      {loadError != null && hasNextPage ? (
        <button className="quiet-button quiet-button--danger" type="button" onClick={onLoadMore} aria-label="加载失败，点击重试">
          <RotateCcw size={14} aria-hidden="true" />
          <span>加载失败，重试</span>
        </button>
      ) : hasNextPage ? (
        <button
          className="quiet-button"
          type="button"
          disabled={fetchingNextPage}
          aria-busy={fetchingNextPage}
          onClick={onLoadMore}
        >
          {fetchingNextPage ? "加载中…" : "加载更多"}
        </button>
      ) : total > 0 && shown >= total ? (
        // 已加载到最后一页时给出明确终点，避免用户误以为还有更多。
        <span className="muted list-footer__end">
          已全部加载
          <button
            className="quiet-button quiet-button--compact"
            type="button"
            onClick={() => {
              // 桌面端页面滚动发生在 .app-main（.app-shell overflow: hidden 锁死文档滚动），
              // window.scrollTo 无效；移动端抽屉形态下滚动容器是 body（见 globals.css 媒体查询）。
              // 按实际滚动位置选择目标容器，两端都生效。
              const scroller = document.querySelector<HTMLElement>(".app-main");
              const target = scroller && scroller.scrollTop > 0 ? scroller : window;
              target.scrollTo({ top: 0, behavior: "smooth" });
            }}
          >
            回到顶部
          </button>
        </span>
      ) : null}
    </div>
  );
}
