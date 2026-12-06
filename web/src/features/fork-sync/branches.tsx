import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useDeferredValue, useState } from "react";

import { QueryGate } from "../../components/query-gate";
import { ApiError } from "../../lib/api/errors";
import { forkQueryKey, getBranches, getMappingHistory, getMappings, saveMappings, type BranchMapping, type BranchMappingDraft, type ForkRepository, type RunMode, type Strategy } from "./api";
import { dateLabel, Failure, Pagination, PullLink, Status, strategies } from "./display";

export function BranchEditor({ row }: { row: ForkRepository }) {
  const mappings = useQuery({
    queryKey: [...forkQueryKey, "mappings", row.github_repo_id],
    queryFn: ({ signal }) => getMappings(row.github_repo_id, signal),
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
  return (
    <section className="fork-policy fork-stack" aria-label="分支同步配置">
      <strong>分支同步配置 · {row.full_name}</strong>
      <QueryGate query={mappings} isEmpty={false} emptyState={null}>
        {mappings.data && <MappingForm key={mappings.data.revision} revision={mappings.data.revision} refreshing={mappings.isFetching} reload={() => void mappings.refetch()} row={row} initial={mappings.data.mappings ?? []} />}
      </QueryGate>
    </section>
  );
}

function MappingForm({ row, initial, revision, refreshing, reload }: { row: ForkRepository; initial: BranchMapping[]; revision: string; refreshing: boolean; reload: () => void }) {
  const client = useQueryClient();
  const [custom, setCustom] = useState(initial.length > 0);
  const [drafts, setDrafts] = useState(() => initial.map((mapping, index) => ({ key: index, mapping } as { key: number; mapping: BranchMappingDraft })));
  const [nextKey, setNextKey] = useState(initial.length);
  const save = useMutation({
    mutationFn: (mappings: BranchMappingDraft[]) => saveMappings(row.github_repo_id, mappings, revision),
    onSuccess: (data) => {
      client.setQueryData([...forkQueryKey, "mappings", row.github_repo_id], data);
      return client.invalidateQueries({ queryKey: [...forkQueryKey, "repositories"] });
    },
  });
  const conflict = save.error instanceof ApiError && save.error.errorCode === "fork_sync_mapping_conflict";
  const mappings = drafts.map(({ mapping }) => mapping);
  const enabledTargets = mappings.filter((mapping) => mapping.enabled && mapping.target_branch).map((mapping) => mapping.target_branch);
  const pairs = mappings.map((mapping) => JSON.stringify([mapping.source_branch, mapping.target_branch]));
  const duplicateTarget = new Set(enabledTargets).size !== enabledTargets.length;
  const duplicatePair = new Set(pairs).size !== pairs.length && mappings.every((mapping) => mapping.source_branch && mapping.target_branch);

  function update(key: number, changes: Partial<BranchMappingDraft>) {
    setDrafts((current) => current.map((draft) => draft.key === key ? { ...draft, mapping: { ...draft.mapping, ...changes } } : draft));
  }

  return (
    <form className="fork-stack" onSubmit={(event) => { event.preventDefault(); save.mutate(custom ? mappings : []); }}>
      <label>同步分支模式<select value={custom ? "custom" : "default"} onChange={(event) => setCustom(event.target.value === "custom")}>
        <option value="default">默认分支</option>
        <option value="custom">自定义分支</option>
      </select></label>
      {!custom && <span className="fork-mono">{row.parent_default_branch || "—"} → {row.default_branch || "—"}</span>}
      {custom && drafts.map(({ key, mapping }, index) => (
        <fieldset className="fork-mapping-fields" key={key} disabled={save.isPending}>
          <legend>映射 {index + 1}</legend>
          <BranchPicker id={row.github_repo_id} side="source" value={mapping.source_branch} change={(source_branch) => update(key, { source_branch })} />
          <BranchPicker id={row.github_repo_id} side="target" value={mapping.target_branch} change={(target_branch) => update(key, { target_branch })} />
          <label>策略覆盖<select value={mapping.strategy ?? ""} onChange={(event) => update(key, { strategy: (event.target.value || undefined) as Strategy | undefined })}>
            <option value="">沿用仓库策略</option>
            {Object.entries(strategies).filter(([value]) => value !== "disabled").map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select></label>
          <label className="fork-mapping-toggle"><input type="checkbox" checked={mapping.enabled} onChange={(event) => update(key, { enabled: event.target.checked })} /> 启用映射</label>
          <button type="button" className="quiet-button" onClick={() => setDrafts((current) => current.filter((draft) => draft.key !== key))}>删除映射</button>
        </fieldset>
      ))}
      {duplicateTarget && custom && <p role="alert" className="fork-error-text">同一目标分支只能启用一条映射。</p>}
      {duplicatePair && custom && !duplicateTarget && <p role="alert" className="fork-error-text">源分支和目标分支相同的映射只能保留一条。</p>}
      {save.error && <Failure error={save.error} />}
      {conflict && <button type="button" className="quiet-button" onClick={reload}>刷新映射并重新编辑</button>}
      <div className="fork-toolbar">
        {custom && <button type="button" className="quiet-button" disabled={save.isPending} onClick={() => {
          setDrafts([...drafts, { key: nextKey, mapping: { source_branch: "", target_branch: "", enabled: true } }]);
          setNextKey(nextKey + 1);
        }}>添加映射</button>}
        <button type="submit" className="primary-button" disabled={save.isPending || refreshing || conflict || (custom && (!mappings.length || duplicateTarget || duplicatePair || mappings.some((mapping) => !mapping.source_branch || !mapping.target_branch)))}>保存分支配置</button>
      </div>
    </form>
  );
}

function BranchPicker({ id, side, value, change }: { id: number; side: "source" | "target"; value: string; change: (value: string) => void }) {
  const label = side === "source" ? "上游源分支" : "Fork 目标分支";
  const [search, setSearch] = useState("");
  const q = useDeferredValue(search.trim());
  const branches = useInfiniteQuery({
    queryKey: [...forkQueryKey, "branches", id, side, q],
    queryFn: ({ pageParam, signal }) => getBranches(id, side, q, pageParam, signal),
    initialPageParam: 1,
    getNextPageParam: (last) => last.next_page || undefined,
    staleTime: 60_000,
  });
  const options = [...new Set([value, ...(branches.data?.pages.flatMap((page) => page.items) ?? [])])].filter(Boolean);
  return (
    <div className="fork-stack fork-branch-picker">
      <input type="search" aria-label={`搜索${label}`} placeholder={`搜索${label}`} value={search} maxLength={63} onChange={(event) => setSearch(event.target.value)} />
      <label>{label}<select value={value} onChange={(event) => change(event.target.value)}>
        <option value="">选择分支</option>
        {options.map((branch) => <option key={branch} value={branch}>{branch}</option>)}
      </select></label>
      {branches.isFetching && <small role="status">正在加载分支…</small>}
      {branches.error && <><Failure error={branches.error} /><button type="button" className="quiet-button" onClick={() => void branches.refetch()}>重新加载{label}</button></>}
      {branches.hasNextPage && <button type="button" className="quiet-button" disabled={branches.isFetching} onClick={() => void branches.fetchNextPage()}>加载更多{label}</button>}
      {!branches.isFetching && !branches.error && !branches.hasNextPage && !branches.data?.pages.some((page) => page.items.length) && <small>没有匹配的分支</small>}
    </div>
  );
}

export function BranchSummary({ row, busy, blocked, action, showRun }: {
  row: ForkRepository; busy: boolean; blocked: boolean; action: (mode: RunMode, ids: number[], mappingID?: string) => void; showRun: (id: string) => void;
}) {
  const [history, setHistory] = useState<string>();
  const id = row.github_repo_id;
  return (
    <div className="fork-branch-summary">
      {row.mappings?.length ? row.mappings.map((mapping) => (
        <details key={mapping.id}>
          <summary className="fork-mono">{mapping.source_branch} → {mapping.target_branch}</summary>
          <Status value={mapping.enabled ? mapping.last_result?.status ?? "unchecked" : "user_disabled"} />
          <small>{strategies[mapping.strategy ?? row.strategy]}{mapping.strategy ? " · 策略覆盖" : ""}</small>
          {mapping.last_result && <small>↑ {mapping.last_result.ahead ?? 0} · ↓ {mapping.last_result.behind ?? 0}</small>}
          <small>最近同步 {dateLabel(mapping.last_synced_at)}</small>
          {mapping.enabled && mapping.open_pr && <>
            {mapping.last_result?.status !== "pending_pr" && <Status value="pending_pr" />}
            <PullLink url={mapping.open_pr.url} number={mapping.open_pr.number} />
          </>}
          {mapping.last_result?.error_code && <small className="fork-error-text">{mapping.last_result.error_message || mapping.last_result.error_code}</small>}
          <div className="fork-row-actions">
            <button type="button" className="quiet-button" disabled={busy || blocked || !mapping.enabled} onClick={() => action("check", [id], mapping.id)}>检查映射</button>
            <button type="button" className="quiet-button" disabled={busy || blocked || !mapping.enabled} onClick={() => action("dry_run", [id], mapping.id)}>预演映射</button>
            <button type="button" className="quiet-button" disabled={busy || blocked || !mapping.enabled} onClick={() => action("sync", [id], mapping.id)}>同步映射</button>
            <button type="button" className="quiet-button" disabled={blocked} aria-expanded={history === mapping.id} onClick={() => setHistory(history === mapping.id ? undefined : mapping.id)}>映射历史</button>
          </div>
          {!blocked && history === mapping.id && <MappingHistory id={id} mappingID={mapping.id} showRun={showRun} />}
        </details>
      )) : <>
        <small className="fork-mono">默认 · {row.parent_default_branch || "—"} → {row.default_branch || "—"}</small>
        <button type="button" className="quiet-button" disabled={blocked} aria-expanded={history === "default"} onClick={() => setHistory(history ? undefined : "default")}>默认分支历史</button>
        {!blocked && history === "default" && <MappingHistory id={id} mappingID="default" showRun={showRun} />}
      </>}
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
    <QueryGate query={history} isEmpty={!rows.length} emptyState={<small>暂无运行记录</small>}>
      <ol className="fork-attempts">
        {rows.map((item) => <li key={item.id}>
          <Status value={item.status} /> <small>{dateLabel(item.finished_at || item.started_at)}</small>
          <PullLink url={item.pr_url} number={item.pr_number} />
          {(item.error_message || item.error_code) && <small className="fork-error-text">{item.error_message || item.error_code}</small>}
          {item.run_id && <button type="button" className="quiet-button" onClick={() => showRun(item.run_id!)}>查看运行</button>}
        </li>)}
      </ol>
      {history.data && history.data.total > history.data.page_size && <Pagination page={page} total={history.data.total} size={history.data.page_size} setPage={setPage} />}
    </QueryGate>
  );
}
