import { useMutation } from "@tanstack/react-query";
import { Bell, Save } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";

import { ConfigurationDrawer, ErrorAlert } from "../../components/module";
import { toApiError } from "../../lib/api/errors";
import { IncidentTagSelect } from "../monitor/incident-tag-select";
import {
  type ChannelType,
  type NotificationChannelRow,
  type SystemSettings,
  type TestScenario,
  saveSystemSettings,
  upsertChannel,
} from "./api";
import {
  CHANNEL_META_BY_TYPE,
  SUBSCRIBABLE_KINDS,
  kindGloballyEnabled,
  uiCheckedKinds,
  validateChannelTarget,
} from "./subscription";

export interface ChannelConfigDrawerProps {
  open: boolean;
  channelType: ChannelType | null;
  channel?: NotificationChannelRow;
  settings?: SystemSettings;
  routingEnabled: boolean;
  testPending: boolean;
  onTest: (type: ChannelType, scenario: TestScenario) => void;
  onSaved: (message: string) => Promise<void>;
  onClose: () => void;
}

export function ChannelConfigDrawer({
  open,
  channelType,
  channel,
  settings,
  routingEnabled,
  testPending,
  onTest,
  onSaved,
  onClose,
}: ChannelConfigDrawerProps) {
  const formId = useId();
  const meta = channelType ? CHANNEL_META_BY_TYPE[channelType] : null;

  const [target, setTarget] = useState("");
  const [secret, setSecret] = useState("");
  const [kinds, setKinds] = useState<string[]>(() => SUBSCRIBABLE_KINDS.map((k) => k.value));
  const [digest, setDigest] = useState(true);
  const [dailyDigest, setDailyDigest] = useState(true);
  const [weeklyReport, setWeeklyReport] = useState(true);
  const [monthlyReport, setMonthlyReport] = useState(true);
  const [ignoreBots, setIgnoreBots] = useState(false);
  const [incidentTags, setIncidentTags] = useState<string[]>([]);
  const [quietHoursEnabled, setQuietHoursEnabled] = useState(false);
  const [quietHoursStart, setQuietHoursStart] = useState("23:00");
  const [quietHoursEnd, setQuietHoursEnd] = useState("08:00");
  const [quietHoursTimezone, setQuietHoursTimezone] = useState("Asia/Shanghai");
  const [allowedUserIDs, setAllowedUserIDs] = useState("");
  const [testScenario, setTestScenario] = useState<TestScenario>("default");
  const [targetHint, setTargetHint] = useState("");
  const [saveError, setSaveError] = useState("");
  const [initialSnapshot, setInitialSnapshot] = useState<string>("");

  // 每次打开不同渠道时重置表单；保存失败时不重置，保留用户输入。
  const initKeyRef = useRef<string>("");
  useEffect(() => {
    if (!open || !channelType) {
      initKeyRef.current = "";
      return;
    }
    const key = `${channelType}:${channel?.id ?? "new"}`;
    if (initKeyRef.current === key) return;
    initKeyRef.current = key;

    const nextTarget = channel?.target ?? "";
    const nextKinds = uiCheckedKinds(channel?.event_kinds);
    const nextDigest = channel?.digest_enabled ?? true;
    const nextDaily = channel?.receive_daily_digest ?? true;
    const nextWeekly = channel?.receive_weekly_report ?? true;
    const nextMonthly = channel?.receive_monthly_report ?? true;
    const nextIgnoreBots = channel?.ignore_bots ?? false;
    const nextTags = channel?.incident_tags ?? [];
    const nextQuietEnabled = channel?.quiet_hours_enabled ?? false;
    const nextQuietStart = channel?.quiet_hours_start || "23:00";
    const nextQuietEnd = channel?.quiet_hours_end || "08:00";
    const nextQuietTz = channel?.quiet_hours_tz || "Asia/Shanghai";
    const nextAllowedUsers = String(settings?.["chatops.telegram.allowed_user_ids"] ?? "");

    setTarget(nextTarget);
    setSecret("");
    setKinds(nextKinds);
    setDigest(nextDigest);
    setDailyDigest(nextDaily);
    setWeeklyReport(nextWeekly);
    setMonthlyReport(nextMonthly);
    setIgnoreBots(nextIgnoreBots);
    setIncidentTags(nextTags);
    setQuietHoursEnabled(nextQuietEnabled);
    setQuietHoursStart(nextQuietStart);
    setQuietHoursEnd(nextQuietEnd);
    setQuietHoursTimezone(nextQuietTz);
    setAllowedUserIDs(nextAllowedUsers);
    setTestScenario("default");
    setTargetHint("");
    setSaveError("");
    setInitialSnapshot(
      JSON.stringify({
        target: nextTarget,
        kinds: nextKinds,
        digest: nextDigest,
        dailyDigest: nextDaily,
        weeklyReport: nextWeekly,
        monthlyReport: nextMonthly,
        ignoreBots: nextIgnoreBots,
        incidentTags: nextTags,
        quietHoursEnabled: nextQuietEnabled,
        quietHoursStart: nextQuietStart,
        quietHoursEnd: nextQuietEnd,
        quietHoursTimezone: nextQuietTz,
        allowedUserIDs: nextAllowedUsers,
      }),
    );
  }, [open, channelType, channel, settings]);

  const isDirty = useMemo(() => {
    if (!initialSnapshot) return false;
    if (secret.trim() !== "") return true;
    return (
      JSON.stringify({
        target,
        kinds,
        digest,
        dailyDigest,
        weeklyReport,
        monthlyReport,
        ignoreBots,
        incidentTags,
        quietHoursEnabled,
        quietHoursStart,
        quietHoursEnd,
        quietHoursTimezone,
        allowedUserIDs,
      }) !== initialSnapshot
    );
  }, [
    initialSnapshot,
    secret,
    target,
    kinds,
    digest,
    dailyDigest,
    weeklyReport,
    monthlyReport,
    ignoreBots,
    incidentTags,
    quietHoursEnabled,
    quietHoursStart,
    quietHoursEnd,
    quietHoursTimezone,
    allowedUserIDs,
  ]);

  const saveMut = useMutation({
    mutationFn: async () => {
      if (!channelType || !meta) return;
      const trimmedTarget = target.trim();
      if (!channel && !trimmedTarget) {
        throw new Error(meta.emptyTargetError);
      }
      const upsertPromise = upsertChannel(channelType, {
        name: meta.title,
        enabled: channel ? channel.enabled : true,
        target: trimmedTarget,
        secret: secret.trim() || undefined,
        event_kinds: kinds,
        digest_enabled: digest,
        ignore_bots: ignoreBots,
        receive_daily_digest: dailyDigest,
        receive_weekly_report: weeklyReport,
        receive_monthly_report: monthlyReport,
        quiet_hours_enabled: quietHoursEnabled,
        quiet_hours_start: quietHoursStart.trim(),
        quiet_hours_end: quietHoursEnd.trim(),
        quiet_hours_tz: quietHoursTimezone.trim(),
        repo_pattern: channel?.repo_pattern,
        branch_filter: channel?.branch_filter,
        min_severity: channel?.min_severity,
        incident_tags: incidentTags,
      });

      if (channelType === "telegram") {
        await Promise.all([
          upsertPromise,
          saveSystemSettings({ "chatops.telegram.allowed_user_ids": allowedUserIDs.trim() }),
        ]);
        return;
      }
      await upsertPromise;
    },
    onSuccess: async () => {
      if (!meta) return;
      setSaveError("");
      setSecret("");
      await onSaved(meta.successMessage);
      onClose();
    },
    onError: (err) => {
      const msg = err instanceof Error && err.message ? err.message : toApiError(err).message;
      setSaveError(msg || "保存失败，请检查配置后重试。");
    },
  });

  if (!meta || !channelType) {
    return null;
  }

  const currentChatID = (target.trim() || channel?.target || "").trim();

  return (
    <ConfigurationDrawer
      open={open}
      ariaLabel={`配置 ${meta.title} 渠道`}
      eyebrow="通知渠道配置"
      title={`配置 ${meta.title}`}
      subtitle={channel ? `当前状态：${channel.enabled ? "已启用" : "已停用"}` : "尚未配置，保存后自动启用"}
      bodyKey={`${channelType}-${channel?.id ?? "new"}`}
      dirty={isDirty}
      busy={saveMut.isPending}
      onClose={onClose}
      footer={
        <>
          <button type="button" className="quiet-button" onClick={onClose} disabled={saveMut.isPending}>
            取消
          </button>
          <button
            type="submit"
            form={formId}
            className="primary-button"
            disabled={saveMut.isPending}
          >
            <Save size={14} aria-hidden="true" />
            {saveMut.isPending ? "保存中…" : `保存 ${meta.title}`}
          </button>
        </>
      }
    >
      <form
        id={formId}
        className="notif-drawer-form"
        onSubmit={(event) => {
          event.preventDefault();
          if (!saveMut.isPending) {
            saveMut.mutate();
          }
        }}
      >
        <p className="field-hint">{meta.hint}</p>

        {saveError ? <ErrorAlert title="保存失败" message={saveError} /> : null}

        <section className="notif-drawer-section" aria-label="基础连接配置">
          <h3 className="notif-drawer-section__title">连接与凭据</h3>
          <label className="field--plain">
            <span>
              {meta.targetLabel}
              {channel ? "（留空保留原值）" : ""}
            </span>
            <input
              type="text"
              value={target}
              onChange={(e) => setTarget(e.target.value)}
              onBlur={(e) => setTargetHint(validateChannelTarget(channelType, e.target.value))}
              placeholder={meta.targetPlaceholder}
            />
          </label>
          {targetHint ? (
            <p className="field-hint" role="status">
              {targetHint}
            </p>
          ) : null}

          {meta.showSecret ? (
            <label className="field--plain">
              <span>{meta.secretLabel}</span>
              <input
                type="password"
                value={secret}
                onChange={(e) => setSecret(e.target.value)}
                placeholder={meta.secretPlaceholder}
                autoComplete="off"
              />
            </label>
          ) : null}

          {channelType === "telegram" ? (
            <>
              <label className="field--plain">
                <span>Telegram 操作者 User ID 白名单（Mini App & ChatOps）</span>
                <input
                  type="text"
                  value={allowedUserIDs}
                  onChange={(e) => setAllowedUserIDs(e.target.value)}
                  placeholder="例如：245715998, 123456789（多个用逗号分隔）"
                />
              </label>
              <p className="field-hint">
                留空默认拒绝所有访客；私聊时 Chat ID 即为个人 User ID。
                {/^\d+$/.test(currentChatID) && !allowedUserIDs.includes(currentChatID) ? (
                  <>
                    {" "}
                    <button
                      type="button"
                      className="quiet-button quiet-button--compact"
                      onClick={() =>
                        setAllowedUserIDs((prev) => (prev ? `${prev}, ${currentChatID}` : currentChatID))
                      }
                    >
                      填入 Chat ID ({currentChatID})
                    </button>
                  </>
                ) : null}
              </p>
            </>
          ) : null}
        </section>

        <section className="notif-drawer-section" aria-label="订阅规则配置">
          <h3 className="notif-drawer-section__title">订阅事件类型</h3>
          <div className="channel-kinds__toolbar">
            <button
              className="quiet-button quiet-button--compact"
              type="button"
              onClick={() =>
                setKinds(
                  SUBSCRIBABLE_KINDS.filter((k) => kindGloballyEnabled(settings, k.featureKey)).map(
                    (k) => k.value,
                  ),
                )
              }
            >
              全选
            </button>
            <button className="quiet-button quiet-button--compact" type="button" onClick={() => setKinds([])}>
              清空
            </button>
            <span className="rs-muted">
              已选 {kinds.length} / {SUBSCRIBABLE_KINDS.length}
            </span>
          </div>
          <div className="notif-kinds-grid">
            {SUBSCRIBABLE_KINDS.map((k) => {
              const globalOn = kindGloballyEnabled(settings, k.featureKey);
              return (
                <label
                  key={k.value}
                  className={`channel-kinds__item${!globalOn ? " channel-kinds__item--disabled" : ""}`}
                  title={!globalOn ? "全局功能模块已关闭，此类型不会采集与通知" : undefined}
                >
                  <input
                    type="checkbox"
                    checked={kinds.includes(k.value)}
                    disabled={!globalOn}
                    onChange={(e) =>
                      setKinds(e.target.checked ? [...kinds, k.value] : kinds.filter((v) => v !== k.value))
                    }
                  />
                  <span>{k.label}</span>
                  {!globalOn ? <span className="rs-muted">（关）</span> : null}
                </label>
              );
            })}
          </div>
        </section>

        <section className="notif-drawer-section" aria-label="定期汇总与免打扰">
          <h3 className="notif-drawer-section__title">定期汇总与静默时段</h3>
          <label className="field--checkbox">
            <input
              type="checkbox"
              checked={digest}
              onChange={(e) => {
                const next = e.target.checked;
                setDigest(next);
                if (next && !dailyDigest && !weeklyReport && !monthlyReport) {
                  setDailyDigest(true);
                  setWeeklyReport(true);
                  setMonthlyReport(true);
                }
              }}
            />
            接收定期汇总（日/周/月）
          </label>
          {digest ? (
            <div className="sub-field-group">
              <label className="field--checkbox">
                <input
                  type="checkbox"
                  checked={dailyDigest}
                  onChange={(e) => setDailyDigest(e.target.checked)}
                />
                每日晨报
              </label>
              <label className="field--checkbox">
                <input
                  type="checkbox"
                  checked={weeklyReport}
                  onChange={(e) => setWeeklyReport(e.target.checked)}
                />
                每周质量简报
              </label>
              <label className="field--checkbox">
                <input
                  type="checkbox"
                  checked={monthlyReport}
                  onChange={(e) => setMonthlyReport(e.target.checked)}
                />
                每月大盘综述
              </label>
            </div>
          ) : null}

          <label className="field--checkbox">
            <input
              type="checkbox"
              checked={ignoreBots}
              onChange={(e) => setIgnoreBots(e.target.checked)}
            />
            忽略机器人常规动态（安全告警与 CI 诊断不受影响）
          </label>

          <label className="field--checkbox">
            <input
              type="checkbox"
              checked={quietHoursEnabled}
              onChange={(e) => setQuietHoursEnabled(e.target.checked)}
            />
            开启免打扰静默时段（安全高危告警固定即时发送）
          </label>
          {quietHoursEnabled ? (
            <div className="notif-quiet-row">
              <label className="field--plain">
                <span>起始时间</span>
                <input
                  type="text"
                  value={quietHoursStart}
                  onChange={(e) => setQuietHoursStart(e.target.value)}
                  placeholder="23:00"
                />
              </label>
              <label className="field--plain">
                <span>结束时间</span>
                <input
                  type="text"
                  value={quietHoursEnd}
                  onChange={(e) => setQuietHoursEnd(e.target.value)}
                  placeholder="08:00"
                />
              </label>
              <label className="field--plain">
                <span>时区</span>
                <input
                  type="text"
                  value={quietHoursTimezone}
                  onChange={(e) => setQuietHoursTimezone(e.target.value)}
                  placeholder="Asia/Shanghai"
                />
              </label>
            </div>
          ) : null}

          <IncidentTagSelect
            value={incidentTags}
            onChange={setIncidentTags}
            routingEnabled={routingEnabled}
          />
        </section>

        {channel?.enabled ? (
          <section className="notif-drawer-section" aria-label="测试发送">
            <h3 className="notif-drawer-section__title">测试发送</h3>
            <div className="notif-header-actions">
              <select
                aria-label={`选择 ${meta.title} 测试场景`}
                value={testScenario}
                onChange={(e) => setTestScenario(e.target.value as TestScenario)}
                disabled={testPending}
              >
                <option value="default">默认测试通知</option>
                <option value="security_alert">安全高危告警场景</option>
                <option value="ci_failure">CI 持续集成失败场景</option>
                <option value="periodic_digest">周期性质量简报场景</option>
              </select>
              <button
                type="button"
                className="secondary-button"
                disabled={testPending}
                onClick={() => onTest(channelType, testScenario)}
              >
                <Bell size={14} aria-hidden="true" />
                {testPending ? "发送中…" : "发送测试通知"}
              </button>
            </div>
          </section>
        ) : null}
      </form>
    </ConfigurationDrawer>
  );
}
