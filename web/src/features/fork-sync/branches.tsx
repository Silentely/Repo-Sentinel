import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, History, Plus, Trash2 } from "lucide-react";
import { useState } from "react";

import { QueryGate } from "../../components/query-gate";
import { ApiError } from "../../lib/api/errors";
import { forkQueryKey, getMappingHistory, getMappings, saveMappings, type BranchMapping, type BranchMappingDraft, type ForkRepository, type RunMode, type Strategy } from "./api";
import { dateLabel, Failure, Pagination, PullLink, Status, strategies } from "./display";

export function BranchEditor({ row, onSaved }: { row: ForkRepository; onSaved?: () => void }) {
  const mappings = useQuery({
    queryKey: [...forkQueryKey, "mappings", row.github_repo_id],
    queryFn: ({ signal }) => getMappings(row.github_repo_id, signal),
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
  return (
    <section className="fork-drawer-section fork-stack" aria-label="分支同步配置">
      <div className="fork-section-head">
        <h3>分支同步配置</h3>
        <span className="fork-mono fork-muted">{row.full_name}</span>
      </div>
      <QueryGate query={mappings} isEmpty={false} emptyState={null}>
        {mappings.data && (
          <MappingForm
            key={mappings.data.revision}
            revision={mappings.data.revision}
            refreshing={mappings.isFetching}
            reload={() => void mappings.refetch()}
            row={row}
            initial={mappings.data.mappings ?? []}
            onSaved={onSaved}
          />
        )}
      </QueryGate>
    </section>
  );
}

function MappingForm({ row, initial, revision, refreshing, reload, onSaved }: { row: ForkRepository; initial: BranchMapping[]; revision: string; refreshing: boolean; reload: () => void; onSaved?: () => void }) {
  const client = useQueryClient();
  const [custom, setCustom] = useState(initial.length > 0);
  const [drafts, setDrafts] = useState(() => initial.map((mapping, index) => ({ key: index, mapping } as { key: number; mapping: BranchMappingDraft })));
  const [nextKey, setNextKey] = useState(initial.length);
  const save = useMutation({
    mutationFn: (mappings: BranchMappingDraft[]) => saveMappings(row.github_repo_id, mappings, revision),
    onSuccess: async (data) => {
      client.setQueryData([...forkQueryKey, "mappings", row.github_repo_id], data);
      await client.invalidateQueries({ queryKey: [...forkQueryKey, "repositories"] });
      onSaved?.();
    },
  });
  const conflict = save.error instanceof ApiError && save.error.errorCode === "fork_sync_mapping_conflict";
  const mappings = drafts.map(({ mapping }) => ({
    ...mapping,
    source_branch: mapping.source_branch.trim(),
    target_branch: mapping.target_branch.trim(),
  }));
  const enabledTargets = mappings.filter((mapping) => mapping.enabled && mapping.target_branch).map((mapping) => mapping.target_branch);
  const pairs = mappings.map((mapping) => JSON.stringify([mapping.source_branch, mapping.target_branch]));
  const duplicateTarget = new Set(enabledTargets).size !== enabledTargets.length;
  const duplicatePair = new Set(pairs).size !== pairs.length && mappings.every((mapping) => mapping.source_branch && mapping.target_branch);

  function update(key: number, changes: Partial<BranchMappingDraft>) {
    setDrafts((current) => current.map((draft) => draft.key === key ? { ...draft, mapping: { ...draft.mapping, ...changes } } : draft));
  }

  return (
    <form className="fork-stack" onSubmit={(event) => { event.preventDefault(); save.mutate(custom ? mappings : []); }}>
      <label className="fork-field">
        <span>同步分支模式</span>
        <select value={custom ? "custom" : "default"} onChange={(event) => setCustom(event.target.value === "custom")}>
          <option value="default">默认分支</option>
          <option value="custom">自定义分支映射</option>
        </select>
      </label>

      {!custom && (
        <div className="fork-default-branch-box">
          <span className="fork-muted">当前默认映射</span>
          <span className="fork-mono">{row.parent_default_branch || "—"} → {row.default_branch || "—"}</span>
        </div>
      )}

      {custom && (
        <div className="fork-stack">
          <p className="fork-hint">直接输入上游源分支与 Fork 目标分支名称，支持任意分支名（如 <code>main</code>、<code>release/v2</code>）。</p>
          {drafts.map(({ key, mapping }, index) => (
            <fieldset className="fork-mapping-card" key={key} disabled={save.isPending}>
              <legend>映射 {index + 1}</legend>
              <div className="fork-mapping-card__controls">
                <label className="fork-mapping-toggle">
                  <input type="checkbox" checked={mapping.enabled} onChange={(event) => update(key, { enabled: event.target.checked })} />
                  <span>启用映射</span>
                </label>
                <button
                  type="button"
                  className="quiet-button fork-icon-btn fork-icon-btn--danger"
                  aria-label="删除映射"
                  onClick={() => setDrafts((current) => current.filter((draft) => draft.key !== key))}
                >
                  <Trash2 size={14} aria-hidden="true" />
                  <span>删除</span>
                </button>
              </div>

              <div className="fork-mapping-pair">
                <label className="fork-field">
                  <span>上游源分支</span>
                  <input
                    type="text"
                    className="fork-mono"
                    aria-label="上游源分支"
                    placeholder={row.parent_default_branch || "例如 main"}
                    value={mapping.source_branch}
                    onChange={(event) => update(key, { source_branch: event.target.value })}
                  />
                </label>
                <span className="fork-mapping-arrow" aria-hidden="true"><ArrowRight size={16} /></span>
                <label className="fork-field">
                  <span>Fork 目标分支</span>
                  <input
                    type="text"
                    className="fork-mono"
                    aria-label="Fork 目标分支"
                    placeholder={row.default_branch || "例如 main"}
                    value={mapping.target_branch}
                    onChange={(event) => update(key, { target_branch: event.target.value })}
                  />
                </label>
              </div>

              <label className="fork-field">
                <span>策略覆盖</span>
                <select value={mapping.strategy ?? ""} onChange={(event) => update(key, { strategy: (event.target.value || undefined) as Strategy | undefined })}>
                  <option value="">沿用仓库策略</option>
                  {Object.entries(strategies).filter(([value]) => value !== "disabled").map(([value, label]) => (
                    <option key={value} value={value}>{label}</option>
                  ))}
                </select>
              </label>
            </fieldset>
          ))}
        </div>
      )}

      {duplicateTarget && custom && <p role="alert" className="fork-error-text">同一目标分支只能启用一条映射。</p>}
      {duplicatePair && custom && !duplicateTarget && <p role="alert" className="fork-error-text">源分支和目标分支相同的映射只能保留一条。</p>}
      {save.error && <Failure error={save.error} />}
      {conflict && <button type="button" className="quiet-button" onClick={reload}>刷新映射并重新编辑</button>}

      <div className="fork-toolbar fork-drawer-actions">
        {custom && (
          <button
            type="button"
            className="secondary-button"
            disabled={save.isPending}
            onClick={() => {
              setDrafts([...drafts, { key: nextKey, mapping: { source_branch: "", target_branch: "", enabled: true } }]);
              setNextKey(nextKey + 1);
            }}
          >
            <Plus size={15} aria-hidden="true" /> 添加映射
          </button>
        )}
        <button
          type="submit"
          className="primary-button"
          disabled={save.isPending || refreshing || conflict || (custom && (!mappings.length || duplicateTarget || duplicatePair || mappings.some((mapping) => !mapping.source_branch || !mapping.target_branch)))}
        >
          {save.isPending ? "正在保存…" : "保存分支配置"}
        </button>
      </div>
    </form>
  );
}

export function BranchSummary({ row, expanded, onToggle }: {
  row: ForkRepository;
  expanded: boolean;
  onToggle: (mappingID?: string) => void;
}) {
  return (
    <div className="fork-branch-summary">
      {row.mappings?.length ? (
        <div className="fork-branch-triggers">
          {row.mappings.map((mapping) => (
            <button
              key={mapping.id}
              type="button"
              className="fork-branch-trigger fork-mono"
              aria-expanded={expanded}
              onClick={() => onToggle(mapping.id)}
            >
              <span className="fork-branch-caret" data-open={expanded ? "true" : undefined} aria-hidden="true">▸</span>
              <span>{mapping.source_branch} → {mapping.target_branch}</span>
              {mapping.last_result?.status && (
                <span className="fork-branch-dot" data-tone={mapping.last_result.status === "failed" ? "danger" : mapping.last_result.status === "synced" ? "success" : "info"} aria-hidden="true" />
              )}
            </button>
          ))}
        </div>
      ) : (
        <div className="fork-default-branch-row">
          <small className="fork-mono">默认 · {row.parent_default_branch || "—"} → {row.default_branch || "—"}</small>
          <button
            type="button"
            className="quiet-button fork-mini-btn"
            aria-expanded={expanded}
            onClick={() => onToggle("default")}
          >
            <History size={12} aria-hidden="true" /> 默认分支历史
          </button>
        </div>
      )}
    </div>
  );
}

export function ExpandedBranchPanel({ row, busy, blocked, action, showRun, initialHistory }: {
  row: ForkRepository;
  busy: boolean;
  blocked: boolean;
  action: (mode: RunMode, ids: number[], mappingID?: string) => void;
  showRun: (id: string) => void;
  initialHistory?: string;
}) {
  const [history, setHistory] = useState<string | undefined>(initialHistory);
  const id = row.github_repo_id;

  if (!row.mappings?.length) {
    return (
      <div className="fork-expand-panel" aria-label={`${row.full_name} 默认分支历史`}>
        <div className="fork-expand-panel__head">
          <span className="fork-mono">默认分支历史 · {row.parent_default_branch || "—"} → {row.default_branch || "—"}</span>
        </div>
        <MappingHistory id={id} mappingID="default" showRun={showRun} />
      </div>
    );
  }

  return (
    <div className="fork-expand-panel" aria-label={`${row.full_name} 分支映射详情`}>
      {row.mappings.map((mapping) => (
        <div key={mapping.id} className="fork-expand-item">
          <div className="fork-expand-item__main">
            <span className="fork-mono fork-expand-item__name">{mapping.source_branch} → {mapping.target_branch}</span>
            <Status value={mapping.enabled ? mapping.last_result?.status ?? "unchecked" : "user_disabled"} />
            <small className="fork-muted">{strategies[mapping.strategy ?? row.strategy]}{mapping.strategy ? " · 策略覆盖" : ""}</small>
            {mapping.last_result && <small className="fork-mono fork-muted">↑ {mapping.last_result.ahead ?? 0} · ↓ {mapping.last_result.behind ?? 0}</small>}
            <small className="fork-muted">最近同步 {dateLabel(mapping.last_synced_at)}</small>
            {mapping.open_pr && (
              <>
                {mapping.last_result?.status !== "pending_pr" && <Status value="pending_pr" />}
                <PullLink url={mapping.open_pr.url} number={mapping.open_pr.number} />
              </>
            )}
            {mapping.last_result?.error_code && (
              <small className="fork-error-inline">{mapping.last_result.error_message || mapping.last_result.error_code}</small>
            )}
          </div>
          <div className="fork-expand-item__actions">
            <button type="button" className="secondary-button fork-mini-btn" disabled={busy || blocked || !mapping.enabled} onClick={() => action("check", [id], mapping.id)}>检查映射</button>
            <button type="button" className="secondary-button fork-mini-btn" disabled={busy || blocked || !mapping.enabled} onClick={() => action("dry_run", [id], mapping.id)}>预演映射</button>
            <button type="button" className="secondary-button fork-mini-btn" disabled={busy || blocked || !mapping.enabled} onClick={() => action("sync", [id], mapping.id)}>同步映射</button>
            <button type="button" className="quiet-button fork-mini-btn" aria-expanded={history === mapping.id} onClick={() => setHistory(history === mapping.id ? undefined : mapping.id)}>映射历史</button>
          </div>
          {history === mapping.id && (
            <div className="fork-expand-item__history">
              <MappingHistory id={id} mappingID={mapping.id} showRun={showRun} />
            </div>
          )}
        </div>
      ))}
    </div>
  );
}

function MappingHistory({ id, mappingID, showRun }: { id: number; mappingID: string; showRun: (id: string) => void }) {
  const [page, setPage] = useState(1);
  const history = useQuery({
    queryKey: [...forkQueryKey, "mapping-history", id, mappingID, page],
    queryFn: ({ signal }) => getMappingHistory(id, mappingID, page, signal),
  });
  const rows = history.data?.items ?? [];
  return (
    <div className="fork-history-popover">
      <QueryGate query={history} isEmpty={!rows.length} emptyState={<small className="fork-muted">暂无运行记录</small>}>
        <ol className="fork-attempts">
          {rows.map((item) => (
            <li key={item.id}>
              <Status value={item.status} />
              <small className="fork-mono">{dateLabel(item.finished_at || item.started_at)}</small>
              <PullLink url={item.pr_url} number={item.pr_number} />
              {(item.error_message || item.error_code) && <small className="fork-error-inline">{item.error_message || item.error_code}</small>}
              {item.run_id && <button type="button" className="quiet-button fork-mini-btn" onClick={() => showRun(item.run_id!)}>查看运行</button>}
            </li>
          ))}
        </ol>
        {history.data && history.data.total > history.data.page_size && <Pagination page={page} total={history.data.total} size={history.data.page_size} setPage={setPage} />}
      </QueryGate>
    </div>
  );
}
