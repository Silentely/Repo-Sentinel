import { ExternalLink, Trash2 } from "lucide-react";
import { useEffect, useId, useMemo, useState } from "react";

import {
  ConfigurationDrawer,
  EnableDisableButton,
  ErrorAlert,
  SemanticStatus,
} from "../../components/module";
import { NumberField } from "../monitor/number-field";
import type {
  StarredReleasesConfig,
  StarredReleasesConfigInput,
  StarredTrackerItem,
} from "./api";
import {
  STARRED_STATUS_MAP,
  canDeleteTracker,
  canRestoreTracker,
  releaseURL,
  validateInterval,
} from "./display";

interface FormState {
  enabled: boolean;
  username: string;
  starSyncInterval: string;
  releasePollInterval: string;
  maxTrackers: number;
  notifyPrerelease: boolean;
}

function formFromConfig(data: StarredReleasesConfig | undefined): FormState {
  return {
    enabled: data?.enabled !== false,
    username: data?.username || "",
    starSyncInterval: data?.star_sync_interval || "6h0m0s",
    releasePollInterval: data?.release_poll_interval || "10m0s",
    maxTrackers: data?.max_trackers || 500,
    notifyPrerelease: Boolean(data?.notify_prerelease),
  };
}

function buildConfigPatch(
  form: FormState,
  cfg: StarredReleasesConfig | undefined,
): StarredReleasesConfigInput {
  const body: StarredReleasesConfigInput = {};
  if (!cfg || form.enabled !== (cfg.enabled !== false)) body.enabled = form.enabled;
  if (!cfg || form.username !== cfg.username) body.username = form.username.trim();
  if (!cfg || form.starSyncInterval !== cfg.star_sync_interval) {
    body.star_sync_interval = form.starSyncInterval.trim();
  }
  if (!cfg || form.releasePollInterval !== cfg.release_poll_interval) {
    body.release_poll_interval = form.releasePollInterval.trim();
  }
  if (!cfg || form.maxTrackers !== cfg.max_trackers) body.max_trackers = form.maxTrackers;
  if (!cfg || form.notifyPrerelease !== cfg.notify_prerelease) {
    body.notify_prerelease = form.notifyPrerelease;
  }
  return body;
}

export interface StarredConfigDrawerProps {
  open: boolean;
  config: StarredReleasesConfig | undefined;
  activeTracker: StarredTrackerItem | null;
  saving: boolean;
  trackerBusy: boolean;
  saveError: string | null;
  onClose: () => void;
  onSave: (body: StarredReleasesConfigInput) => void;
  onToggleTracker: (id: string, state: "disabled" | "tracking") => void;
  onDeleteTracker: (id: string, fullName: string) => void;
}

export function StarredConfigDrawer({
  open,
  config,
  activeTracker,
  saving,
  trackerBusy,
  saveError,
  onClose,
  onSave,
  onToggleTracker,
  onDeleteTracker,
}: StarredConfigDrawerProps) {
  const formId = useId();
  const [form, setForm] = useState<FormState>(() => formFromConfig(config));
  const [localError, setLocalError] = useState<string | null>(null);
  const [intervalHint, setIntervalHint] = useState<{
    starSync: string;
    releasePoll: string;
  }>({ starSync: "", releasePoll: "" });

  // 每次抽屉由关闭变为打开时，用最新配置初始化；保存失败时保持抽屉打开且保留用户输入。
  useEffect(() => {
    if (open) {
      setForm(formFromConfig(config));
      setLocalError(null);
      setIntervalHint({ starSync: "", releasePoll: "" });
    }
    // 仅在 open 切换时重置表单，避免后台 refetch 覆盖未保存编辑
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const isDirty = useMemo(
    () => open && Object.keys(buildConfigPatch(form, config)).length > 0,
    [open, form, config],
  );

  const setField = <K extends keyof FormState>(key: K, value: FormState[K]) => {
    setForm((prev) => ({ ...prev, [key]: value }));
  };

  function handleSubmit(event: React.FormEvent) {
    event.preventDefault();
    setLocalError(null);
    const starSyncHint = validateInterval(form.starSyncInterval, 30 * 24 * 3600);
    const releasePollHint = validateInterval(form.releasePollInterval, 24 * 3600);
    setIntervalHint({ starSync: starSyncHint, releasePoll: releasePollHint });
    if (starSyncHint || releasePollHint) {
      setLocalError("周期配置不符合要求，请修正后保存。");
      return;
    }
    onSave(buildConfigPatch(form, config));
  }

  return (
    <ConfigurationDrawer
      open={open}
      ariaLabel="Star Release 追踪配置"
      eyebrow={activeTracker ? "单仓与全局策略" : "全局追踪策略"}
      title={activeTracker ? activeTracker.full_name : "Star Release 追踪配置"}
      subtitle={
        activeTracker
          ? "作用域：公开仓库匿名追踪（不依赖 GitHub App Installation）"
          : "匿名枚举公开 Star 仓库并按 ETag 条件请求轮询 Release"
      }
      dirty={isDirty}
      busy={saving || trackerBusy}
      onClose={onClose}
      footer={
        <>
          <button type="button" className="quiet-button" onClick={onClose} disabled={saving}>
            取消
          </button>
          <button type="submit" form={formId} className="primary-button" disabled={saving}>
            {saving ? "保存中…" : "保存配置"}
          </button>
        </>
      }
    >
      <div className="sr-drawer-form">
        {localError ? <ErrorAlert title="配置校验未通过" message={localError} /> : null}
        {saveError ? <ErrorAlert title="保存配置失败" message={saveError} /> : null}

        {activeTracker ? (
          <section className="sr-drawer-section" aria-label="当前仓库操作">
            <h3 className="sr-drawer-section__title">当前仓库状态</h3>
            <div
              style={{
                display: "flex",
                flexWrap: "wrap",
                alignItems: "center",
                justifyContent: "space-between",
                gap: "0.5rem",
              }}
            >
              <SemanticStatus value={activeTracker.state} statusMap={STARRED_STATUS_MAP} />
              <div style={{ display: "inline-flex", alignItems: "center", gap: "0.45rem" }}>
                <a
                  className="quiet-button quiet-button--compact"
                  href={releaseURL(activeTracker.full_name, activeTracker.last_release_tag)}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  <ExternalLink size={12} aria-hidden="true" /> Releases
                </a>
                {canRestoreTracker(activeTracker) || activeTracker.state !== "disabled" ? (
                  <EnableDisableButton
                    disabledState={activeTracker.state === "disabled" || activeTracker.state === "unavailable"}
                    pending={trackerBusy}
                    enableLabel="恢复追踪"
                    disableLabel="停用追踪"
                    onToggle={() =>
                      onToggleTracker(
                        activeTracker.id,
                        activeTracker.state === "disabled" || activeTracker.state === "unavailable"
                          ? "tracking"
                          : "disabled",
                      )
                    }
                  />
                ) : null}
                {canDeleteTracker(activeTracker) ? (
                  <button
                    type="button"
                    className="quiet-button quiet-button--compact"
                    disabled={trackerBusy}
                    onClick={() => onDeleteTracker(activeTracker.id, activeTracker.full_name)}
                  >
                    <Trash2 size={13} aria-hidden="true" /> 删除记录
                  </button>
                ) : null}
              </div>
            </div>
          </section>
        ) : null}

        <form id={formId} className="sr-drawer-form" onSubmit={handleSubmit}>
          <section className="sr-drawer-section" aria-label="全局同步策略">
            <h3 className="sr-drawer-section__title">公开 Star 追踪策略</h3>
            <label className="check-row">
              <input
                type="checkbox"
                checked={form.enabled}
                onChange={(e) => setField("enabled", e.target.checked)}
              />
              <span>启用 Star Release 追踪</span>
            </label>

            <label className="field--plain">
              <span>GitHub 用户名</span>
              <input
                value={form.username}
                onChange={(e) => setField("username", e.target.value)}
                placeholder="octocat（可粘贴 github.com/xxx 链接）"
              />
            </label>

            <label className="field--plain">
              <span>Star 列表同步周期</span>
              <input
                value={form.starSyncInterval}
                onChange={(e) => setField("starSyncInterval", e.target.value)}
                onBlur={() =>
                  setIntervalHint((prev) => ({
                    ...prev,
                    starSync: validateInterval(form.starSyncInterval, 30 * 24 * 3600),
                  }))
                }
                placeholder="6h0m0s"
              />
            </label>
            {intervalHint.starSync ? (
              <p className="field-hint" role="status">
                {intervalHint.starSync}
              </p>
            ) : null}

            <label className="field--plain">
              <span>Release 轮询周期</span>
              <input
                value={form.releasePollInterval}
                onChange={(e) => setField("releasePollInterval", e.target.value)}
                onBlur={() =>
                  setIntervalHint((prev) => ({
                    ...prev,
                    releasePoll: validateInterval(form.releasePollInterval, 24 * 3600),
                  }))
                }
                placeholder="10m0s"
              />
            </label>
            {intervalHint.releasePoll ? (
              <p className="field-hint" role="status">
                {intervalHint.releasePoll}
              </p>
            ) : null}

            <label className="field--plain">
              <span>追踪上限</span>
              <NumberField
                min={1}
                max={10000}
                integer
                value={form.maxTrackers}
                onChange={(v) => setField("maxTrackers", v)}
              />
            </label>

            <label className="check-row">
              <input
                type="checkbox"
                checked={form.notifyPrerelease}
                onChange={(e) => setField("notifyPrerelease", e.target.checked)}
              />
              <span>通知预发布版本（默认仅通知正式版）</span>
            </label>
          </section>
        </form>
      </div>
    </ConfigurationDrawer>
  );
}
