import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { EmptyState } from "../../../components/empty-state";
import { ErrorAlert } from "../../../components/error-alert";
import { RelativeTime } from "../../../components/relative-time";
import { workflowConclusionLabel } from "../../../lib/format";
import { parseIgnoredMode, useUrlState } from "../../../lib/use-url-state";
import { actionsInsightsQueryOptions, setWorkflowRunIgnored } from "../api";
import { EventListBody, ItemActions, useInfiniteList } from "../components/list-primitives";
import {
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
import { type WorkflowRun } from "../work-item-helpers";

function ActionsList() {
  const { active: activeRepos } = useActiveRepos();
  // 筛选条件同步到 URL：刷新后保留仓库/结论/忽略筛选。
  const [repoId, setRepoId] = useUrlState("repo", "");
  const [conclusion, setConclusion] = useUrlState("conclusion", "");
  const [ignoredMode, setIgnoredMode] = useUrlState<IgnoredMode>("ignored", "active", parseIgnoredMode);
  const { mutation: ignoreMutation, busyId, errorMessage } = useIgnoreMutation(setWorkflowRunIgnored, ["workflow-runs"]);
  const insightsQuery = useQuery(actionsInsightsQueryOptions(repoId));
  const insights = insightsQuery.data;

  const { q, items, total } = useInfiniteList<WorkflowRun>({
    queryKey: ["workflow-runs", repoId, conclusion, ignoredMode],
    endpoint: "/api/v1/workflow-runs",
    buildParams: (params) => {
      if (repoId) params.set("repository_id", repoId);
      if (conclusion) params.set("conclusion", conclusion);
      if (ignoredMode === "ignored") params.set("ignored", "true");
    },
  });
  const filtersActive = repoId !== "" || conclusion !== "";
  const clearFilters = () => {
    setRepoId("");
    setConclusion("");
  };

  return (
    <ListShell
      eyebrow="仓库"
      title="Actions"
      description="Workflow Run 结论与恢复状态。依赖 GitHub App 的 Actions 只读权限与 workflow_run 事件；也可在仪表盘触发对账补拉。"
    >
      {insights && insights.total_runs > 0 ? (
        <div
          style={{
            display: "grid",
            gridTemplateColumns: "repeat(auto-fit, minmax(180px, 1fr))",
            gap: "12px",
            marginBottom: "16px",
          }}
        >
          <div className="onboarding-card" style={{ padding: "14px 18px", margin: 0 }}>
            <span className="muted" style={{ fontSize: "12px" }}>CI 成功率</span>
            <div style={{ fontSize: "1.5rem", fontWeight: 700, color: insights.success_rate >= 80 ? "#2da44e" : "#cf222e", marginTop: "4px" }}>
              {insights.success_rate.toFixed(1)}%
            </div>
            <span className="muted" style={{ fontSize: "11px" }}>
              {insights.success_runs} 成功 / {insights.failed_runs} 失败
            </span>
          </div>

          <div className="onboarding-card" style={{ padding: "14px 18px", margin: 0 }}>
            <span className="muted" style={{ fontSize: "12px" }}>平均执行耗时</span>
            <div style={{ fontSize: "1.5rem", fontWeight: 700, marginTop: "4px" }}>
              {Math.round(insights.avg_duration_seconds)}s
            </div>
            <span className="muted" style={{ fontSize: "11px" }}>中位数: {Math.round(insights.median_duration_seconds)}s</span>
          </div>

          <div className="onboarding-card" style={{ padding: "14px 18px", margin: 0 }}>
            <span className="muted" style={{ fontSize: "12px" }}>P95 延迟耗时</span>
            <div style={{ fontSize: "1.5rem", fontWeight: 700, marginTop: "4px" }}>
              {Math.round(insights.p95_duration_seconds)}s
            </div>
            <span className="muted" style={{ fontSize: "11px" }}>样本容量: {insights.total_runs} 次</span>
          </div>

          {insights.top_failing_workflows?.[0] ? (
            <div className="onboarding-card" style={{ padding: "14px 18px", margin: 0 }}>
              <span className="muted" style={{ fontSize: "12px" }}>Top 需关注工作流</span>
              <div style={{ marginTop: "4px", fontSize: "13px", fontWeight: 600, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                ⚠️ {insights.top_failing_workflows[0]?.name}
              </div>
              <span className="muted" style={{ fontSize: "11px" }}>
                失败率 {insights.top_failing_workflows[0]?.failure_rate.toFixed(0)}% ({insights.top_failing_workflows[0]?.failed_runs} 次)
              </span>
            </div>
          ) : null}
        </div>
      ) : null}
      <div className="filter-bar filter-bar--wrap">
        <StateFilterButtons
          options={[
            { value: "", label: "全部" },
            { value: "failure", label: "失败" },
            { value: "success", label: "成功" },
            { value: "cancelled", label: "已取消" },
          ]}
          value={conclusion}
          onChange={setConclusion}
        />
        <IgnoredToggle mode={ignoredMode} onChange={setIgnoredMode} />
        <span className="filter-bar__sep" />
        <RepoFilterSelect value={repoId} onChange={setRepoId} repos={activeRepos} />
        {filtersActive ? (
          <ClearFiltersButton onClick={clearFilters} />
        ) : null}
      </div>
      {errorMessage ? <ErrorAlert title="忽略操作失败" message={errorMessage} /> : null}
      <EventListBody
        query={q}
        items={items}
        total={total}
        emptyState={
          <EmptyState
            illustration={filtersActive ? "clearing" : ignoredMode === "ignored" ? "clearing" : "watchtower"}
            title={
              filtersActive
                ? "没有符合筛选条件的运行"
                : ignoredMode === "ignored"
                  ? "没有已忽略的运行"
                  : "暂无 Actions 运行"
            }
            description={
              filtersActive
                ? "可尝试调整或清除筛选条件后重试。"
                : ignoredMode === "ignored"
                  ? "忽略的运行记录会显示在这里。"
                  : "常见原因：① GitHub App 未授予 Actions 只读权限；② 未订阅 workflow_run 事件；③ 仓库尚未对账/基线同步。可到「仓库管理」确认 Actions 开关开启，并在仪表盘触发对账。"
            }
            action={
              filtersActive ? (
                <ClearFiltersButton variant="primary" onClick={clearFilters} />
              ) : (
                <Link to="/github">检查 GitHub App 权限</Link>
              )
            }
          actionArrow={!filtersActive}
          />
        }
      >
        {items.map((run) => {
            const name = (run.workflow_name || "").trim() || "workflow";
            const num = run.run_number ?? 0;
            const runConclusion = run.conclusion || run.status || "run";
            return (
              <li key={run.id}>
                  <div className="run-header">
                    <span className={`event-kind state-${runConclusion}`}>{workflowConclusionLabel(runConclusion)}</span>
                    {run.event && <span className="event-type">{run.event}</span>}
                    {run.run_attempt && run.run_attempt > 1 && <span className="attempt-badge">Attempt #{run.run_attempt}</span>}
                    {run.ignored && <span className="ignored-badge">已忽略</span>}
                    {run.repository_full_name ? <span className="event-repo">{run.repository_full_name}</span> : null}
                    <strong title={name}>
                      {name} #{num}
                    </strong>
                    <span className="muted">{run.head_branch || "—"}</span>
                  </div>
                  <div className="run-meta">
                    {run.actor && <span className="actor">by {run.actor}</span>}
                    {run.run_started_at && <RelativeTime date={run.run_started_at} className="started-at" />}
                  </div>
                  <ItemActions
                    htmlUrl={run.html_url}
                    ignored={run.ignored || ignoredMode === "ignored"}
                    busy={busyId === run.id}
                    onToggleIgnore={() =>
                      ignoreMutation.mutate({
                        id: run.id,
                        ignored: !(run.ignored || ignoredMode === "ignored"),
                      })
                    }
                  />
              </li>
            );
            })}
      </EventListBody>
    </ListShell>
  );
}

export function ActionsPage() {
  return (
    <FeatureGuard featureKey="feature.actions" featureName="Actions" description="Workflow Run 结论与恢复状态。依赖 GitHub App 的 Actions 只读权限与 workflow_run 事件；也可在仪表盘触发对账补拉。">
      <ActionsList />
    </FeatureGuard>
  );
}
