import { useEffect, useId, useMemo, useRef, useState, type FormEvent } from "react";

import {
  ConfirmDialog,
  ConfigurationDrawer,
  ErrorAlert,
  PermissionNotice,
  SettingsSection,
} from "../../components/module";
import { toApiError } from "../../lib/api/errors";
import type { Installation, Repository, RepositorySettings, SystemSettings } from "./api";

export interface RepoConfigDrawerProps {
  repo: Repository | null;
  installation?: Installation;
  globalSettings?: SystemSettings;
  saving: boolean;
  deleting: boolean;
  onClose: () => void;
  onSave: (id: string, settings: RepositorySettings) => Promise<void>;
  onDelete: (id: string) => Promise<void>;
}

interface DraftState {
  monitor_enabled: boolean;
  issues_enabled: boolean;
  pr_enabled: boolean;
  actions_enabled: boolean;
  alerts_enabled: boolean;
  stars_enabled: boolean;
  watches_enabled: boolean;
  is_archived: boolean;
}

function createDraft(repo: Repository): DraftState {
  return {
    monitor_enabled: repo.monitor_enabled,
    issues_enabled: repo.issues_enabled,
    pr_enabled: repo.pr_enabled,
    actions_enabled: repo.actions_enabled,
    alerts_enabled: repo.alerts_enabled,
    stars_enabled: repo.stars_enabled,
    watches_enabled: repo.watches_enabled,
    is_archived: repo.is_archived,
  };
}

export function RepoConfigDrawer({
  repo,
  installation,
  globalSettings,
  saving,
  deleting,
  onClose,
  onSave,
  onDelete,
}: RepoConfigDrawerProps) {
  const formId = useId();
  const [draft, setDraft] = useState<DraftState | null>(null);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const lastRepoIdRef = useRef<string | null>(null);

  useEffect(() => {
    const nextId = repo?.id ?? null;
    if (nextId === lastRepoIdRef.current) {
      return;
    }
    lastRepoIdRef.current = nextId;
    if (repo) {
      setDraft(createDraft(repo));
      setSaveError(null);
      setConfirmDelete(false);
    } else {
      setDraft(null);
      setSaveError(null);
      setConfirmDelete(false);
    }
  }, [repo]);

  const isDirty = useMemo(() => {
    if (!repo || !draft) return false;
    const base = createDraft(repo);
    return (
      draft.monitor_enabled !== base.monitor_enabled ||
      draft.issues_enabled !== base.issues_enabled ||
      draft.pr_enabled !== base.pr_enabled ||
      draft.actions_enabled !== base.actions_enabled ||
      draft.alerts_enabled !== base.alerts_enabled ||
      draft.stars_enabled !== base.stars_enabled ||
      draft.watches_enabled !== base.watches_enabled ||
      draft.is_archived !== base.is_archived
    );
  }, [repo, draft]);

  if (!repo || !draft) {
    return null;
  }

  const repoName = repo.full_name || repo.name;
  const installationBlocked =
    Boolean(installation) &&
    (!installation?.authorized || Boolean(installation?.suspended) || !installation?.monitor_enabled);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!repo || !draft) return;
    setSaveError(null);
    try {
      await onSave(repo.id, {
        monitor_enabled: draft.monitor_enabled,
        issues_enabled: draft.issues_enabled,
        pr_enabled: draft.pr_enabled,
        actions_enabled: draft.actions_enabled,
        alerts_enabled: draft.alerts_enabled,
        stars_enabled: draft.stars_enabled,
        watches_enabled: draft.watches_enabled,
        is_archived: draft.is_archived,
      });
      onClose();
    } catch (error) {
      // 保存失败保留用户输入，不关闭抽屉。
      setSaveError(toApiError(error).message || "保存失败，请稍后重试");
    }
  }

  const featureToggles: Array<{
    key: keyof Omit<DraftState, "monitor_enabled" | "is_archived">;
    label: string;
    description: string;
    globalOn: boolean;
  }> = [
    {
      key: "issues_enabled",
      label: "Issues",
      description: "采集与通知仓库 Issue 变更与分诊事项",
      globalOn: globalSettings?.["feature.issues"] !== false,
    },
    {
      key: "pr_enabled",
      label: "Pull Requests",
      description: "追踪 PR 状态、审查进度与合并就绪度",
      globalOn: globalSettings?.["feature.pull_requests"] !== false,
    },
    {
      key: "actions_enabled",
      label: "Actions",
      description: "监控 CI/CD 工作流运行状态与失败归因",
      globalOn: globalSettings?.["feature.actions"] !== false,
    },
    {
      key: "alerts_enabled",
      label: "安全告警",
      description: "接收 Dependabot、Code Scanning 与 Secret Scanning 告警",
      globalOn: globalSettings?.["feature.security_alerts"] !== false,
    },
    {
      key: "stars_enabled",
      label: "Star 动态",
      description: "记录仓库 Star 增长事件",
      globalOn: globalSettings?.["feature.stars"] !== false,
    },
    {
      key: "watches_enabled",
      label: "Watch 动态",
      description: "记录仓库 Watch 关注事件",
      globalOn: globalSettings?.["feature.watches"] !== false,
    },
  ];

  const subDisabled = saving || !draft.monitor_enabled || draft.is_archived;

  return (
    <>
      <ConfigurationDrawer
        open={Boolean(repo)}
        ariaLabel={`仓库配置 · ${repoName}`}
        eyebrow="REPOSITORY POLICY"
        title="仓库监控与能力配置"
        subtitle={
          repo.default_branch
            ? `${repoName} · ${repo.default_branch}`
            : repoName
        }
        closeLabel="关闭配置面板"
        dirty={isDirty}
        busy={saving || deleting}
        onClose={onClose}
        bodyKey={repo.id}
        footer={
          <>
            <button type="button" className="quiet-button" disabled={saving} onClick={onClose}>
              取消
            </button>
            <button type="submit" form={formId} className="primary-button" disabled={saving}>
              {saving ? "保存中…" : "保存配置"}
            </button>
          </>
        }
      >
        {installationBlocked ? (
          <PermissionNotice tone="warning">
            该仓库所属账户（{installation?.account_login}）未启用普通监控或已撤权/暂停。仓库级开关不会绕过上层安全门控。
          </PermissionNotice>
        ) : null}

        {saveError ? <ErrorAlert title="保存配置失败" message={saveError} /> : null}

        <form id={formId} className="rs-stack" onSubmit={handleSubmit}>
          <SettingsSection legend="监控总开关与归档">
            <div className="repos-drawer-toggles">
              <label className="repos-drawer-toggle" data-disabled={saving || draft.is_archived ? "true" : undefined}>
                <span className="repos-drawer-toggle__info">
                  <strong>启用仓库监控（总开关）</strong>
                  <small>关闭后将暂停该仓库的全部事件采集与通知。</small>
                </span>
                <input
                  type="checkbox"
                  checked={draft.monitor_enabled}
                  disabled={saving || draft.is_archived}
                  onChange={(e) =>
                    setDraft((prev) =>
                      prev ? { ...prev, monitor_enabled: e.target.checked } : prev,
                    )
                  }
                />
              </label>

              <label className="repos-drawer-toggle" data-disabled={saving ? "true" : undefined}>
                <span className="repos-drawer-toggle__info">
                  <strong>本系统归档</strong>
                  <small>归档后将关闭监控与子能力开关（不影响 GitHub 侧归档状态，可随时恢复）。</small>
                </span>
                <input
                  type="checkbox"
                  checked={draft.is_archived}
                  disabled={saving}
                  onChange={(e) => {
                    const archived = e.target.checked;
                    setDraft((prev) =>
                      prev
                        ? {
                            ...prev,
                            is_archived: archived,
                            monitor_enabled: archived ? false : true,
                          }
                        : prev,
                    );
                  }}
                />
              </label>
            </div>
          </SettingsSection>

          <SettingsSection legend="子能力开关">
            <div className="repos-drawer-toggles">
              {featureToggles.map((item) => {
                const disabled = subDisabled || !item.globalOn;
                return (
                  <label
                    key={item.key}
                    className="repos-drawer-toggle"
                    data-disabled={disabled ? "true" : undefined}
                  >
                    <span className="repos-drawer-toggle__info">
                      <strong>
                        {item.label}
                        {!item.globalOn ? "（全局已关闭）" : ""}
                      </strong>
                      <small>{item.description}</small>
                    </span>
                    <input
                      type="checkbox"
                      checked={draft[item.key]}
                      disabled={disabled}
                      onChange={(e) =>
                        setDraft((prev) =>
                          prev ? { ...prev, [item.key]: e.target.checked } : prev,
                        )
                      }
                    />
                  </label>
                );
              })}
            </div>
          </SettingsSection>
        </form>

        <SettingsSection legend="危险操作">
          <div className="repos-danger-zone">
            <div className="repos-drawer-toggle__info">
              <strong>彻底删除本地仓库数据</strong>
              <small>级联清理该仓库全部本地 Issue/PR、告警、事件与游标，不可恢复。</small>
            </div>
            <button
              type="button"
              className="quiet-button"
              disabled={saving || deleting}
              onClick={() => setConfirmDelete(true)}
            >
              {deleting ? "删除中…" : "彻底删除"}
            </button>
          </div>
        </SettingsSection>
      </ConfigurationDrawer>

      <ConfirmDialog
        open={confirmDelete}
        title="彻底删除仓库"
        message={`确定彻底删除「${repoName}」？将级联清理该仓库的全部本地数据（PR/Issue、事件、告警、快照、游标与待投递通知），不可恢复。`}
        confirmLabel="彻底删除"
        busyLabel="删除中…"
        busy={deleting}
        danger
        onConfirm={async () => {
          await onDelete(repo.id);
          setConfirmDelete(false);
          onClose();
        }}
        onCancel={() => setConfirmDelete(false)}
      />
    </>
  );
}
