import { memo, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ConfirmDialog } from "../../../components/confirm-dialog";
import { EmptyState } from "../../../components/empty-state";
import { ErrorAlert } from "../../../components/error-alert";
import { QueryGate } from "../../../components/query-gate";
import { RelativeTime } from "../../../components/relative-time";
import { toApiError } from "../../../lib/api/errors";
import { repoDisplayName, syncStatusLabel } from "../../../lib/format";
import { useUrlState } from "../../../lib/use-url-state";
import {
  type Repository,
  type RepositorySettings,
  deleteRepository,
  repositoriesQueryOptions,
  settingsQueryOptions,
  updateRepositorySettings,
} from "../api";
import { ListShell } from "../list-shared";

export function ReposPage() {
  const queryClient = useQueryClient();
  const repos = useQuery(repositoriesQueryOptions);
  const settings = useQuery(settingsQueryOptions);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [savingId, setSavingId] = useState<string | null>(null);
  // 归档/在库视图同步到 URL（?archived=1），刷新后保留当前视角。
  const [archivedParam, setArchivedParam] = useUrlState("archived", "");
  const showArchived = archivedParam === "1";
  const featureIssues = settings.data?.["feature.issues"] !== false;
  const featurePRs = settings.data?.["feature.pull_requests"] !== false;
  const featureActions = settings.data?.["feature.actions"] !== false;
  const featureAlerts = settings.data?.["feature.security_alerts"] !== false;
  const featureStars = settings.data?.["feature.stars"] !== false;
  const featureWatches = settings.data?.["feature.watches"] !== false;

  const updateSettings = useMutation({
    mutationFn: ({ id, settings }: { id: string; settings: RepositorySettings }) => {
      setErrorMsg(null);
      setSavingId(id);
      return updateRepositorySettings(id, settings);
    },
    onMutate: async ({ id, settings }) => {
      await queryClient.cancelQueries({ queryKey: ["repositories"] });
      const prev = queryClient.getQueryData<{ items: Repository[] }>(["repositories"]);
      queryClient.setQueryData<{ items: Repository[] }>(["repositories"], (old) => {
        if (!old) return old;
        return {
          ...old,
          items: old.items.map((r) => {
            if (r.id !== id) return r;
            const updated = { ...r, ...settings };
            if (settings.is_archived === true) {
              updated.monitor_enabled = false;
              updated.issues_enabled = false;
              updated.pr_enabled = false;
              updated.actions_enabled = false;
              updated.alerts_enabled = false;
              updated.stars_enabled = false;
              updated.watches_enabled = false;
            }
            if (settings.is_archived === false) {
              updated.monitor_enabled = true;
              updated.issues_enabled = true;
              updated.pr_enabled = true;
              updated.actions_enabled = true;
              updated.alerts_enabled = true;
              updated.stars_enabled = true;
              updated.watches_enabled = true;
            }
            return updated;
          }),
        };
      });
      return { prev };
    },
    onError: (error, _vars, context) => {
      setSavingId(null);
      setErrorMsg(toApiError(error).message || "保存失败");
      if (context?.prev) {
        queryClient.setQueryData(["repositories"], context.prev);
      }
    },
    onSuccess: async () => {
      setSavingId(null);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["dashboard"] }),
        queryClient.invalidateQueries({ queryKey: ["work-items"] }),
        queryClient.invalidateQueries({ queryKey: ["workflow-runs"] }),
        queryClient.invalidateQueries({ queryKey: ["security-alerts"] }),
      ]);
    },
  });

  // 彻底删除：GitHub 侧已删除但 webhook 漏投递时的手动收口，级联清理全部关联数据。
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const deleteOne = useMutation({
    mutationFn: (id: string) => {
      setErrorMsg(null);
      setDeleteError(null);
      setDeletingId(id);
      return deleteRepository(id);
    },
    // onSettled 同时覆盖成功与失败：失败时不清理会让按钮永久停留在「删除中…」。
    onSettled: () => setDeletingId(null),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["repositories"] }),
        queryClient.invalidateQueries({ queryKey: ["dashboard"] }),
        queryClient.invalidateQueries({ queryKey: ["work-items"] }),
        queryClient.invalidateQueries({ queryKey: ["workflow-runs"] }),
        queryClient.invalidateQueries({ queryKey: ["security-alerts"] }),
      ]);
    },
    onError: (error) => setDeleteError(toApiError(error).message || "删除失败"),
  });

  const { activeRepos, archivedRepos, displayed } = useMemo(() => {
    const all = repos.data?.items ?? [];
    const active: Repository[] = [];
    const archived: Repository[] = [];
    for (const r of all) {
      if (r.is_archived) {
        archived.push(r);
      } else {
        active.push(r);
      }
    }
    return {
      activeRepos: active,
      archivedRepos: archived,
      displayed: showArchived ? archived : active,
    };
  }, [repos.data?.items, showArchived]);

  return (
    <ListShell eyebrow="仓库" title="仓库管理" description="「监控」为总开关；子能力受全局功能模块约束。本系统归档会停采集（可撤销），与 GitHub 侧已归档是两回事。">
      {errorMsg ? <ErrorAlert title="更新失败" message={errorMsg} /> : null}
      {deleteError ? <ErrorAlert title="删除失败" message={deleteError} /> : null}
      <div className="filter-bar">
        <button className={`quiet-button${!showArchived ? " active" : ""}`} type="button" aria-pressed={!showArchived} onClick={() => setArchivedParam("")}>
          未归档 ({activeRepos.length})
        </button>
        <button className={`quiet-button${showArchived ? " active" : ""}`} type="button" aria-pressed={showArchived} onClick={() => setArchivedParam("1")}>
          本系统已归档 ({archivedRepos.length})
        </button>
      </div>
      <QueryGate
        query={repos}
        errorTitle="无法加载仓库列表"
        isEmpty={displayed.length === 0}
        emptyState={
          <EmptyState
            illustration={showArchived ? "campfire" : "watchtower"}
            title={showArchived ? "没有本系统归档的仓库" : "暂无关注的仓库"}
            description={
              showArchived
                ? "在本系统归档的仓库会显示在这里。"
                : "安装 GitHub App 后仓库会自动出现；也可在 GitHub 页登记外部公开仓。"
            }
            action={
              showArchived ? undefined : (
                <span className="link-row link-row--centered">
                  <Link to="/github">打开 GitHub App 页</Link>
                </span>
              )
            }
          />
        }
      >
        <ul className="repo-settings-list">
          {displayed.map((repo) => (
            <RepoCard
              key={repo.id}
              repo={repo}
              onToggle={(settings) => updateSettings.mutate({ id: repo.id, settings })}
              saving={savingId === repo.id}
              deleting={deletingId === repo.id}
              onDelete={(id) => deleteOne.mutate(id)}
              features={{
                issues: featureIssues,
                prs: featurePRs,
                actions: featureActions,
                alerts: featureAlerts,
                stars: featureStars,
                watches: featureWatches,
              }}
            />
          ))}
        </ul>
      </QueryGate>
    </ListShell>
  );
}

const RepoCard = memo(function RepoCard({
  repo,
  onToggle,
  saving,
  deleting,
  onDelete,
  features,
}: {
  repo: Repository;
  onToggle: (s: RepositorySettings) => void;
  saving: boolean;
  deleting: boolean;
  onDelete: (id: string) => void;
  features: { issues: boolean; prs: boolean; actions: boolean; alerts: boolean; stars: boolean; watches: boolean };
}) {
  const monitorOn = repo.monitor_enabled;
  // 待确认操作：归档 / 彻底删除 走样式化确认对话框（原生 confirm 与整体 UI 割裂）。
  const [confirmAction, setConfirmAction] = useState<"archive" | "delete" | null>(null);

  function handleArchive(next: boolean) {
    if (next) {
      setConfirmAction("archive");
      return;
    }
    onToggle({ is_archived: false });
  }

  function handleDelete() {
    setConfirmAction("delete");
  }

  const repoName = repo.full_name || repo.name;
  const confirmContent =
    confirmAction === "archive" ? (
      {
        title: "归档仓库",
        message: `确定在本系统归档「${repoName}」？将关闭监控与全部能力开关，停止采集与通知（不修改 GitHub 侧归档状态）。`,
        confirmLabel: "归档",
        busyLabel: undefined,
        action: () => onToggle({ is_archived: true }),
      }
    ) : confirmAction === "delete" ? (
      {
        title: "彻底删除仓库",
        message: `确定彻底删除「${repoName}」？将级联清理该仓库的全部本地数据（PR/Issue、事件、告警、快照、游标与待投递通知），不可恢复。GitHub 侧若仍存在该仓库，重新同步后会重新出现。`,
        confirmLabel: "彻底删除",
        busyLabel: "删除中…",
        action: () => onDelete(repo.id),
      }
    ) : null;

  return (
    <li className="repo-card">
      <div className="repo-card__header">
        <div className="repo-card__title">
          <strong>{repoDisplayName(repo)}</strong>
          {repo.is_private && <span className="private-badge">🔒</span>}
          {repo.type === "external_public" && <span className="type-badge">外部</span>}
          {repo.default_branch && <span className="branch-badge">{repo.default_branch}</span>}
        </div>
        <div className="repo-card__status">
          <span className="muted">
            {syncStatusLabel(repo.sync_status)}
            {repo.is_archived ? " · 本系统已归档" : ""}
          </span>
          {repo.last_synced_at && <RelativeTime date={repo.last_synced_at} className="last-synced" prefix="最后同步: " />}
          {repo.last_sync_error_code && <span className="sync-error">同步错误: {repo.last_sync_error_code}</span>}
        </div>
      </div>
      <div className="repo-card__toggles">
        <Toggle
          label="监控（总开关）"
          checked={monitorOn}
          disabled={saving}
          onChange={(v) => onToggle({ monitor_enabled: v })}
        />
        <div className="repo-card__capability-group" aria-label="能力开关">
          <CapabilityToggle
            label="Issues"
            repoEnabled={repo.issues_enabled}
            globalOn={features.issues}
            monitorOn={monitorOn}
            saving={saving}
            onChange={(v) => onToggle({ issues_enabled: v })}
          />
          <CapabilityToggle
            label="PR"
            repoEnabled={repo.pr_enabled}
            globalOn={features.prs}
            monitorOn={monitorOn}
            saving={saving}
            onChange={(v) => onToggle({ pr_enabled: v })}
          />
          <CapabilityToggle
            label="Actions"
            repoEnabled={repo.actions_enabled}
            globalOn={features.actions}
            monitorOn={monitorOn}
            saving={saving}
            onChange={(v) => onToggle({ actions_enabled: v })}
          />
          <CapabilityToggle
            label="安全告警"
            repoEnabled={repo.alerts_enabled}
            globalOn={features.alerts}
            monitorOn={monitorOn}
            saving={saving}
            onChange={(v) => onToggle({ alerts_enabled: v })}
          />
          <CapabilityToggle
            label="Star"
            repoEnabled={repo.stars_enabled}
            globalOn={features.stars}
            monitorOn={monitorOn}
            saving={saving}
            onChange={(v) => onToggle({ stars_enabled: v })}
          />
          <CapabilityToggle
            label="Watch"
            repoEnabled={repo.watches_enabled}
            globalOn={features.watches}
            monitorOn={monitorOn}
            saving={saving}
            onChange={(v) => onToggle({ watches_enabled: v })}
          />
        </div>
        <Toggle label="本系统归档" checked={repo.is_archived} disabled={saving} onChange={handleArchive} />
        <button
          type="button"
          className="quiet-button quiet-button--compact quiet-button--danger"
          disabled={saving || deleting}
          onClick={handleDelete}
        >
          {deleting ? "删除中…" : "彻底删除"}
        </button>
      </div>
      <ConfirmDialog
        open={confirmContent !== null}
        title={confirmContent?.title ?? ""}
        message={confirmContent?.message ?? ""}
        confirmLabel={confirmContent?.confirmLabel ?? "确认"}
        danger
        busy={deleting}
        busyLabel={confirmContent?.busyLabel}
        onConfirm={() => {
          const action = confirmContent?.action;
          setConfirmAction(null);
          action?.();
        }}
        onCancel={() => setConfirmAction(null)}
      />
    </li>
  );
});

/** 能力开关：展示「有效开」与全局/仓级原因，不把仓级配置静默写成 false。 */
function CapabilityToggle({
  label,
  repoEnabled,
  globalOn,
  monitorOn,
  saving,
  onChange,
}: {
  label: string;
  repoEnabled: boolean;
  globalOn: boolean;
  monitorOn: boolean;
  saving: boolean;
  onChange: (v: boolean) => void;
}) {
  const effective = globalOn && monitorOn && repoEnabled;
  let hint = "";
  if (!globalOn) hint = "全局关闭";
  else if (!monitorOn) hint = "监控已关";
  const disabled = saving || !globalOn || !monitorOn;
  return (
    <label className={`toggle-row${!globalOn ? " toggle-row--global-off" : ""}`} title={hint || undefined}>
      <input
        type="checkbox"
        checked={effective}
        disabled={disabled}
        aria-label={hint ? `${label}（${hint}）` : label}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span>
        {label}
        {hint ? <em className="toggle-hint"> · {hint}</em> : null}
      </span>
    </label>
  );
}

function Toggle({
  label,
  checked,
  disabled,
  onChange,
}: {
  label: string;
  checked: boolean;
  disabled: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <label className="toggle-row">
      <input type="checkbox" checked={checked} disabled={disabled} aria-label={label} onChange={(e) => onChange(e.target.checked)} />
      <span>{label}</span>
    </label>
  );
}
