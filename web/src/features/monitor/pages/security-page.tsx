import { Link } from "@tanstack/react-router";
import { EmptyState } from "../../../components/empty-state";
import { ErrorAlert } from "../../../components/error-alert";
import {
  alertKindLabel,
  alertStateLabel,
  severityLabel,
} from "../../../lib/format";
import { parseIgnoredMode, useUrlState } from "../../../lib/use-url-state";
import { setSecurityAlertIgnored } from "../api";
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
import { type SecurityAlert } from "../work-item-helpers";

function SecurityList() {
  const { active: activeRepos } = useActiveRepos();
  // 筛选条件同步到 URL：刷新后保留状态/类型/仓库/忽略筛选。
  const [state, setState] = useUrlState<string>("state", "open");
  const [alertKind, setAlertKind] = useUrlState("kind", "");
  const [repoId, setRepoId] = useUrlState("repo", "");
  const [ignoredMode, setIgnoredMode] = useUrlState<IgnoredMode>("ignored", "active", parseIgnoredMode);
  const { mutation: ignoreMutation, busyId, errorMessage } = useIgnoreMutation(setSecurityAlertIgnored, ["security-alerts"]);

  const { q, items, total } = useInfiniteList<SecurityAlert>({
    queryKey: ["security-alerts", state, alertKind, repoId, ignoredMode],
    endpoint: "/api/v1/security-alerts",
    buildParams: (params) => {
      if (state) params.set("state", state);
      if (alertKind) params.set("alert_kind", alertKind);
      if (repoId) params.set("repository_id", repoId);
      if (ignoredMode === "ignored") params.set("ignored", "true");
    },
  });
  const filtersActive = repoId !== "" || alertKind !== "";
  const clearFilters = () => {
    setRepoId("");
    setAlertKind("");
  };

  return (
    <ListShell eyebrow="仓库" title="安全告警" description="Dependabot / Code Scanning / Secret Scanning 安全告警。">
      <div className="filter-bar filter-bar--wrap">
        <StateFilterButtons
          options={[
            { value: "", label: "全部" },
            { value: "open", label: "待处理" },
            { value: "dismissed", label: "GitHub 已忽略" },
            { value: "withdrawn", label: "已撤回" },
          ]}
          value={state}
          onChange={setState}
        />
        <IgnoredToggle mode={ignoredMode} onChange={setIgnoredMode} />
        <span className="filter-bar__sep" />
        <label className="repo-filter">
          <span className="sr-only">告警类型</span>
          <select value={alertKind} onChange={(e) => setAlertKind(e.target.value)} aria-label="告警类型">
            <option value="">全部类型</option>
            {(["dependabot", "code_scanning", "secret_scanning"] as const).map((k) => (
              <option key={k} value={k}>
                {alertKindLabel(k)}
              </option>
            ))}
          </select>
        </label>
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
            illustration={filtersActive ? "clearing" : "shield"}
            title={
              filtersActive
                ? "没有符合筛选条件的告警"
                : ignoredMode === "ignored"
                  ? "没有本地忽略的告警"
                  : state === "dismissed"
                    ? "没有 GitHub 已忽略的告警"
                    : "暂无安全告警"
            }
            description={
              filtersActive
                ? "可尝试调整或清除筛选条件后重试。"
                : ignoredMode === "ignored"
                  ? "在本系统忽略的告警会显示在这里（不回写 GitHub）。"
                  : state === "dismissed"
                    ? "GitHub 侧已忽略的告警会显示在这里。"
                    : "开启 GitHub 仓库的安全功能后，告警会自动同步到这里。"
            }
            action={
              filtersActive ? (
                <ClearFiltersButton variant="primary" onClick={clearFilters} />
              ) : (
                <Link to="/github">查看权限配置</Link>
              )
            }
          actionArrow={!filtersActive}
          />
        }
      >
        {items.map((a) => {
            const num = a.alert_number ?? 0;
            const label = (a.rule_or_dependency || a.severity || "").trim() || "告警";
            return (
              <li key={a.id}>
                  <span className={`event-kind state-${a.state || "open"}`}>{alertKindLabel(a.alert_kind)}</span>
                  {a.ignored && <span className="ignored-badge">已忽略</span>}
                  {a.repository_full_name ? <span className="event-repo">{a.repository_full_name}</span> : null}
                  <strong title={label}>
                    #{num} {label}
                  </strong>
                  <span className="muted">
                    {alertStateLabel(a.state)}
                    {a.severity ? ` · ${severityLabel(a.severity)}` : ""}
                  </span>
                  <ItemActions
                    htmlUrl={a.html_url}
                    ignored={a.ignored || ignoredMode === "ignored"}
                    busy={busyId === a.id}
                    onToggleIgnore={() =>
                      ignoreMutation.mutate({
                        id: a.id,
                        ignored: !(a.ignored || ignoredMode === "ignored"),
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

export function SecurityPage() {
  return (
    <FeatureGuard featureKey="feature.security_alerts" featureName="安全告警" description="Dependabot / Code Scanning / Secret Scanning 安全告警。">
      <SecurityList />
    </FeatureGuard>
  );
}

/** 列表底部分页条：展示已加载数量与服务端总数，并提供「加载更多」翻页；
 * 翻页失败时给出明确错误态与重试入口（首屏失败由 QueryGate 兜底）。
 * loadError 用 query.error 判定：TanStack v5 中后续页 fetch 失败时 status 保持
 * success、isError 为 false，只有 error 字段能反映失败（isError 分支实际不可达）。 */
