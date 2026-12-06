import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Info, LayoutGrid, List, PauseCircle, Play, PlayCircle, Power, RefreshCw, ScanSearch, SlidersHorizontal, X } from "lucide-react";
import { Fragment, useDeferredValue, useState, type FormEvent } from "react";

import { EmptyState } from "../../components/empty-state";
import { QueryGate } from "../../components/query-gate";
import { useModalLayer } from "../../lib/use-modal-layer";
import { forkQueryKey, getAccountRepositories, getForkInstallations, getRepositories, restoreRepositories, savePolicy, setRepositoriesDisabled, type ForkRepository, type RunMode, type Strategy } from "./api";
import { BranchEditor, BranchSummary, ExpandedBranchPanel } from "./branches";
import { dateLabel, Failure, Pagination, PullLink, Status, strategies } from "./display";

const filters = [
  ["enabled", "已启用（默认）"],
  ["", "全部仓库（含已停用）"],
  ["user_disabled", "已停用"],
  ["already_current", "已是最新"],
  ["synced", "已同步"],
  ["behind", "落后"],
  ["ahead", "含独立提交"],
  ["diverged", "已分歧"],
  ["sync_failed", "同步失败"],
  ["upstream_unavailable", "上游不可访问"],
  ["pending_pr", "待审核 PR"],
  ["permission_denied", "权限不足"],
] as const;

type EditingState = { ids: number[]; strategy: Strategy; period?: number; row?: ForkRepository };

const VIEW_STORAGE_KEY = "reposentinel-fork-view";

function loadViewMode(): "list" | "cards" {
  try {
    return localStorage.getItem(VIEW_STORAGE_KEY) === "cards" ? "cards" : "list";
  } catch {
    return "list";
  }
}

export function Repositories({
  action,
  busy,
  showRun,
  status: controlledStatus,
  setStatus: setControlledStatus,
}: {
  action: (mode: RunMode, ids: number[], mappingID?: string) => void;
  busy: boolean;
  showRun: (id: string) => void;
  status?: string;
  setStatus?: (next: string) => void;
}) {
  const client = useQueryClient();
  const [search, setSearch] = useState("");
  const query = useDeferredValue(search);
  const [localStatus, setLocalStatus] = useState("enabled");
  const status = controlledStatus ?? localStatus;
  const setStatus = setControlledStatus ?? setLocalStatus;
  const [sort, setSort] = useState("name");
  const [account, setAccount] = useState("");
  const [page, setPage] = useState(1);
  const [selected, setSelected] = useState<number[]>([]);
  const [viewMode, setViewModeState] = useState<"list" | "cards">(loadViewMode);
  const [expanded, setExpanded] = useState<Record<number, boolean>>({});
  const [editing, setEditing] = useState<EditingState>();

  function setViewMode(next: "list" | "cards") {
    setViewModeState(next);
    try {
      localStorage.setItem(VIEW_STORAGE_KEY, next);
    } catch {
      // ignore storage errors in restricted environments
    }
  }

  const hasActiveFilters = Boolean(search || account || status !== "enabled" || sort !== "name");

  function resetFilters() {
    setSearch("");
    setAccount("");
    setStatus("enabled");
    setSort("name");
    setSelected([]);
    setPage(1);
  }
  const installations = useQuery({ queryKey: [...forkQueryKey, "installations"], queryFn: ({ signal }) => getForkInstallations(signal) });
  const repos = useQuery({
    queryKey: [...forkQueryKey, "repositories", page, query, status, sort],
    queryFn: ({ signal }) => getRepositories(page, query, status, sort, signal),
    enabled: !account,
  });
  const accountRepos = useQuery({
    queryKey: [...forkQueryKey, "repositories", "installation", account, query, status, sort],
    queryFn: ({ signal }) => getAccountRepositories(Number(account), query, status, sort, signal),
    enabled: Boolean(account),
  });
  const policy = useMutation({
    mutationFn: ({ ids, strategy, period }: EditingState) => savePolicy(ids, strategy, period),
    onSuccess: () => {
      setEditing(undefined);
      return client.invalidateQueries({ queryKey: [...forkQueryKey, "repositories"] });
    },
  });
  const toggleDisabled = useMutation({
    mutationFn: ({ ids, disabled }: { ids: number[]; disabled: boolean }) => disabled ? setRepositoriesDisabled(ids) : restoreRepositories(ids),
    onMutate: ({ ids, disabled }) => {
      if (disabled) setEditing((current) => current?.ids.some((id) => ids.includes(id)) ? undefined : current);
    },
    onSuccess: () => { setSelected([]); setPage(1); return client.invalidateQueries({ queryKey: forkQueryKey }); },
  });

  const disablingIDs = toggleDisabled.isPending && toggleDisabled.variables.disabled ? toggleDisabled.variables.ids : [];
  const canOperate = (row: ForkRepository) => canSelect(row) && !disablingIDs.includes(row.github_repo_id);
  const rows = account ? (accountRepos.data ?? []).slice((page - 1) * 20, page * 20) : repos.data?.items ?? [];
  const repositoryQuery = account ? accountRepos : repos;
  const liveEditingRow = editing?.row && !repositoryQuery.isError
    ? rows.find((row) => row.github_repo_id === editing.row?.github_repo_id && canOperate(row))
    : undefined;
  const drawerOpen = Boolean(editing && (!editing.row || liveEditingRow));
  const total = account ? accountRepos.data?.length ?? 0 : repos.data?.total ?? 0;
  const pageSize = account ? 20 : repos.data?.page_size ?? 20;
  const owners = new Map(installations.data?.items.map((entry) => [entry.installation_id, entry]));
  const disabledOrgs = (installations.data?.items ?? []).filter((entry) => entry.account_type === "Organization" && !entry.fork_sync_enabled);
  const eligible = rows.map((row) => row.github_repo_id);
  const runnable = rows.filter((row) => canOperate(row) && selected.includes(row.github_repo_id)).map((row) => row.github_repo_id);
  const paused = rows.filter((row) => row.user_disabled && selected.includes(row.github_repo_id)).map((row) => row.github_repo_id);
  const enabled = selected.filter((id) => !paused.includes(id));
  const selectedOnPage = eligible.filter((id) => selected.includes(id));
  const pageSelected = eligible.length > 0 && selectedOnPage.length === eligible.length;

  function toggle(id: number) {
    setSelected((ids) => ids.includes(id) ? ids.filter((item) => item !== id) : [...ids, id]);
  }

  function togglePage() {
    setSelected((ids) => pageSelected
      ? ids.filter((id) => !eligible.includes(id))
      : [...ids, ...eligible.filter((id) => !ids.includes(id))]);
  }

  function changeFilter(setter: (value: string) => void, value: string) {
    setter(value);
    setSelected([]);
    setPage(1);
  }

  function edit(ids: number[], strategy: Strategy, period?: number, row?: ForkRepository) {
    policy.reset();
    setEditing({ ids, strategy, period, row });
  }

  function submitPolicy(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!editing) return;
    const form = new FormData(event.currentTarget);
    const period = String(form.get("period") ?? "");
    policy.mutate({ ids: editing.ids, strategy: String(form.get("strategy")) as Strategy, period: period ? Number(period) : undefined });
  }

  return (
    <section aria-label="Fork 仓库" className="fork-stack">
      <div className="fork-toolbar fork-filter-bar">
        <input type="search" className="search-input" aria-label="搜索仓库或上游" placeholder="搜索仓库或上游…" value={search} onChange={(event) => changeFilter(setSearch, event.target.value)} />
        <select aria-label="所属账户" value={account} onChange={(event) => changeFilter(setAccount, event.target.value)} disabled={installations.isLoading || installations.isError}>
          <option value="">全部账户与组织</option>
          {installations.data?.items.map((entry) => (
            <option key={entry.installation_id} value={entry.installation_id}>
              {entry.account_login} · {entry.account_type === "Organization" ? "组织" : "个人"}{!entry.fork_sync_enabled ? "（未启用同步）" : ""}
            </option>
          ))}
        </select>
        <select aria-label="同步状态" value={status} onChange={(event) => changeFilter(setStatus, event.target.value)}>
          {filters.map(([key, label]) => <option key={key} value={key}>{label}</option>)}
        </select>
        <select aria-label="仓库排序" value={sort} onChange={(event) => changeFilter(setSort, event.target.value)}>
          <option value="name">按仓库名称</option>
          <option value="behind">按落后提交数</option>
          <option value="last_checked_at">按最近检查</option>
        </select>
        {hasActiveFilters && (
          <button type="button" className="quiet-button fork-mini-btn" onClick={resetFilters}>重置筛选</button>
        )}
        <div className="fork-view-switch" role="group" aria-label="视图切换">
          <button type="button" aria-pressed={viewMode === "list"} onClick={() => setViewMode("list")}><List size={14} aria-hidden="true" /> 列表</button>
          <button type="button" aria-pressed={viewMode === "cards"} onClick={() => setViewMode("cards")}><LayoutGrid size={14} aria-hidden="true" /> 卡片</button>
        </div>
      </div>
      {installations.error && <Failure error={installations.error} />}

      {disabledOrgs.length > 0 && (
        <div className="fork-org-notice" role="status">
          <Info size={16} aria-hidden="true" />
          <span>
            组织安装（{disabledOrgs.map((org) => org.account_login).join("、")}）默认未开启上游同步。如需同步组织下的 Fork 仓库，请先前往{" "}
            <Link to="/github">GitHub 配置</Link> 开启对应组织的「上游同步」开关，再点击「检查全部」发现仓库。
          </span>
        </div>
      )}

      {selected.length > 0 && (
        <div className="fork-toolbar fork-selected" aria-live="polite">
          <strong className="fork-selected__count">已选 {selected.length} 个仓库</strong>
          <div className="fork-selected__actions">
            <button type="button" className="secondary-button" disabled={busy || !runnable.length} onClick={() => action("check", runnable)}>检查所选</button>
            <button type="button" className="secondary-button" disabled={busy || !runnable.length} onClick={() => action("dry_run", runnable)}>预演所选</button>
            <button type="button" className="primary-button" disabled={busy || !runnable.length} onClick={() => action("sync", runnable)}>同步所选</button>
            <button type="button" className="secondary-button" disabled={!runnable.length} onClick={() => edit(runnable, "monitor")}>批量修改策略</button>
            {paused.length > 0 && <button type="button" className="secondary-button" disabled={toggleDisabled.isPending} onClick={() => toggleDisabled.mutate({ ids: paused, disabled: false })}>批量恢复</button>}
            {enabled.length > 0 && <button type="button" className="quiet-button fork-icon-btn--danger" disabled={toggleDisabled.isPending} onClick={() => toggleDisabled.mutate({ ids: enabled, disabled: true })}>批量停用</button>}
            <button type="button" className="quiet-button" onClick={() => setSelected([])}>清除选择</button>
          </div>
        </div>
      )}

      {toggleDisabled.error && <Failure error={toggleDisabled.error} />}

      <QueryGate
        query={repositoryQuery}
        isEmpty={!rows.length}
        emptyState={
          <EmptyState
            title="没有匹配的 Fork"
            description={query || status !== "enabled" || account ? "可调整或清除筛选条件重新搜索。" : "当前没有已启用的 Fork 仓库；可切换状态筛选查看已停用仓库，或点击「检查全部」发现已授权的 Fork。"}
            illustration="tree"
          />
        }
      >
        {viewMode === "cards" ? (
          <div className="fork-card-grid" aria-label="Fork 仓库卡片列表">
            {rows.map((row) => {
              const isExpanded = Boolean(expanded[row.github_repo_id]);
              return (
                <article key={row.github_repo_id} className="fork-repo-card" data-disabled={row.user_disabled ? "true" : undefined}>
                  <header className="fork-repo-card__head">
                    <div className="fork-repo-card__title">
                      <input type="checkbox" aria-label={`选择 ${row.full_name}`} checked={selected.includes(row.github_repo_id)} onChange={() => toggle(row.github_repo_id)} />
                      <div>
                        <div className="fork-repo-name">
                          <RepoLink fullName={row.full_name} />
                          {row.visibility && <span className="fork-vis-badge">{row.visibility === "private" ? "私有" : row.visibility === "public" ? "公开" : row.visibility}</span>}
                        </div>
                        <small className="fork-mono fork-muted">
                          上游 {row.parent_full_name ? <RepoLink fullName={row.parent_full_name} subtle /> : "—"}{row.parent_default_branch ? ` · ${row.parent_default_branch}` : ""}
                        </small>
                      </div>
                    </div>
                    <button
                      type="button"
                      className={`fork-power-btn ${row.user_disabled ? "is-off" : "is-on"}`}
                      title={row.user_disabled ? "恢复同步" : "停用仓库"}
                      aria-label={row.user_disabled ? `恢复 ${row.full_name}` : `停用 ${row.full_name}`}
                      disabled={toggleDisabled.isPending}
                      onClick={() => toggleDisabled.mutate({ ids: [row.github_repo_id], disabled: !row.user_disabled })}
                    >
                      <Power size={14} aria-hidden="true" />
                    </button>
                  </header>

                  <div className="fork-repo-card__badges">
                    <Status value={row.status} />
                    {row.has_pending_pr && row.status !== "pending_pr" && <Status value="pending_pr" />}
                    <span className="fork-vis-badge">{strategies[row.strategy] || "—"}</span>
                    <span className="fork-diff-pill fork-mono" data-ahead={row.ahead > 0 ? "true" : undefined}>↑ {row.ahead ?? 0}</span>
                    <span className="fork-diff-pill fork-mono" data-behind={row.behind > 0 ? "true" : undefined}>↓ {row.behind ?? 0}</span>
                    <PullLink url={row.pr_url} />
                  </div>

                  <PermissionNote row={row} />
                  <BranchSummary
                    row={row}
                    expanded={isExpanded}
                    onToggle={() => setExpanded((current) => ({ ...current, [row.github_repo_id]: !current[row.github_repo_id] }))}
                  />
                  {isExpanded && (
                    <ExpandedBranchPanel
                      row={row}
                      busy={busy}
                      blocked={!canOperate(row)}
                      action={action}
                      showRun={showRun}
                    />
                  )}

                  <footer className="fork-repo-card__foot">
                    <span className="fork-mono fork-muted">{dateLabel(row.last_checked_at)}</span>
                    <div className="fork-repo-card__actions">
                      {row.user_disabled ? (
                        <button type="button" className="secondary-button fork-mini-btn" disabled={toggleDisabled.isPending} onClick={() => toggleDisabled.mutate({ ids: [row.github_repo_id], disabled: false })}>
                          <PlayCircle size={13} aria-hidden="true" /> 恢复
                        </button>
                      ) : (
                        <>
                          <button type="button" className="quiet-button fork-mini-btn" title="检查" disabled={busy || !canOperate(row)} onClick={() => action("check", [row.github_repo_id])}><ScanSearch size={13} aria-hidden="true" /> 检查</button>
                          <button type="button" className="quiet-button fork-mini-btn" title="预演" disabled={busy || !canOperate(row)} onClick={() => action("dry_run", [row.github_repo_id])}><Play size={13} aria-hidden="true" /> 预演</button>
                          <button type="button" className="quiet-button fork-mini-btn fork-action-btn--policy" title="同步" disabled={busy || !canOperate(row) || row.strategy === "disabled"} onClick={() => action("sync", [row.github_repo_id])}><RefreshCw size={13} aria-hidden="true" /> 同步</button>
                          <button type="button" className="quiet-button fork-mini-btn" title="策略" disabled={!canOperate(row)} onClick={() => edit([row.github_repo_id], row.strategy, row.period_minutes, row)}><SlidersHorizontal size={13} aria-hidden="true" /> 策略</button>
                        </>
                      )}
                    </div>
                  </footer>
                </article>
              );
            })}
          </div>
        ) : (
        <div className="fork-table-scroll" tabIndex={0} aria-label="Fork 仓库明细">
          <table className="fork-table fork-repo-table">
            <thead>
              <tr>
                <th scope="col" className="fork-col-check"><input type="checkbox" aria-label="选择此页仓库" disabled={!eligible.length} checked={pageSelected} onChange={togglePage} /></th>
                <th scope="col">仓库 / 上游</th>
                <th scope="col">所属账户</th>
                <th scope="col">提交差异</th>
                <th scope="col">策略 / 状态</th>
                <th scope="col">最近检查 / 同步</th>
                <th scope="col" className="fork-col-actions">操作</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => {
                const isExpanded = Boolean(expanded[row.github_repo_id]);
                return (
                  <Fragment key={row.github_repo_id}>
                    <tr data-disabled={row.user_disabled ? "true" : undefined} data-expanded={isExpanded ? "true" : undefined}>
                      <td className="fork-cell-select">
                        <input type="checkbox" aria-label={`选择 ${row.full_name}`} checked={selected.includes(row.github_repo_id)} onChange={() => toggle(row.github_repo_id)} />
                      </td>
                      <th scope="row" className="fork-cell-repo">
                        <div className="fork-repo-name">
                          <RepoLink fullName={row.full_name} />
                          {row.visibility && <span className="fork-vis-badge">{row.visibility === "private" ? "私有" : row.visibility === "public" ? "公开" : row.visibility}</span>}
                        </div>
                        <small className="fork-mono">
                          上游 {row.parent_full_name ? <RepoLink fullName={row.parent_full_name} subtle /> : "—"}{row.parent_default_branch ? ` · ${row.parent_default_branch}` : ""}
                        </small>
                        {row.authorized && (
                          <small className="fork-perm-line">
                            Contents {permissionLevel(row.contents_read, row.contents_write)} · PR {permissionLevel(row.pull_requests_read, row.pull_requests_write)} · Workflows {permissionLevel(row.workflows_read, row.workflows_write)}
                          </small>
                        )}
                      </th>
                      <td className="fork-cell-account" data-label="所属账户">
                        <span>{owners.get(row.installation_id)?.account_login ?? row.full_name.split("/")[0]}</span>
                        {owners.has(row.installation_id) && <small>{owners.get(row.installation_id)?.account_type === "Organization" ? "组织" : "个人"}</small>}
                      </td>
                      <td className="fork-mono fork-cell-diff" data-label="提交差异">
                        <div className="fork-diff-badges">
                          <span className="fork-diff-pill" data-ahead={row.ahead > 0 ? "true" : undefined} title="领先上游">↑ {row.ahead ?? 0}</span>
                          <span className="fork-diff-pill" data-behind={row.behind > 0 ? "true" : undefined} title="落后上游">↓ {row.behind ?? 0}</span>
                        </div>
                      </td>
                      <td data-label="策略 / 状态" className="fork-cell-status">
                        <div className="fork-status-line">
                          <Status value={row.status} />
                          {row.has_pending_pr && row.status !== "pending_pr" && <Status value="pending_pr" />}
                          <span className="fork-strategy-tag">{strategies[row.strategy] || "—"}</span>
                          <PullLink url={row.pr_url} />
                        </div>
                        <PermissionNote row={row} />
                        <BranchSummary
                          row={row}
                          expanded={isExpanded}
                          onToggle={() => setExpanded((current) => ({ ...current, [row.github_repo_id]: !current[row.github_repo_id] }))}
                        />
                      </td>
                      <td className="fork-mono fork-cell-time" data-label="最近检查 / 同步">
                        <span>{dateLabel(row.last_checked_at)}</span>
                        <small>{dateLabel(row.last_synced_at)}</small>
                      </td>
                      <td className="fork-cell-actions">
                        <div className="fork-row-actions">
                          {row.user_disabled ? (
                            <button
                              type="button"
                              className="secondary-button fork-action-btn"
                              disabled={toggleDisabled.isPending}
                              onClick={() => toggleDisabled.mutate({ ids: [row.github_repo_id], disabled: false })}
                            >
                              <PlayCircle size={14} aria-hidden="true" /> 恢复
                            </button>
                          ) : (
                            <>
                              <div className="fork-action-group fork-segmented-group">
                                <button type="button" className="fork-seg-btn" disabled={busy || !canOperate(row)} onClick={() => action("check", [row.github_repo_id])}>
                                  <ScanSearch size={13} aria-hidden="true" /> 检查
                                </button>
                                <button type="button" className="fork-seg-btn" disabled={busy || !canOperate(row)} onClick={() => action("dry_run", [row.github_repo_id])}>
                                  <Play size={13} aria-hidden="true" /> 预演
                                </button>
                                <button type="button" className="fork-seg-btn fork-seg-btn--sync" disabled={busy || !canOperate(row) || row.strategy === "disabled"} onClick={() => action("sync", [row.github_repo_id])}>
                                  <RefreshCw size={13} aria-hidden="true" /> 同步
                                </button>
                              </div>
                              <div className="fork-action-group fork-action-group--secondary">
                                <button type="button" className="quiet-button fork-action-btn fork-action-btn--policy" disabled={!canOperate(row)} onClick={() => edit([row.github_repo_id], row.strategy, row.period_minutes, row)}>
                                  <SlidersHorizontal size={13} aria-hidden="true" /> 策略
                                </button>
                                <button
                                  type="button"
                                  className="quiet-button fork-action-btn fork-icon-btn--danger"
                                  disabled={toggleDisabled.isPending}
                                  onClick={() => toggleDisabled.mutate({ ids: [row.github_repo_id], disabled: true })}
                                >
                                  <PauseCircle size={13} aria-hidden="true" /> 停用
                                </button>
                              </div>
                            </>
                          )}
                        </div>
                      </td>
                    </tr>
                    {isExpanded && (
                      <tr className="fork-expand-row">
                        <td colSpan={7}>
                          <ExpandedBranchPanel
                            row={row}
                            busy={busy}
                            blocked={!canOperate(row)}
                            action={action}
                            showRun={showRun}
                          />
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </tbody>
          </table>
        </div>
        )}
      </QueryGate>
      {total > pageSize && <Pagination page={page} total={total} size={pageSize} setPage={(next) => { setSelected([]); setPage(next); }} />}

      <PolicyDrawer
        open={drawerOpen}
        editing={editing}
        liveEditingRow={liveEditingRow}
        pending={policy.isPending}
        error={policy.error}
        onClose={() => setEditing(undefined)}
        onSubmit={submitPolicy}
      />
    </section>
  );
}

function PolicyDrawer({
  open,
  editing,
  liveEditingRow,
  pending,
  error,
  onClose,
  onSubmit,
}: {
  open: boolean;
  editing?: EditingState;
  liveEditingRow?: ForkRepository;
  pending: boolean;
  error: unknown;
  onClose: () => void;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
}) {
  const panelRef = useModalLayer<HTMLDivElement>({ open, onClose });

  if (!open || !editing) {
    return null;
  }

  const title = liveEditingRow ? `仓库策略 · ${liveEditingRow.full_name}` : `批量修改 ${editing.ids.length} 个仓库的策略`;

  return (
    <div className="fork-drawer-overlay" onClick={onClose} role="presentation">
      <div
        ref={panelRef}
        className="fork-drawer"
        role="dialog"
        aria-modal="true"
        aria-label={title}
        tabIndex={-1}
        onClick={(event) => event.stopPropagation()}
      >
        <div className="fork-drawer__header">
          <div>
            <span className="fork-eyebrow">POLICY & BRANCH MAPPING</span>
            <h2>{liveEditingRow ? "策略与分支同步配置" : `修改 ${editing.ids.length} 个仓库的策略`}</h2>
            {liveEditingRow && (
              <p className="fork-mono fork-muted">
                {liveEditingRow.full_name}
                {liveEditingRow.parent_full_name ? ` ← ${liveEditingRow.parent_full_name}` : ""}
              </p>
            )}
          </div>
          <button type="button" className="quiet-button quiet-button--icon" aria-label="关闭策略面板" onClick={onClose}>
            <X size={18} aria-hidden="true" />
          </button>
        </div>

        <div className="fork-drawer__body fork-stack" key={editing.ids.join(",")}>
          <form className="fork-drawer-section fork-stack" onSubmit={onSubmit}>
            <div className="fork-section-head">
              <h3>同步策略</h3>
            </div>
            <div className="fork-policy-grid">
              <label className="fork-field">
                <span>同步策略</span>
                <select name="strategy" defaultValue={editing.strategy}>
                  {Object.entries(strategies).map(([value, label]) => <option value={value} key={value}>{label}</option>)}
                </select>
              </label>
              <label className="fork-field">
                <span>同步周期（分钟）</span>
                <input name="period" type="number" min="5" max="10080" placeholder="沿用全局周期" defaultValue={editing.period} />
              </label>
            </div>
            {error ? <Failure error={error} /> : null}
            <div className="fork-toolbar fork-drawer-actions">
              <button type="button" className="quiet-button" disabled={pending} onClick={onClose}>取消编辑</button>
              <button type="submit" className="primary-button" disabled={pending}>{pending ? "正在保存…" : "保存策略"}</button>
            </div>
          </form>

          {liveEditingRow && <BranchEditor row={liveEditingRow} onSaved={onClose} />}
        </div>
      </div>
    </div>
  );
}

function RepoLink({ fullName, subtle = false }: { fullName: string; subtle?: boolean }) {
  if (!/^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/.test(fullName)) {
    return subtle ? <span>{fullName}</span> : <strong>{fullName}</strong>;
  }
  return (
    <a
      className={subtle ? "fork-upstream-link" : "fork-repo-link"}
      href={`https://github.com/${fullName}`}
      target="_blank"
      rel="noreferrer"
    >
      {fullName}
    </a>
  );
}

function permissionLevel(read: boolean, write: boolean) {
  return write ? "读写" : read ? "只读" : "未确认";
}

function canSelect(row: ForkRepository) {
  return row.authorized && !row.archived && !row.disabled && !row.user_disabled;
}

function PermissionNote({ row }: { row: ForkRepository }) {
  if (row.error_code?.includes("write_required") || row.error_code?.includes("permission_denied")) {
    return <small className="fork-error-text">{row.error_message || "GitHub App 写权限不足，已降级为只读。"} <Link to="/github">查看权限</Link></small>;
  }
  if (!row.authorized) return <small className="fork-error-text">GitHub App 已失去访问权限</small>;
  if (row.archived || row.disabled) return <small>{row.archived ? "仓库已归档" : "GitHub 已停用仓库"}</small>;
  if (row.contents_permission && row.contents_permission !== "write") return <small>Contents 只读</small>;
  if (row.pull_requests_permission && row.pull_requests_permission !== "write") return <small>Pull requests 只读</small>;
  return row.error_message ? <small className="fork-error-text">{row.error_message}</small> : null;
}
