import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { GitFork, Play, RefreshCw, ScanSearch } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import { ConfirmDialog } from "../../components/confirm-dialog";
import { EmptyState } from "../../components/empty-state";
import { QueryGate } from "../../components/query-gate";
import { forkQueryKey, getOverview, getRun, getRuns, getSettings, runAction, startRun, type ForkRun, type ForkSettings, type RunMode } from "./api";
import { activeStatuses, dateLabel, elapsed, Failure, modes, Pagination, PullLink, Status, strategies } from "./display";
import { Repositories } from "./repositories";
import { Settings } from "./settings";
import "./fork-sync.css";

const views = [["overview", "总览"], ["repositories", "Fork 仓库"], ["history", "运行历史"], ["settings", "设置"]] as const;
type View = typeof views[number][0];

function runSummary(run: ForkRun) {
  const disabled = run.disabled ? ` · 已停用 ${run.disabled}` : "";
  return `成功 ${run.succeeded ?? 0} · 已是最新 ${run.already_current ?? 0} · 待审核 ${run.pending_pr ?? 0} · 跳过 ${run.skipped ?? 0} · 失败 ${run.failed ?? 0} · 取消 ${run.cancelled ?? 0}${disabled}`;
}

export function ForkSyncPage() {
  const client = useQueryClient();
  const [view, setView] = useState<View>("overview");
  const [repoStatusFilter, setRepoStatusFilter] = useState("enabled");
  const [selectedRun, setSelectedRun] = useState<string>();
  const [historyPage, setHistoryPage] = useState(1);
  const [confirmation, setConfirmation] = useState<{ ids?: number[]; mappingID?: string; cancelRun?: string }>();
  const settings = useQuery({
    queryKey: [...forkQueryKey, "settings"],
    queryFn: ({ signal }) => getSettings(signal),
  });
  const recent = useQuery({
    queryKey: [...forkQueryKey, "runs", 1],
    queryFn: ({ signal }) => getRuns(1, signal),
    // The server owns scheduled job and queue state. Discover new runs in other tabs or instances.
    refetchInterval: (query) => query.state.data?.items?.some(isActiveRun) ? 3_000 : 15_000,
  });
  const pending = recent.data?.items?.find(isActiveRun);
  const activeRunID = pending?.id;
  const completed = recent.data?.items?.reduce<ForkRun | undefined>((latest, run) => {
    if (!run.finished_at) return latest;
    return !latest?.finished_at || Date.parse(run.finished_at) > Date.parse(latest.finished_at) ? run : latest;
  }, undefined);
  const completedRun = completed ? `${completed.id}/${completed.finished_at}` : undefined;
  const lastRuns = useRef<{ active?: string; completed?: string } | undefined>(undefined);

  useEffect(() => {
    if (!recent.isSuccess) return;
    const previous = lastRuns.current;
    if (previous && ((previous.active && previous.active !== activeRunID) || previous.completed !== completedRun)) {
      void client.invalidateQueries({ queryKey: [...forkQueryKey, "repositories"] });
      void client.invalidateQueries({ queryKey: [...forkQueryKey, "overview"] });
    }
    lastRuns.current = { active: activeRunID, completed: completedRun };
  }, [activeRunID, completedRun, client, recent.isSuccess]);
  const launch = useMutation({
    mutationFn: ({ mode, ids, mappingID }: { mode: RunMode; ids?: number[]; mappingID?: string }) => startRun(mode, ids, mappingID),
    onSuccess: ({ id }) => showRun(id),
  });
  const updateRun = useMutation({
    mutationFn: ({ id, action, ids }: { id: string; action: "cancel" | "retry"; ids?: number[] }) => runAction(id, action, ids),
    onSuccess: (result) => {
      if (result?.id) showRun(result.id);
      else void client.invalidateQueries({ queryKey: forkQueryKey });
    },
  });
  const busy = launch.isPending || updateRun.isPending;

  function showRun(id: string) {
    setView("history");
    setSelectedRun(id);
    setHistoryPage(1);
    void client.invalidateQueries({ queryKey: forkQueryKey });
  }

  function perform(mode: RunMode, ids?: number[], mappingID?: string) {
    launch.reset();
    updateRun.reset();
    if (mode === "sync") setConfirmation({ ids, mappingID });
    else launch.mutate({ mode, ids, mappingID });
  }

  function confirm() {
    if (!confirmation) return;
    if (confirmation.cancelRun) updateRun.mutate({ id: confirmation.cancelRun, action: "cancel" });
    else launch.mutate({ mode: "sync", ids: confirmation.ids, mappingID: confirmation.mappingID });
    setConfirmation(undefined);
  }

  return (
    <div className="fork-sync fork-stack">
      <section className="page-intro fork-heading">
        <div className="fork-title">
          <span className="fork-title__badge" aria-hidden="true"><GitFork size={20} /></span>
          <div>
            <span className="fork-eyebrow">UPSTREAM WATCH · FORK SYNC</span>
            <h1>上游同步</h1>
            <p>检查 GitHub Fork 与上游的差异，管理同步策略和运行记录。</p>
          </div>
        </div>
        <div className="fork-toolbar">
          <button type="button" className="secondary-button" disabled={busy} onClick={() => perform("check")}><ScanSearch aria-hidden="true" size={15} /> 检查全部</button>
          <button type="button" className="secondary-button" disabled={busy} onClick={() => perform("dry_run")}><Play aria-hidden="true" size={15} /> 预演全部</button>
          <button type="button" className="primary-button" disabled={busy} onClick={() => perform("sync")}><RefreshCw aria-hidden="true" size={15} /> 同步已启用仓库</button>
        </div>
      </section>

      <div className="fork-tabbar">
        <nav aria-label="上游同步页面">
          {views.map(([key, label]) => <button type="button" key={key} aria-pressed={view === key} onClick={() => setView(key)}>{label}</button>)}
        </nav>
        {settings.data && (
          <span className="fork-beacon" data-active={settings.data.enabled ? "true" : "false"}>
            <span className="fork-beacon__dot" aria-hidden="true" />
            自动同步{settings.data.enabled ? "已开启" : "已关闭"}
          </span>
        )}
      </div>

      {pending && (
        <section className="fork-live" aria-label="当前任务">
          <strong>当前任务 <Status value={pending.cancel_requested_at ? "cancelling" : pending.status} /></strong>
          <progress value={pending.processed} max={Math.max(pending.total, 1)} aria-label="当前任务进度" />
          <span className="fork-mono">{pending.processed} / {pending.total}</span>
          <button type="button" className="quiet-button" onClick={() => showRun(pending.id)}>查看进度</button>
          <button type="button" className="quiet-button" disabled={busy || Boolean(pending.cancel_requested_at) || pending.status === "cancelling" || pending.status === "cancel_requested"} onClick={() => setConfirmation({ cancelRun: pending.id })}>取消任务</button>
        </section>
      )}
      {(launch.error || updateRun.error) && <Failure error={launch.error || updateRun.error} />}

      <div className="fork-surface">
        {view === "overview" && (
          <Overview
            settings={settings.data}
            showRun={showRun}
            onInspectStatus={(nextStatus) => {
              setRepoStatusFilter(nextStatus);
              setView("repositories");
            }}
          />
        )}
        {view === "repositories" && <Repositories action={perform} busy={busy} showRun={showRun} status={repoStatusFilter} setStatus={setRepoStatusFilter} />}
        {view === "history" && (
          <History
            page={historyPage} setPage={setHistoryPage} selected={selectedRun} select={setSelectedRun}
            busy={busy} cancel={(id) => setConfirmation({ cancelRun: id })}
            retry={(id, ids) => updateRun.mutate({ id, action: "retry", ids })}
          />
        )}
        {view === "settings" && <QueryGate query={settings} isEmpty={!settings.data} emptyState={null}>{settings.data && <Settings initial={settings.data} />}</QueryGate>}
      </div>

      <ConfirmDialog
        open={Boolean(confirmation)} title={confirmation?.cancelRun ? "取消同步任务" : "确认同步"}
        message={confirmation?.cancelRun ? "正在执行的 GitHub 请求可能已经生效，系统会停止后续写入并记录各仓库的实际结果。" :
          `系统将按策略处理${confirmation?.mappingID ? "所选分支映射" : confirmation?.ids ? `所选 ${confirmation.ids.length} 个仓库` : "所有已启用仓库"}。直接同步或 PR 策略可能修改已授权的 GitHub 仓库。`}
        confirmLabel={confirmation?.cancelRun ? "确认取消" : "开始同步"}
        onConfirm={confirm} onCancel={() => setConfirmation(undefined)} danger={Boolean(confirmation?.cancelRun)} busy={busy}
      />
    </div>
  );
}

function isActiveRun(run: ForkRun) {
  return activeStatuses.includes(run.status);
}

const metrics = [
  ["total", "启用的 Fork", "enabled"],
  ["current", "已与上游同步", "already_current"],
  ["disabled", "已停用", "user_disabled"],
  ["behind", "落后", "behind"],
  ["diverged", "已分歧", "diverged"],
  ["pending_pr", "待审核 PR", "pending_pr"],
  ["failed", "失败", "sync_failed"],
] as const;

function Overview({ settings, showRun, onInspectStatus }: { settings?: ForkSettings; showRun: (id: string) => void; onInspectStatus: (status: string) => void }) {
  const overview = useQuery({
    queryKey: [...forkQueryKey, "overview"],
    queryFn: ({ signal }) => getOverview(signal),
    refetchInterval: 15_000,
  });
  const runs = useQuery({
    queryKey: [...forkQueryKey, "runs", 1],
    queryFn: ({ signal }) => getRuns(1, signal),
  });
  const rows = runs.data?.items ?? [];
  const latestSync = overview.data?.latest_finished_sync;
  const successful = latestSync ? (latestSync.succeeded ?? 0) + (latestSync.already_current ?? 0) + (latestSync.pending_pr ?? 0) : 0;
  const successRate = latestSync && latestSync.total > 0
    ? `${Math.round(100 * successful / latestSync.total)}%`
    : "—";
  const trend = rows.flatMap((run) => {
    const seconds = elapsed(run.started_at, run.finished_at);
    return seconds === null ? [] : [{ run, seconds }];
  }).slice(0, 7).reverse();
  const maxDuration = Math.max(1, ...trend.map(({ seconds }) => seconds));

  return (
    <section className="fork-stack" aria-label="总览">
      <QueryGate query={overview} isEmpty={false} emptyState={null}>
        <dl className="fork-metrics">
          {metrics.map(([status, label, targetFilter]) => {
            const count = overview.data?.[status];
            const numeric = typeof count === "number" ? count : 0;
            const rail = status === "total" ? "accent"
              : (status === "behind" || status === "diverged") && numeric > 0 ? "warning"
              : status === "failed" && numeric > 0 ? "danger"
              : status === "pending_pr" && numeric > 0 ? "info"
              : undefined;
            return (
              <div
                key={status}
                data-rail={rail}
                className="fork-metric-clickable"
                role="button"
                tabIndex={0}
                onClick={() => onInspectStatus(targetFilter)}
                onKeyDown={(event) => {
                  if (event.key === "Enter" || event.key === " ") {
                    event.preventDefault();
                    onInspectStatus(targetFilter);
                  }
                }}
              >
                <dt>{label}</dt>
                <dd>{count ?? "—"}</dd>
              </div>
            );
          })}
          <div data-rail={latestSync && latestSync.total > 0 ? "accent" : undefined}>
            <dt>批次成功率</dt>
            <dd>{successRate}</dd>
            <dd className="fork-metric-caption">最近结束的同步批次{latestSync && latestSync.total > 0 ? ` · ${successful} / ${latestSync.total}` : ""}</dd>
          </div>
        </dl>
      </QueryGate>
      <div className="fork-overview-grid">
        <section className="fork-panel-card">
          <div className="fork-panel-card__head">
            <h2>最近运行</h2>
            <p className="fork-muted">{settings?.enabled === false ? "自动同步已关闭，手动操作仍可用" : `下次计划运行：${dateLabel(settings?.next_scheduled_at)}`}</p>
          </div>
          <QueryGate query={runs} isEmpty={!rows.length} emptyState={<EmptyState title="暂无运行记录" description="检查全部仓库以发现 Fork 并生成首条运行记录。" illustration="tree" />}>
            <ul className="fork-runs">
              {rows.slice(0, 5).map((run) => <li key={run.id}>
                <button type="button" className="quiet-button" onClick={() => showRun(run.id)}>{modes[run.mode] || run.mode} · {dateLabel(run.started_at || run.created_at)}</button>
                <Status value={run.status} />
                <span className="fork-mono">{run.processed} / {run.total}</span>
              </li>)}
            </ul>
          </QueryGate>
        </section>
        <section className="fork-panel-card">
          <div className="fork-panel-card__head">
            <h2>批次耗时趋势</h2>
            <p className="fork-muted">近 7 次已结束批次</p>
          </div>
          {trend.length ? (
            <ol className="fork-duration" aria-label="近期批次耗时">
              {trend.map(({ run, seconds }) => <li key={run.id}>
                <button type="button" className="quiet-button" onClick={() => showRun(run.id)}>{modes[run.mode] || run.mode} · {dateLabel(run.started_at)}</button>
                <meter min={0} max={maxDuration} value={seconds} aria-label={`运行耗时 ${seconds.toFixed(1)} 秒`} />
                <span className="fork-mono">{seconds.toFixed(1)} s</span>
              </li>)}
            </ol>
          ) : <p className="fork-muted">运行结束后显示实际耗时。</p>}
        </section>
      </div>
    </section>
  );
}

interface HistoryProps {
  page: number;
  setPage: (page: number) => void;
  selected?: string;
  select: (id?: string) => void;
  busy: boolean;
  retry: (id: string, ids?: number[]) => void;
  cancel: (id: string) => void;
}

function History({ page, setPage, selected, select, busy, retry, cancel }: HistoryProps) {
  const runs = useQuery({
    queryKey: [...forkQueryKey, "runs", page],
    queryFn: ({ signal }) => getRuns(page, signal),
  });
  const detail = useQuery({
    queryKey: [...forkQueryKey, "run", selected],
    queryFn: ({ signal }) => getRun(selected ?? "", signal),
    enabled: Boolean(selected),
    refetchInterval: (query) => !query.state.data || isActiveRun(query.state.data) ? 3_000 : false,
  });
  const rows = runs.data?.items ?? [];
  const run = detail.data;

  return (
    <section aria-label="运行历史" className="fork-stack">
      {!selected ? (
        <>
          <QueryGate query={runs} isEmpty={!rows.length} emptyState={<EmptyState title="暂无运行记录" description="已排队的手动检查、同步和定时任务会在这里显示。" />}>
            <div className="fork-table-scroll" tabIndex={0} aria-label="运行记录">
              <table className="fork-table fork-run-table">
                <thead><tr><th scope="col">触发 / 操作</th><th scope="col">开始时间</th><th scope="col">处理进度</th><th scope="col">结果汇总</th><th scope="col">状态</th><th scope="col">详情</th></tr></thead>
                <tbody>{rows.map((entry) => (
                  <tr key={entry.id}>
                    <th scope="row">{modes[entry.mode] || entry.mode}<small>{{ scheduled: "定时", manual: "手动", retry: "重试" }[entry.trigger] || entry.trigger}</small></th>
                    <td className="fork-mono">{dateLabel(entry.started_at || entry.created_at)}</td>
                    <td className="fork-mono">{entry.processed} / {entry.total}</td><td className="fork-mono">{runSummary(entry)}</td>
                    <td><Status value={entry.status} /></td>
                    <td><button type="button" className="quiet-button" onClick={() => select(entry.id)}>查看运行</button></td>
                  </tr>
                ))}</tbody>
              </table>
            </div>
          </QueryGate>
          {runs.data && runs.data.total > runs.data.page_size && <Pagination page={page} total={runs.data.total} size={runs.data.page_size} setPage={setPage} />}
        </>
      ) : (
        <>
          <button className="quiet-button fork-back" type="button" onClick={() => select(undefined)}>返回运行列表</button>
          <QueryGate query={detail} isEmpty={!run} emptyState={null}>
            {run && (
              <>
                <div className="fork-detail-header">
                  <div>
                    <h2>运行详情 <Status value={isActiveRun(run) && run.cancel_requested_at ? "cancelling" : run.status} /></h2>
                    <p className="fork-mono fork-muted">{run.id}</p>
                    <p className="fork-muted">开始 {dateLabel(run.started_at || run.created_at)} · 结束 {dateLabel(run.finished_at)}</p>
                  </div>
                  <p className="fork-mono">已处理 {run.processed ?? 0} / {run.total ?? 0} · {runSummary(run)}</p>
                  {isActiveRun(run) && <button type="button" className="secondary-button" disabled={busy || Boolean(run.cancel_requested_at) || run.status === "cancelling"} onClick={() => cancel(run.id)}>取消本次运行</button>}
                  {!isActiveRun(run) && Boolean(run.failed) && <button type="button" className="secondary-button" disabled={busy} onClick={() => retry(run.id)}>重试全部失败仓库</button>}
                </div>
                {run.items?.length ? (
                  <ol className="fork-timeline" aria-label="仓库运行时间线">
                    {run.items.map((item) => {
                      const seconds = elapsed(item.started_at, item.finished_at);
                      return (
                        <li key={item.id}>
                          <div className="fork-detail-header"><div>
                            {/^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/.test(item.repository)
                              ? <a className="fork-repo-link" href={`https://github.com/${item.repository}`} target="_blank" rel="noreferrer">{item.repository}</a>
                              : <strong>{item.repository}</strong>}
                            <small className="fork-muted">
                              上游 {item.parent_full_name && /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/.test(item.parent_full_name)
                                ? <a className="fork-upstream-link" href={`https://github.com/${item.parent_full_name}`} target="_blank" rel="noreferrer">{item.parent_full_name}</a>
                                : (item.parent_full_name || "—")}
                            </small>
                            {item.source_branch && item.target_branch && <small className="fork-mono">{item.source_branch} → {item.target_branch}</small>}
                          </div>
                            <Status value={item.status} />
                            <span className="fork-mono">{seconds === null ? "—" : `${seconds.toFixed(1)} s`} · {item.attempts ?? 0} 次尝试</span>
                            <PullLink url={item.pr_url} number={item.pr_number} />
                            {item.status === "failed" && !isActiveRun(run) && <button type="button" className="quiet-button" disabled={busy} onClick={() => retry(run.id, [item.github_repo_id])}>重试此仓库</button>}
                          </div>
                          {item.error_message && <p className="fork-error-text">{item.error_message} {item.error_code && <code>{item.error_code}</code>}</p>}
                          <details>
                            <summary>提交与执行时间</summary>
                            <dl className="fork-item-data">
                              <div><dt>策略</dt><dd>{strategies[item.strategy] || "—"}</dd></div>
                              <div><dt>差异</dt><dd>↑ {item.ahead ?? 0} · ↓ {item.behind ?? 0}</dd></div>
                              <div><dt>执行前</dt><dd>{item.fork_sha || "—"}</dd></div>
                              <div><dt>上游</dt><dd>{item.upstream_sha || "—"}</dd></div>
                              <div><dt>执行后</dt><dd>{item.after_sha || "—"}</dd></div>
                              <div><dt>开始 / 结束</dt><dd>{dateLabel(item.started_at)} / {dateLabel(item.finished_at)}</dd></div>
                            </dl>
                          </details>
                          {item.attempt_history && item.attempt_history.length > 0 && (
                            <details>
                              <summary>尝试记录（{item.attempt_history.length}）</summary>
                              <ol className="fork-attempts" aria-label="重试记录">
                                {item.attempt_history.map((attempt) => <li key={attempt.number}>
                                  <strong>第 {attempt.number} 次</strong>
                                  <span className="fork-mono">{dateLabel(attempt.started_at)} → {dateLabel(attempt.finished_at)}</span>
                                  {attempt.duration_ms !== undefined && <span>{attempt.duration_ms} ms</span>}
                                  {attempt.result && <Status value={attempt.result} />}
                                  {attempt.error_code && <code>{attempt.error_code}</code>}
                                </li>)}
                              </ol>
                            </details>
                          )}
                        </li>
                      );
                    })}
                  </ol>
                ) : <p className="fork-muted">{isActiveRun(run) ? "等待调度仓库。" : "此次运行没有仓库结果。"}</p>}
              </>
            )}
          </QueryGate>
        </>
      )}
    </section>
  );
}
