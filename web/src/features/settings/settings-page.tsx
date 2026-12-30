import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { AnimatePresence, motion } from "motion/react";
import {
  ArrowRight,
  Bell,
  Database,
  FolderGit2,
  GitBranch,
  GitFork,
  KeyRound,
  Settings,
  Shield,
  SlidersHorizontal,
  Sparkles,
  ToggleRight,
} from "lucide-react";

import {
  ActionFeedbackButton,
  MotionSwitch,
  type ActionButtonStatus,
} from "../../components/motion";
import {
  ApiErrorAlert,
  ErrorAlert,
  ModulePageHeader,
  ModuleStatusIndicator,
  SettingsSection,
} from "../../components/module";
import { toApiError } from "../../lib/api/errors";
import { BEZIER_TUPLES } from "../../lib/motion";
import { useAutoDismiss } from "../../lib/use-auto-dismiss";
import { NumberField } from "../monitor/number-field";
import {
  changePassword,
  saveSystemSettings,
  settingsQueryOptions,
  type SystemSettings,
} from "./api";
import { TwoFactorSection } from "./two-factor-section";
import "./settings.css";

interface SettingsFormState {
  timezone: string;
  digestTime: string;
  digestEmpty: boolean;
  reportWeekly: boolean;
  reportWeeklyDay: string;
  reportMonthly: boolean;
  reportMonthlyDay: number;
  aggregateSec: number;
  burstThreshold: number;
  burstWindowSec: number;
  closedDisplayLimit: number;
  retentionEventsDays: number;
  retentionOutboxDays: number;
  retentionDeliveriesDays: number;
  featureIssues: boolean;
  featurePRs: boolean;
  featureActions: boolean;
  featureAlerts: boolean;
  featureStars: boolean;
  featureWatches: boolean;
  aiAutoLabel: boolean;
}

const WEEKLY_DAYS = [
  { value: "monday", label: "周一" },
  { value: "tuesday", label: "周二" },
  { value: "wednesday", label: "周三" },
  { value: "thursday", label: "周四" },
  { value: "friday", label: "周五" },
  { value: "saturday", label: "周六" },
  { value: "sunday", label: "周日" },
] as const;

const MODULE_LINKS = [
  {
    to: "/repos" as const,
    title: "仓库管理与基线对账",
    description: "管理仓库监控开关、外部公开仓库、基线放行与批量对账操作。",
    action: "前往仓库管理",
    icon: FolderGit2,
  },
  {
    to: "/github" as const,
    title: "GitHub App 与作用域",
    description: "管理 Installation 授权、个人与组织值守作用域隔离及历史数据治理。",
    action: "前往 GitHub 配置",
    icon: GitBranch,
  },
  {
    to: "/ai" as const,
    title: "AI 审查与决策引擎",
    description: "配置大模型端点与密钥、AI 审查策略开关、Jev 预算熔断与审查历史。",
    action: "前往 AI 审查与配置",
    icon: Sparkles,
  },
  {
    to: "/notifications" as const,
    title: "通知渠道与订阅规则",
    description: "配置 Telegram、飞书、Slack、Webhook 渠道、订阅事件过滤与投递重试。",
    action: "前往通知管理",
    icon: Bell,
  },
  {
    to: "/fork-sync" as const,
    title: "Fork 上游同步策略",
    description: "配置 Fork 定时同步周期、并发 Worker、默认策略与分支映射规则。",
    action: "前往 Fork 同步",
    icon: GitFork,
  },
];

function formFromSettings(data: SystemSettings | undefined): SettingsFormState {
  return {
    timezone: String(data?.["admin.timezone"] ?? "UTC"),
    digestTime: String(data?.["digest.local_time"] ?? "09:00"),
    digestEmpty: Boolean(data?.["digest.send_empty"]),
    reportWeekly: Boolean(data?.["report.weekly_enabled"]),
    reportWeeklyDay: String(data?.["report.weekly_day"] ?? "monday"),
    reportMonthly: Boolean(data?.["report.monthly_enabled"]),
    reportMonthlyDay: Number(data?.["report.monthly_day"] ?? 1),
    aggregateSec: Number(data?.["notify.aggregate_window_sec"] ?? 60),
    burstThreshold: Number(data?.["notify.burst_threshold"] ?? 15),
    burstWindowSec: Number(data?.["notify.burst_window_sec"] ?? 300),
    closedDisplayLimit: Number(data?.["display.closed_limit"] ?? 20),
    retentionEventsDays: Number(data?.["retention.events_days"] ?? 90),
    retentionOutboxDays: Number(data?.["retention.outbox_days"] ?? 30),
    retentionDeliveriesDays: Number(data?.["retention.webhook_deliveries_days"] ?? 30),
    featureIssues: data?.["feature.issues"] !== false,
    featurePRs: data?.["feature.pull_requests"] !== false,
    featureActions: data?.["feature.actions"] !== false,
    featureAlerts: data?.["feature.security_alerts"] !== false,
    featureStars: data?.["feature.stars"] !== false,
    featureWatches: data?.["feature.watches"] !== false,
    aiAutoLabel: Boolean(data?.["ai.auto_label_enabled"]),
  };
}

function generalPrefsBody(form: SettingsFormState): SystemSettings {
  return {
    "admin.timezone": form.timezone.trim() || "UTC",
    "digest.local_time": form.digestTime.trim() || "09:00",
    "digest.send_empty": form.digestEmpty,
    "report.weekly_enabled": form.reportWeekly,
    "report.weekly_day": form.reportWeeklyDay.trim().toLowerCase() || "monday",
    "report.monthly_enabled": form.reportMonthly,
    "report.monthly_day": form.reportMonthlyDay,
    "notify.aggregate_window_sec": form.aggregateSec,
    "notify.burst_threshold": form.burstThreshold,
    "notify.burst_window_sec": form.burstWindowSec,
    "display.closed_limit": form.closedDisplayLimit,
    "ai.auto_label_enabled": form.aiAutoLabel,
  };
}

function retentionBody(form: SettingsFormState): SystemSettings {
  return {
    "retention.events_days": form.retentionEventsDays,
    "retention.outbox_days": form.retentionOutboxDays,
    "retention.webhook_deliveries_days": form.retentionDeliveriesDays,
  };
}

function featuresBody(form: SettingsFormState): SystemSettings {
  return {
    "feature.issues": form.featureIssues,
    "feature.pull_requests": form.featurePRs,
    "feature.actions": form.featureActions,
    "feature.security_alerts": form.featureAlerts,
    "feature.stars": form.featureStars,
    "feature.watches": form.featureWatches,
  };
}

function useSettingsForm(data: SystemSettings | undefined) {
  const [form, setForm] = useState<SettingsFormState>(() => formFromSettings(undefined));
  const hydratedRef = useRef(false);

  useEffect(() => {
    if (!data || hydratedRef.current) return;
    hydratedRef.current = true;
    setForm(formFromSettings(data));
  }, [data]);

  const set = <K extends keyof SettingsFormState>(key: K, value: SettingsFormState[K]) => {
    setForm((prev) => ({ ...prev, [key]: value }));
  };

  return { form, set };
}

export function SettingsPage() {
  const queryClient = useQueryClient();
  const settings = useQuery(settingsQueryOptions);
  const { form, set } = useSettingsForm(settings.data);

  const [timezoneHint, setTimezoneHint] = useState("");
  const validateTimezone = (value: string) => {
    const v = value.trim();
    if (v === "") {
      setTimezoneHint("时区为空将回退 UTC。");
      return;
    }
    try {
      new Intl.DateTimeFormat("en-US", { timeZone: v }).format();
      setTimezoneHint("");
    } catch {
      setTimezoneHint("无法识别的时区，请使用 IANA 名称（如 Asia/Shanghai）。");
    }
  };

  const [prefsMsg, setPrefsMsg] = useAutoDismiss();
  const [retentionMsg, setRetentionMsg] = useAutoDismiss();
  const [featuresMsg, setFeaturesMsg] = useAutoDismiss();
  const [passwordMsg, setPasswordMsg] = useAutoDismiss();

  const [prefsError, setPrefsError] = useState<string | null>(null);
  const [retentionError, setRetentionError] = useState<string | null>(null);
  const [featuresError, setFeaturesError] = useState<string | null>(null);
  const [passwordError, setPasswordError] = useState<string>();
  const [savingSection, setSavingSection] = useState<"prefs" | "retention" | "features" | null>(null);
  const [savedSection, setSavedSection] = useState<"prefs" | "retention" | "features" | null>(null);
  const savedTimerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (savedTimerRef.current !== null) {
        window.clearTimeout(savedTimerRef.current);
      }
    };
  }, []);

  const buttonStatusFor = (section: "prefs" | "retention" | "features"): ActionButtonStatus => {
    if (savingSection === section && saveSettings.isPending) return "pending";
    if (savedSection === section) return "success";
    return "idle";
  };

  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");

  const saveSettings = useMutation({
    mutationFn: (body: SystemSettings) => saveSystemSettings(body),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["system-settings"] });
    },
    onSettled: () => {
      setSavingSection(null);
    },
  });

  function submitSection(section: "prefs" | "retention" | "features") {
    const config = {
      prefs: {
        body: generalPrefsBody(form),
        setMsg: setPrefsMsg,
        setErr: setPrefsError,
        successText: "系统偏好已保存。",
      },
      retention: {
        body: retentionBody(form),
        setMsg: setRetentionMsg,
        setErr: setRetentionError,
        successText: "数据保留策略已保存。",
      },
      features: {
        body: featuresBody(form),
        setMsg: setFeaturesMsg,
        setErr: setFeaturesError,
        successText: "功能模块开关已保存。",
      },
    }[section];

    config.setMsg("");
    config.setErr(null);
    if (savedSection === section) {
      setSavedSection(null);
      if (savedTimerRef.current !== null) {
        window.clearTimeout(savedTimerRef.current);
        savedTimerRef.current = null;
      }
    }
    setSavingSection(section);

    saveSettings.mutate(config.body, {
      onSuccess: () => {
        config.setMsg(config.successText);
        setSavedSection(section);
        if (savedTimerRef.current !== null) {
          window.clearTimeout(savedTimerRef.current);
        }
        savedTimerRef.current = window.setTimeout(() => {
          setSavedSection((prev) => (prev === section ? null : prev));
          savedTimerRef.current = null;
        }, 1800);
      },
      onError: (err) => {
        setSavedSection((prev) => (prev === section ? null : prev));
        config.setErr(toApiError(err).message || "保存失败");
      },
    });
  }

  const savePassword = useMutation({
    mutationFn: () => changePassword({ current_password: currentPassword, new_password: newPassword }),
    onSuccess: () => {
      setPasswordMsg("密码已更新，其它会话将失效，请使用新密码登录。");
      setPasswordError(undefined);
      setCurrentPassword("");
      setNewPassword("");
      setConfirmPassword("");
    },
    onError: (error) => {
      setPasswordMsg("");
      setPasswordError(toApiError(error).message);
    },
  });

  function submitPassword() {
    setPasswordMsg("");
    setPasswordError(undefined);
    if (!currentPassword.trim()) {
      setPasswordError("请输入当前密码。");
      return;
    }
    if (Array.from(newPassword).length < 12) {
      setPasswordError("新密码至少需要 12 个 Unicode 字符。");
      return;
    }
    if (newPassword !== confirmPassword) {
      setPasswordError("两次输入的新密码不一致。");
      return;
    }
    savePassword.mutate();
  }

  const enabledFeatureCount = [
    form.featureIssues,
    form.featurePRs,
    form.featureActions,
    form.featureAlerts,
    form.featureStars,
    form.featureWatches,
  ].filter(Boolean).length;

  return (
    <div className="rs-module rs-stack">
      <ModulePageHeader
        icon={<Settings size={20} aria-hidden="true" />}
        title="系统设置"
        actions={
          <ModuleStatusIndicator
            active={!settings.isError}
            label={
              settings.isLoading
                ? "正在同步配置…"
                : settings.isError
                  ? "配置读取异常"
                  : `时区 ${form.timezone || "UTC"} · 已启 ${enabledFeatureCount}/6 模块`
            }
          />
        }
      />

      <nav className="rs-settings-nav" aria-label="系统设置分组导航">
        <a className="rs-settings-nav__link" href="#settings-general">
          <SlidersHorizontal size={15} aria-hidden="true" />
          <span>站点与运行偏好</span>
        </a>
        <a className="rs-settings-nav__link" href="#settings-retention">
          <Database size={15} aria-hidden="true" />
          <span>数据保留与清理</span>
        </a>
        <a className="rs-settings-nav__link" href="#settings-features">
          <ToggleRight size={15} aria-hidden="true" />
          <span>全局功能开关</span>
        </a>
        <a className="rs-settings-nav__link" href="#settings-security">
          <Shield size={15} aria-hidden="true" />
          <span>账号与安全</span>
        </a>
        <a className="rs-settings-nav__link" href="#settings-modules">
          <ArrowRight size={15} aria-hidden="true" />
          <span>模块专属配置</span>
        </a>
      </nav>

      {settings.isError ? <ApiErrorAlert error={settings.error} title="无法加载系统设置" /> : null}

      <section id="settings-general" className="rs-settings-anchor" aria-labelledby="settings-prefs-title">
        <SettingsSection legend="站点与运行偏好">
          <h2 id="settings-prefs-title" className="sr-only">
            运行偏好
          </h2>
          <p className="field-hint">
            配置管理员时区、每日与定期简报时间及通知聚合防刷屏窗口，用于合并短时事件并防范高频通知风暴。
          </p>

          <div className="form-grid rs-settings-grid">
            <label className="field--plain rs-settings-field">
              <span>管理员时区</span>
              <input
                size={16}
                value={form.timezone}
                disabled={settings.isLoading}
                onChange={(e) => set("timezone", e.target.value)}
                onBlur={(e) => validateTimezone(e.target.value)}
                placeholder="UTC 或 Asia/Shanghai"
              />
            </label>
            <label className="field--plain rs-settings-field">
              <span>每日摘要本地时间</span>
              <input
                size={6}
                value={form.digestTime}
                disabled={settings.isLoading}
                onChange={(e) => set("digestTime", e.target.value)}
                placeholder="09:00"
              />
            </label>
            <label className="field--plain rs-settings-field">
              <span>已关闭/已忽略显示数量</span>
              <NumberField
                min={1}
                max={200}
                integer
                disabled={settings.isLoading}
                value={form.closedDisplayLimit}
                onChange={(v) => set("closedDisplayLimit", v)}
              />
            </label>
            <label className="field--plain rs-settings-field">
              <span>通知聚合窗口（秒）</span>
              <NumberField
                min={1}
                max={86400}
                integer
                disabled={settings.isLoading}
                value={form.aggregateSec}
                onChange={(v) => set("aggregateSec", v)}
              />
            </label>
            <label className="field--plain rs-settings-field">
              <span>超频阈值</span>
              <NumberField
                min={1}
                integer
                disabled={settings.isLoading}
                value={form.burstThreshold}
                onChange={(v) => set("burstThreshold", v)}
              />
            </label>
            <label className="field--plain rs-settings-field">
              <span>超频窗口（秒）</span>
              <NumberField
                min={1}
                max={86400}
                integer
                disabled={settings.isLoading}
                value={form.burstWindowSec}
                onChange={(v) => set("burstWindowSec", v)}
              />
            </label>
          </div>

          {timezoneHint ? (
            <p className="field-hint" role="status">
              {timezoneHint}
            </p>
          ) : null}

          <p className="field-hint">
            防刷屏保护：短时事件数超过阈值时自动聚合并降级为简报推送。
          </p>

          <div className="rs-stack">
            <MotionSwitch
              className="rs-settings-switch"
              checked={form.digestEmpty}
              disabled={settings.isLoading}
              onChange={(checked) => set("digestEmpty", checked)}
              label="无事件时仍发送空摘要"
            />
            <MotionSwitch
              className="rs-settings-switch"
              checked={form.aiAutoLabel}
              disabled={settings.isLoading}
              onChange={(checked) => set("aiAutoLabel", checked)}
              label="Issue AI 智能白名单打标（分诊有效时自动同步 GitHub 标签）"
            />

            <div className="report-schedule">
              <MotionSwitch
                className="rs-settings-switch"
                checked={form.reportWeekly}
                disabled={settings.isLoading}
                onChange={(checked) => set("reportWeekly", checked)}
                label="启用每周报告"
              />
              <AnimatePresence initial={false}>
                {form.reportWeekly ? (
                  <motion.div
                    key="weekly-subfields"
                    className="sub-field-group rs-settings-subfields"
                    initial={{ height: 0, opacity: 0 }}
                    animate={{ height: "auto", opacity: 1 }}
                    exit={{ height: 0, opacity: 0 }}
                    transition={{ duration: 0.2, ease: BEZIER_TUPLES.enter }}
                    style={{ overflow: "hidden" }}
                  >
                    <label className="field--plain rs-settings-field" style={{ margin: 0 }}>
                      <span>每周发送日</span>
                      <select
                        value={form.reportWeeklyDay}
                        disabled={settings.isLoading}
                        onChange={(e) => set("reportWeeklyDay", e.target.value)}
                      >
                        {WEEKLY_DAYS.map((d) => (
                          <option key={d.value} value={d.value}>
                            {d.label}
                          </option>
                        ))}
                      </select>
                    </label>
                  </motion.div>
                ) : null}
              </AnimatePresence>

              <MotionSwitch
                className="rs-settings-switch"
                checked={form.reportMonthly}
                disabled={settings.isLoading}
                onChange={(checked) => set("reportMonthly", checked)}
                label="启用每月报告"
              />
              <AnimatePresence initial={false}>
                {form.reportMonthly ? (
                  <motion.div
                    key="monthly-subfields"
                    className="sub-field-group rs-settings-subfields"
                    initial={{ height: 0, opacity: 0 }}
                    animate={{ height: "auto", opacity: 1 }}
                    exit={{ height: 0, opacity: 0 }}
                    transition={{ duration: 0.2, ease: BEZIER_TUPLES.enter }}
                    style={{ overflow: "hidden" }}
                  >
                    <label className="field--plain rs-settings-field" style={{ margin: 0 }}>
                      <span>每月发送日</span>
                      <NumberField
                        min={1}
                        max={28}
                        integer
                        disabled={settings.isLoading}
                        value={form.reportMonthlyDay}
                        onChange={(v) => set("reportMonthlyDay", v)}
                      />
                    </label>
                  </motion.div>
                ) : null}
              </AnimatePresence>
              <p className="field-hint">
                定期汇总沿用每日简报时间推送；启用 AI 引擎后由模型提炼重点动态，未开启时采用结构化模板。
              </p>
            </div>
          </div>

          <div className="rs-settings-actions">
            <ActionFeedbackButton
              className="primary-button primary-button--inline"
              status={buttonStatusFor("prefs")}
              idleLabel="保存偏好"
              pendingLabel="保存中…"
              successLabel="已保存"
              disabled={saveSettings.isPending || settings.isLoading}
              onClick={() => submitSection("prefs")}
            />
          </div>
          {prefsMsg ? (
            <p className="success-banner" role="status">
              {prefsMsg}
            </p>
          ) : null}
          {prefsError ? <ErrorAlert title="保存失败" message={prefsError} /> : null}
        </SettingsSection>
      </section>

      <section id="settings-retention" className="rs-settings-anchor" aria-labelledby="settings-retention-title">
        <SettingsSection legend="数据保留与清理">
          <h2 id="settings-retention-title" className="sr-only">
            数据保留与清理
          </h2>
          <p className="field-hint">
            配置事件记录、通知投递历史及 Webhook Delivery 的自动清理周期。设为 0 表示永久保留，不触发自动清理。
          </p>

          <div className="form-grid rs-settings-grid rs-settings-grid--narrow">
            <label className="field--plain rs-settings-field">
              <span>事件保留天数</span>
              <NumberField
                min={0}
                max={3650}
                integer
                disabled={settings.isLoading}
                value={form.retentionEventsDays}
                onChange={(v) => set("retentionEventsDays", v)}
              />
            </label>
            <label className="field--plain rs-settings-field">
              <span>投递记录保留天数</span>
              <NumberField
                min={0}
                max={3650}
                integer
                disabled={settings.isLoading}
                value={form.retentionOutboxDays}
                onChange={(v) => set("retentionOutboxDays", v)}
              />
            </label>
            <label className="field--plain rs-settings-field">
              <span>Webhook Delivery 保留天数</span>
              <NumberField
                min={0}
                max={3650}
                integer
                disabled={settings.isLoading}
                value={form.retentionDeliveriesDays}
                onChange={(v) => set("retentionDeliveriesDays", v)}
              />
            </label>
          </div>

          <div className="rs-settings-actions">
            <ActionFeedbackButton
              className="primary-button primary-button--inline"
              status={buttonStatusFor("retention")}
              idleLabel="保存保留策略"
              pendingLabel="保存中…"
              successLabel="已保存"
              disabled={saveSettings.isPending || settings.isLoading}
              onClick={() => submitSection("retention")}
            />
          </div>
          {retentionMsg ? (
            <p className="success-banner" role="status">
              {retentionMsg}
            </p>
          ) : null}
          {retentionError ? <ErrorAlert title="保存失败" message={retentionError} /> : null}
        </SettingsSection>
      </section>

      <section id="settings-features" className="rs-settings-anchor" aria-labelledby="settings-features-title">
        <SettingsSection legend="全局功能开关">
          <h2 id="settings-features-title" className="sr-only">
            功能模块开关
          </h2>
          <p className="field-hint">
            全局功能总开关。停用模块将收起对应导航并暂停事件采集与告警推送；各账户与仓库的已有配置仍将完整保留。
          </p>

          <div className="rs-settings-switch-grid">
            <MotionSwitch
              className="rs-settings-switch"
              checked={form.featureIssues}
              disabled={settings.isLoading}
              onChange={(checked) => set("featureIssues", checked)}
              label="Issues"
            />
            <MotionSwitch
              className="rs-settings-switch"
              checked={form.featurePRs}
              disabled={settings.isLoading}
              onChange={(checked) => set("featurePRs", checked)}
              label="Pull Requests"
            />
            <MotionSwitch
              className="rs-settings-switch"
              checked={form.featureActions}
              disabled={settings.isLoading}
              onChange={(checked) => set("featureActions", checked)}
              label="Actions"
            />
            <MotionSwitch
              className="rs-settings-switch"
              checked={form.featureAlerts}
              disabled={settings.isLoading}
              onChange={(checked) => set("featureAlerts", checked)}
              label="安全告警"
            />
            <MotionSwitch
              className="rs-settings-switch"
              checked={form.featureStars}
              disabled={settings.isLoading}
              onChange={(checked) => set("featureStars", checked)}
              label="Star 事件"
            />
            <MotionSwitch
              className="rs-settings-switch"
              checked={form.featureWatches}
              disabled={settings.isLoading}
              onChange={(checked) => set("featureWatches", checked)}
              label="Watch 事件"
            />
          </div>

          <div className="rs-settings-actions">
            <ActionFeedbackButton
              className="primary-button primary-button--inline"
              status={buttonStatusFor("features")}
              idleLabel="保存开关"
              pendingLabel="保存中…"
              successLabel="已保存"
              disabled={saveSettings.isPending || settings.isLoading}
              onClick={() => submitSection("features")}
            />
          </div>
          {featuresMsg ? (
            <p className="success-banner" role="status">
              {featuresMsg}
            </p>
          ) : null}
          {featuresError ? <ErrorAlert title="保存失败" message={featuresError} /> : null}
        </SettingsSection>
      </section>

      <section id="settings-security" className="rs-settings-anchor" aria-labelledby="settings-security-title">
        <SettingsSection legend="账号与安全">
          <h2 id="settings-security-title" className="sr-only">
            账号与安全
          </h2>
          <div className="rs-settings-security-grid">
            <section
              className="onboarding-card channel-form rs-settings-security-card"
              aria-labelledby="settings-password-title"
            >
              <h3 id="settings-password-title" style={{ display: "flex", alignItems: "center", gap: "0.5rem", margin: 0 }}>
                <KeyRound size={18} aria-hidden="true" />
                <span>修改管理员密码</span>
              </h3>
              <p className="field-hint">
                密码更新后其他已登录会话将自动失效。若遗失密码，可登录服务器执行{" "}
                <code>reposentinel admin reset-password --password-stdin</code> 快速重置。
              </p>
              <label className="field--plain rs-settings-field">
                <span>当前密码</span>
                <input
                  size={24}
                  type="password"
                  autoComplete="current-password"
                  value={currentPassword}
                  onChange={(e) => setCurrentPassword(e.target.value)}
                />
              </label>
              <label className="field--plain rs-settings-field">
                <span>新密码（至少 12 个字符）</span>
                <input
                  size={24}
                  type="password"
                  autoComplete="new-password"
                  value={newPassword}
                  onChange={(e) => setNewPassword(e.target.value)}
                />
              </label>
              <label className="field--plain rs-settings-field">
                <span>确认新密码</span>
                <input
                  size={24}
                  type="password"
                  autoComplete="new-password"
                  value={confirmPassword}
                  onChange={(e) => setConfirmPassword(e.target.value)}
                />
              </label>
              <div className="rs-settings-actions">
                <button
                  className="primary-button primary-button--inline"
                  type="button"
                  disabled={savePassword.isPending || !currentPassword || !newPassword}
                  onClick={submitPassword}
                >
                  {savePassword.isPending ? "更新中…" : "更新密码"}
                </button>
              </div>
              {passwordMsg ? (
                <p className="success-banner" role="status">
                  {passwordMsg}
                </p>
              ) : null}
              {passwordError ? <ErrorAlert title="无法修改密码" message={passwordError} /> : null}
            </section>

            <TwoFactorSection />
          </div>
        </SettingsSection>
      </section>

      <section id="settings-modules" className="rs-settings-anchor" aria-labelledby="settings-modules-title">
        <SettingsSection legend="模块专属配置入口">
          <h2 id="settings-modules-title" className="sr-only">
            模块专属配置入口
          </h2>
          <p className="field-hint">
            以下业务模块配置已按领域拆分至各自独立页面管理，原有配置与 API 契约均完整保留。
          </p>
          <div className="rs-settings-module-grid">
            {MODULE_LINKS.map((item) => {
              const Icon = item.icon;
              return (
                <article key={item.to} className="rs-settings-module-card">
                  <div className="rs-stack" style={{ gap: "0.45rem" }}>
                    <div className="rs-settings-module-card__head">
                      <h3 className="rs-settings-module-card__title">
                        <Icon size={16} aria-hidden="true" />
                        <span>{item.title}</span>
                      </h3>
                    </div>
                    <p className="rs-settings-module-card__desc">{item.description}</p>
                  </div>
                  <Link to={item.to} className="quiet-button quiet-button--compact rs-settings-module-card__link">
                    <span>{item.action}</span>
                    <ArrowRight size={14} aria-hidden="true" />
                  </Link>
                </article>
              );
            })}
          </div>
        </SettingsSection>
      </section>
    </div>
  );
}
