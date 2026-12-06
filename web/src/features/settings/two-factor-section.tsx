import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Copy, Shield } from "lucide-react";

import { ApiErrorAlert, ErrorAlert, SemanticStatus } from "../../components/module";
import { ApiError, toApiError } from "../../lib/api/errors";
import {
  disable2FA,
  enable2FA,
  get2FAStatus,
  setup2FA,
  type TwoFactorSetup,
} from "./api";

export function TwoFactorSection() {
  const queryClient = useQueryClient();
  const [setupData, setSetupData] = useState<TwoFactorSetup | null>(null);
  const [verifyCode, setVerifyCode] = useState("");
  const [disablePassword, setDisablePassword] = useState("");
  const [isDisabling, setIsDisabling] = useState(false);
  const [actionMsg, setActionMsg] = useState("");
  const [actionError, setActionError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);

  const statusQuery = useQuery({
    queryKey: ["admin", "2fa-status"],
    queryFn: () => get2FAStatus(),
  });

  const setupMutation = useMutation({
    mutationFn: () => setup2FA(),
    onSuccess: (data) => {
      setSetupData(data);
      setVerifyCode("");
      setActionError(null);
      setActionMsg("");
    },
    onError: (err) => {
      setActionError(toApiError(err).message || "获取两步验证密钥失败");
    },
  });

  const enableMutation = useMutation({
    mutationFn: async () => {
      if (!setupData) {
        throw new ApiError({
          status: 0,
          errorCode: "two_factor_setup_missing",
          message: "两步验证密钥已失效，请重新配置。",
        });
      }
      return enable2FA({ secret: setupData.secret, passcode: verifyCode.trim() });
    },
    onSuccess: () => {
      setActionMsg("二步验证已成功开启！下次登录时将需要动态验证码。");
      setActionError(null);
      setSetupData(null);
      setVerifyCode("");
      void queryClient.invalidateQueries({ queryKey: ["admin", "2fa-status"] });
    },
    onError: (err) => {
      setActionError(toApiError(err).message || "验证码校验失败，请检查后重试");
    },
  });

  const disableMutation = useMutation({
    mutationFn: () => disable2FA({ current_password: disablePassword }),
    onSuccess: () => {
      setActionMsg("二步验证已关闭。");
      setActionError(null);
      setIsDisabling(false);
      setDisablePassword("");
      void queryClient.invalidateQueries({ queryKey: ["admin", "2fa-status"] });
    },
    onError: (err) => {
      setActionError(toApiError(err).message || "关闭二步验证失败，请检查密码");
    },
  });

  const isEnabled = Boolean(statusQuery.data?.enabled);

  function copySecret() {
    if (!setupData?.secret) return;
    if (navigator.clipboard?.writeText) {
      navigator.clipboard
        .writeText(setupData.secret)
        .then(() => {
          setCopied(true);
          setTimeout(() => setCopied(false), 2000);
        })
        .catch(() => {});
    }
  }

  return (
    <section
      className="onboarding-card channel-form rs-settings-security-card"
      aria-labelledby="settings-2fa-title"
    >
      <div className="two-factor-header">
        <h3 id="settings-2fa-title" style={{ display: "flex", alignItems: "center", gap: "0.5rem", margin: 0 }}>
          <Shield size={18} aria-hidden="true" />
          <span>两步验证 (2FA / TOTP)</span>
        </h3>
        {statusQuery.isError ? (
          <SemanticStatus label="状态未知" tone="neutral" />
        ) : isEnabled ? (
          <SemanticStatus label="已开启" tone="success" />
        ) : (
          <SemanticStatus label="未开启" tone="neutral" />
        )}
      </div>

      <p className="field-hint">
        使用 TOTP 动态口令保护管理员账号。开启后，登录除密码外还需输入身份验证器（如 Google Authenticator、1Password、Bitwarden）生成的 6 位动态验证码。
      </p>

      {statusQuery.isError ? (
        <ApiErrorAlert error={statusQuery.error} title="无法读取两步验证状态" />
      ) : (
        <>
          {!isEnabled && !setupData && (
            <div className="rs-settings-actions">
              <button
                className="primary-button primary-button--inline"
                type="button"
                disabled={setupMutation.isPending}
                onClick={() => setupMutation.mutate()}
              >
                {setupMutation.isPending ? "正在生成密钥…" : "配置并开启两步验证"}
              </button>
            </div>
          )}

          {!isEnabled && setupData && (
            <div className="callout">
              <h4 style={{ fontSize: "0.94rem", fontWeight: 700, margin: 0 }}>第 1 步：在验证器中绑定密钥</h4>
              <p className="field-hint" style={{ margin: "6px 0 10px" }}>
                在身份验证器应用中选择「手动添加账号」，并输入以下密钥；或者在支持协议的应用中点击快捷导入：
              </p>

              <div className="two-factor-secret-row">
                <code className="two-factor-secret-code">{setupData.secret}</code>
                <button
                  type="button"
                  className="quiet-button quiet-button--compact"
                  onClick={copySecret}
                  title="复制密钥"
                >
                  {copied ? <Check size={14} aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
                  <span>{copied ? "已复制" : "复制"}</span>
                </button>
                <a href={setupData.otpauth_url} className="quiet-button quiet-button--compact">
                  应用快速唤起绑定
                </a>
              </div>

              <h4 style={{ fontSize: "0.94rem", fontWeight: 700, margin: "14px 0 6px" }}>
                第 2 步：输入 6 位动态验证码完成激活
              </h4>
              <div className="two-factor-verify-row">
                <input
                  size={8}
                  type="text"
                  className="two-factor-code-input"
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  maxLength={6}
                  placeholder="000000"
                  value={verifyCode}
                  onChange={(e) => setVerifyCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && verifyCode.trim().length === 6 && !enableMutation.isPending) {
                      e.preventDefault();
                      enableMutation.mutate();
                    }
                  }}
                />
                <button
                  className="primary-button primary-button--inline"
                  type="button"
                  disabled={enableMutation.isPending || verifyCode.trim().length !== 6}
                  onClick={() => enableMutation.mutate()}
                >
                  {enableMutation.isPending ? "正在校验…" : "确认并开启"}
                </button>
                <button
                  type="button"
                  className="quiet-button"
                  onClick={() => {
                    setSetupData(null);
                    setVerifyCode("");
                    setActionError(null);
                  }}
                >
                  取消
                </button>
              </div>
            </div>
          )}

          {isEnabled && !isDisabling && (
            <div className="two-factor-header">
              <p className="field-hint" style={{ margin: 0 }}>
                若丢失验证器无法登录，可在服务器上运行 <code>reposentinel admin reset-2fa</code> 应急重置。
              </p>
              <button
                className="quiet-button quiet-button--danger"
                type="button"
                onClick={() => {
                  setIsDisabling(true);
                  setActionError(null);
                }}
              >
                关闭两步验证
              </button>
            </div>
          )}

          {isEnabled && isDisabling && (
            <div className="callout">
              <p style={{ margin: "0 0 10px", fontWeight: 600 }}>关闭两步验证需核验当前管理员密码：</p>
              <div className="two-factor-verify-row">
                <input
                  size={24}
                  type="password"
                  placeholder="请输入当前管理员密码"
                  className="sub-field-input"
                  style={{ minHeight: "40px", padding: "0 12px", width: "auto", minWidth: "240px" }}
                  value={disablePassword}
                  onChange={(e) => setDisablePassword(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && disablePassword.trim() && !disableMutation.isPending) {
                      e.preventDefault();
                      disableMutation.mutate();
                    }
                  }}
                />
                <button
                  className="primary-button primary-button--danger primary-button--inline"
                  type="button"
                  disabled={disableMutation.isPending || !disablePassword.trim()}
                  onClick={() => disableMutation.mutate()}
                >
                  {disableMutation.isPending ? "正在关闭…" : "确认关闭"}
                </button>
                <button
                  type="button"
                  className="quiet-button"
                  onClick={() => {
                    setIsDisabling(false);
                    setDisablePassword("");
                    setActionError(null);
                  }}
                >
                  取消
                </button>
              </div>
            </div>
          )}

          {actionMsg ? (
            <p className="success-banner mt-2" role="status">
              {actionMsg}
            </p>
          ) : null}
          {actionError ? (
            <div className="mt-2">
              <ErrorAlert title="操作失败" message={actionError} />
            </div>
          ) : null}
        </>
      )}
    </section>
  );
}
