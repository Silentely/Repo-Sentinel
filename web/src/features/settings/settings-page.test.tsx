import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../lib/api/errors";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ to, children, className }: { to: string; children?: ReactNode; className?: string }) => (
    <a href={to} className={className}>
      {children}
    </a>
  ),
}));

const settingsFixture = {
  "admin.timezone": "Asia/Shanghai",
  "digest.local_time": "08:30",
  "digest.send_empty": true,
  "report.weekly_enabled": true,
  "report.weekly_day": "friday",
  "report.monthly_enabled": false,
  "report.monthly_day": 1,
  "notify.aggregate_window_sec": 120,
  "notify.burst_threshold": 30,
  "notify.burst_window_sec": 300,
  "display.closed_limit": 50,
  "retention.events_days": 60,
  "retention.outbox_days": 15,
  "retention.webhook_deliveries_days": 10,
  "feature.issues": true,
  "feature.pull_requests": true,
  "feature.actions": true,
  "feature.security_alerts": true,
  "feature.stars": true,
  "feature.watches": true,
  "ai.auto_label_enabled": false,
};

let settingsQueryError: Error | null = null;

const { saveSystemSettingsMock, changePasswordMock, get2FAStatusMock } = vi.hoisted(() => ({
  saveSystemSettingsMock: vi.fn(async (_body: Record<string, unknown>) => ({})),
  changePasswordMock: vi.fn(async (_body: { current_password: string; new_password: string }) => undefined),
  get2FAStatusMock: vi.fn(async () => ({ enabled: false })),
}));

vi.mock("./api", () => ({
  settingsQueryOptions: {
    queryKey: ["system-settings"],
    queryFn: async () => {
      if (settingsQueryError) throw settingsQueryError;
      return settingsFixture;
    },
  },
  saveSystemSettings: saveSystemSettingsMock,
  changePassword: changePasswordMock,
  get2FAStatus: get2FAStatusMock,
  setup2FA: vi.fn(async () => ({ secret: "JBSWY3DPEHPK3PXP", otpauth_url: "otpauth://totp/rs" })),
  enable2FA: vi.fn(async () => ({ enabled: true })),
  disable2FA: vi.fn(async () => ({ enabled: false })),
}));

import { SettingsPage } from "./settings-page";

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <SettingsPage />
    </QueryClientProvider>,
  );
}

describe("系统设置页 (features/settings)", () => {
  beforeEach(() => {
    settingsQueryError = null;
    saveSystemSettingsMock.mockReset();
    saveSystemSettingsMock.mockResolvedValue({});
    changePasswordMock.mockReset();
    changePasswordMock.mockResolvedValue(undefined);
    get2FAStatusMock.mockReset();
    get2FAStatusMock.mockResolvedValue({ enabled: false });
  });

  it("渲染统一页头、分组导航以及已迁移模块的兼容跳转入口", async () => {
    renderPage();

    expect(screen.getByRole("heading", { name: "系统设置" })).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "系统设置分组导航" })).toBeInTheDocument();

    const modulesSection = screen.getByRole("region", { name: "模块专属配置入口" });
    expect(within(modulesSection).getByRole("link", { name: /前往仓库管理/ })).toHaveAttribute("href", "/repos");
    expect(within(modulesSection).getByRole("link", { name: /前往 GitHub 配置/ })).toHaveAttribute("href", "/github");
    expect(within(modulesSection).getByRole("link", { name: /前往 AI 审查与配置/ })).toHaveAttribute("href", "/ai");
    expect(within(modulesSection).getByRole("link", { name: /前往通知管理/ })).toHaveAttribute("href", "/notifications");
    expect(within(modulesSection).getByRole("link", { name: /前往 Fork 同步/ })).toHaveAttribute("href", "/fork-sync");
  });

  it("时区失焦即时校验：非法值提示、合法值清除提示", async () => {
    const user = userEvent.setup();
    renderPage();

    const prefsSection = screen.getByRole("region", { name: "运行偏好" });
    const timezoneInput = await within(prefsSection).findByLabelText("管理员时区");
    await waitFor(() => expect(timezoneInput).toHaveValue("Asia/Shanghai"));

    await user.clear(timezoneInput);
    await user.type(timezoneInput, "Mars/Olympus");
    await user.tab();
    expect(await within(prefsSection).findByText(/无法识别的时区/)).toBeInTheDocument();

    await user.clear(timezoneInput);
    await user.type(timezoneInput, "Asia/Shanghai");
    await user.tab();
    await waitFor(() => {
      expect(within(prefsSection).queryByText(/无法识别的时区/)).toBeNull();
    });
  });

  it("保存偏好只提交站点与运行偏好键，不覆盖数据保留与功能开关", async () => {
    const user = userEvent.setup();
    renderPage();

    const prefsSection = screen.getByRole("region", { name: "运行偏好" });
    const timezoneInput = await within(prefsSection).findByLabelText("管理员时区");
    await waitFor(() => expect(timezoneInput).toHaveValue("Asia/Shanghai"));

    await user.click(within(prefsSection).getByRole("button", { name: "保存偏好" }));
    expect(await within(prefsSection).findByText("系统偏好已保存。")).toBeInTheDocument();
    expect(saveSystemSettingsMock).toHaveBeenCalledWith({
      "admin.timezone": "Asia/Shanghai",
      "digest.local_time": "08:30",
      "digest.send_empty": true,
      "report.weekly_enabled": true,
      "report.weekly_day": "friday",
      "report.monthly_enabled": false,
      "report.monthly_day": 1,
      "notify.aggregate_window_sec": 120,
      "notify.burst_threshold": 30,
      "notify.burst_window_sec": 300,
      "display.closed_limit": 50,
      "ai.auto_label_enabled": false,
    });
  });

  it("保存数据保留策略只提交 retention.* 键", async () => {
    const user = userEvent.setup();
    renderPage();

    const retentionSection = screen.getByRole("region", { name: "数据保留与清理" });
    const eventsInput = await within(retentionSection).findByLabelText("事件保留天数");
    await waitFor(() => expect(eventsInput).toHaveValue(60));

    await user.click(within(retentionSection).getByRole("button", { name: "保存保留策略" }));
    expect(await within(retentionSection).findByText("数据保留策略已保存。")).toBeInTheDocument();
    expect(saveSystemSettingsMock).toHaveBeenCalledWith({
      "retention.events_days": 60,
      "retention.outbox_days": 15,
      "retention.webhook_deliveries_days": 10,
    });
  });

  it("保存全局功能开关只提交 feature.* 键", async () => {
    const user = userEvent.setup();
    renderPage();

    const featuresSection = screen.getByRole("region", { name: "功能模块开关" });
    const issuesToggle = await within(featuresSection).findByRole("checkbox", { name: "Issues" });
    expect(issuesToggle).toBeChecked();

    await user.click(issuesToggle);
    await user.click(within(featuresSection).getByRole("button", { name: "保存开关" }));

    expect(await within(featuresSection).findByText("功能模块开关已保存。")).toBeInTheDocument();
    expect(saveSystemSettingsMock).toHaveBeenCalledWith({
      "feature.issues": false,
      "feature.pull_requests": true,
      "feature.actions": true,
      "feature.security_alerts": true,
      "feature.stars": true,
      "feature.watches": true,
    });
  });

  it("保存失败时展示错误提示并保留用户输入", async () => {
    const user = userEvent.setup();
    saveSystemSettingsMock.mockRejectedValueOnce(
      new ApiError({ status: 503, errorCode: "service_unavailable", message: "后端暂不可用" }),
    );
    renderPage();

    const prefsSection = screen.getByRole("region", { name: "运行偏好" });
    const timezoneInput = await within(prefsSection).findByLabelText("管理员时区");
    await waitFor(() => expect(timezoneInput).toHaveValue("Asia/Shanghai"));

    await user.clear(timezoneInput);
    await user.type(timezoneInput, "America/New_York");
    await user.click(within(prefsSection).getByRole("button", { name: "保存偏好" }));

    expect(await within(prefsSection).findByRole("alert")).toHaveTextContent("后端暂不可用");
    expect(timezoneInput).toHaveValue("America/New_York");
  });

  it("修改密码校验长度与一致性，提交成功后清空输入框", async () => {
    const user = userEvent.setup();
    renderPage();

    const passwordSection = screen.getByRole("region", { name: "修改管理员密码" });
    await user.type(within(passwordSection).getByLabelText("当前密码"), "old-password-123");
    await user.type(within(passwordSection).getByLabelText("新密码（至少 12 个字符）"), "short");
    await user.type(within(passwordSection).getByLabelText("确认新密码"), "short");
    await user.click(within(passwordSection).getByRole("button", { name: "更新密码" }));

    expect(await within(passwordSection).findByRole("alert")).toHaveTextContent("至少需要 12 个");
    expect(changePasswordMock).not.toHaveBeenCalled();

    await user.clear(within(passwordSection).getByLabelText("新密码（至少 12 个字符）"));
    await user.type(within(passwordSection).getByLabelText("新密码（至少 12 个字符）"), "new-strong-password-2026");
    await user.clear(within(passwordSection).getByLabelText("确认新密码"));
    await user.type(within(passwordSection).getByLabelText("确认新密码"), "new-strong-password-2026");
    await user.click(within(passwordSection).getByRole("button", { name: "更新密码" }));

    expect(await within(passwordSection).findByText(/密码已更新/)).toBeInTheDocument();
    expect(changePasswordMock).toHaveBeenCalledWith({
      current_password: "old-password-123",
      new_password: "new-strong-password-2026",
    });
  });

  it("设置读取失败时展示错误提示", async () => {
    settingsQueryError = new Error("503 service unavailable");
    renderPage();

    expect(await screen.findByText("无法加载系统设置")).toBeInTheDocument();
  });

  it("保存成功后 1.8s 内重试失败会清除旧的成功态并展示错误", async () => {
    const user = userEvent.setup();
    renderPage();

    const prefsSection = screen.getByRole("region", { name: "运行偏好" });
    const timezoneInput = await within(prefsSection).findByLabelText("管理员时区");
    await waitFor(() => expect(timezoneInput).toHaveValue("Asia/Shanghai"));

    const saveBtn = within(prefsSection).getByRole("button", { name: "保存偏好" });
    await user.click(saveBtn);
    await waitFor(() => {
      expect(within(prefsSection).getByRole("button", { name: "已保存" })).toHaveAttribute(
        "data-status",
        "success",
      );
    });

    saveSystemSettingsMock.mockRejectedValueOnce(
      new ApiError({ status: 500, errorCode: "internal_error", message: "保存冲突" }),
    );
    await user.click(within(prefsSection).getByRole("button", { name: "已保存" }));

    expect(await within(prefsSection).findByRole("alert")).toHaveTextContent("保存冲突");
    const retriedBtn = within(prefsSection).getByRole("button", { name: "保存偏好" });
    expect(retriedBtn).toHaveAttribute("data-status", "idle");
    expect(within(prefsSection).queryByRole("button", { name: "已保存" })).toBeNull();
  });
});
