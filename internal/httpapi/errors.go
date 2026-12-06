package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/oklog/ulid/v2"

	"github.com/Silentely/Repo-Sentinel/internal/auth"
	"github.com/Silentely/Repo-Sentinel/internal/notify"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

const (
	errorCodeUnauthorized       = "unauthorized"
	errorCodeForbidden          = "forbidden"
	errorCodeInvalidCredentials = "invalid_credentials"
	errorCodeRateLimited        = "rate_limited"
	errorCodeValidationFailed   = "validation_failed"
	errorCodeNotFound           = "not_found"
	errorCodeConflict           = "conflict"
	errorCodeCSRFFailed         = "csrf_failed"
	errorCodeInternal           = "internal_error"
	// service_unavailable 表示「依赖未装配/不可用」（如 Store 缺失）：
	// 与 internal_error（处理过程异常）区分，前端可据此提示服务端状态而非重试。
	errorCodeServiceUnavailable = "service_unavailable"

	// 业务错误码集中在此定义：处理器与 apiErrorMessage 引用同一常量，
	// 新增错误码只需补一处声明与一处文案。
	errorCodeWebhookNotConfigured   = "webhook_not_configured"
	errorCodeInvalidSignature       = "invalid_signature"
	errorCodeReconcileUnavailable   = "reconcile_unavailable"
	errorCodeEncryptionUnavailable  = "encryption_unavailable"
	errorCodeTOTPConfigUnreadable   = "totp_config_unreadable"
	errorCodeExternalRepoLimit      = "external_repo_limit"
	errorCodeRepositoryTypeConflict = "repository_type_conflict"
	errorCodeGitHubFieldLocked      = "github_field_locked"
	errorCodeGitHubAppNotConfigured = "github_app_not_configured"
	errorCodeGitHubNoInstallation   = "github_no_installation"
	errorCodeReconcileInProgress    = "reconcile_in_progress"
	errorCodeAIFieldLocked          = "ai_field_locked"
	errorCodeAIReloadFailed         = "ai_runtime_reload_failed"
	errorCodeAIReviewNotEnabled     = "ai_review_not_enabled"
	errorCodeAIReviewInProgress     = "ai_review_in_progress"
	errorCodeAITriageNotEnabled     = "ai_triage_not_enabled"
	errorCodeAITriageInProgress     = "ai_triage_in_progress"
	errorCodeJevTestFailed          = "jev_test_failed"
	errorCodeMethodNotAllowed       = "method_not_allowed"

	// loginRetryAfterSeconds 登录限流响应的 Retry-After 秒数。
	loginRetryAfterSeconds = "12"
)

type apiErrorResponse struct {
	ErrorCode string         `json:"error_code"`
	Message   string         `json:"message"`
	Details   map[string]any `json:"details,omitempty"`
}

// appendAudit 落一条审计日志。写失败不影响主流程结论（2FA 开关、仓库删除等业务已成功），
// 但必须 Warn 留痕：静默丢弃会让「谁在何时做了什么」在审计表里凭空消失且无从排查。
func (s *server) appendAudit(ctx context.Context, entry store.AuditLog) {
	if s.dependencies.Store == nil {
		return
	}
	if strings.TrimSpace(entry.ID) == "" {
		entry.ID = ulid.Make().String()
	}
	if len(entry.MetadataJSON) > 0 {
		entry.MetadataJSON = []byte(notify.RedactSensitiveSecrets(string(entry.MetadataJSON)))
	}
	if _, err := s.dependencies.Store.Audits().Append(ctx, entry); err != nil {
		s.dependencies.Logger.Warn("audit log append failed",
			"error_code", "audit_append_failed",
			"action", entry.Action,
			"target_type", entry.TargetType,
			"target_id", entry.TargetID,
			"error", err.Error())
	}
}

func (s *server) writeMappedError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrUnauthorized):
		s.writeAPIError(w, r, http.StatusUnauthorized, errorCodeUnauthorized, nil)
	case errors.Is(err, auth.ErrInvalidCredentials):
		s.writeAPIError(w, r, http.StatusUnauthorized, errorCodeInvalidCredentials, nil)
	case errors.Is(err, auth.ErrCSRFFailed):
		s.writeAPIError(w, r, http.StatusForbidden, errorCodeCSRFFailed, nil)
	case errors.Is(err, auth.ErrValidationFailed):
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
	case errors.Is(err, auth.ErrConflict), errors.Is(err, store.ErrConflict):
		s.writeAPIError(w, r, http.StatusConflict, errorCodeConflict, nil)
	case errors.Is(err, store.ErrNotFound):
		s.writeAPIError(w, r, http.StatusNotFound, errorCodeNotFound, nil)
	default:
		s.dependencies.Logger.Error(
			"http request failed",
			"request_id", requestIDFromContext(r.Context()),
			"method", r.Method,
			"path", r.URL.Path,
			"error_code", errorCodeInternal,
			"error", err.Error(),
		)
		s.writeAPIError(w, r, http.StatusInternalServerError, errorCodeInternal, nil)
	}
}

func (s *server) writeAPIError(
	w http.ResponseWriter,
	r *http.Request,
	status int,
	errorCode string,
	details map[string]any,
) {
	writeAPIErrorResponse(w, r, status, errorCode, details)
}

func writeAPIErrorResponse(
	w http.ResponseWriter,
	r *http.Request,
	status int,
	errorCode string,
	details map[string]any,
) {
	w.Header().Set("Cache-Control", "no-store")
	if status == http.StatusTooManyRequests && w.Header().Get("Retry-After") == "" {
		w.Header().Set("Retry-After", loginRetryAfterSeconds)
	}
	// 内部错误与未装配错误都附 request_id，便于对照服务端日志定位。
	if (errorCode == errorCodeInternal || errorCode == errorCodeServiceUnavailable) && details == nil {
		details = map[string]any{"request_id": requestIDFromContext(r.Context())}
	}
	writeJSON(w, status, apiErrorResponse{
		ErrorCode: errorCode,
		Message:   apiErrorMessage(errorCode),
		Details:   details,
	})
}

func apiErrorMessage(errorCode string) string {
	switch errorCode {
	case errorCodeUnauthorized:
		return "登录已失效，请重新登录。"
	case errorCodeForbidden:
		return "当前请求不允许执行此操作。"
	case errorCodeInvalidCredentials:
		return "无法验证登录，请检查用户名与密码。"
	case errorCodeRateLimited:
		return "登录尝试过于频繁，请稍后再试。"
	case errorCodeValidationFailed:
		return "请求内容未通过校验。"
	case errorCodeNotFound:
		return "请求的资源不存在。"
	case errorCodeConflict:
		return "当前状态与请求冲突。"
	case errorCodeCSRFFailed:
		return "安全校验失败，请刷新页面后重试。"
	case errorCodeWebhookNotConfigured:
		return "尚未配置 GitHub Webhook Secret。"
	case errorCodeInvalidSignature:
		return "Webhook 签名校验失败。"
	case errorCodeReconcileUnavailable:
		return "仓库同步服务当前不可用。"
	case errorCodeServiceUnavailable:
		return "服务当前不可用，请稍后重试。"
	case errorCodeEncryptionUnavailable:
		return "加密主密钥不可用，无法保存敏感配置。"
	case errorCodeTOTPConfigUnreadable:
		return "已启用的两步验证配置无法解密（主密钥缺失或为历史明文存储）。请在服务器上执行 CLI 命令 admin reset-2fa 后重新开启两步验证。"
	case errorCodeExternalRepoLimit:
		return "外部公开仓库已达上限（" + strconv.Itoa(store.MaxExternalRepositories) + " 个）。"
	case errorCodeRepositoryTypeConflict:
		return "该仓库已作为 GitHub App 安装仓库在监控中，无需登记为外部公开仓库。"
	case errorCodeGitHubFieldLocked:
		return "该字段已由环境变量设置，管理台不能覆盖；请修改部署配置后重启。"
	case errorCodeGitHubAppNotConfigured:
		return "尚未配置 GitHub App ID 与私钥，无法调用 GitHub API。"
	case "fork_sync_repository_disabled":
		return "此仓库的上游同步已停用，请先恢复仓库。"
	case "fork_sync_mapping_conflict":
		return "分支映射配置已被修改，请刷新后重新编辑。"
	case "fork_sync_branches_unavailable":
		return "无法从 GitHub 读取分支列表，请检查仓库、上游、App 授权及限流状态。"
	case errorCodeGitHubNoInstallation:
		return "本地尚无 Installation 记录。请先在 GitHub 安装 App，或等待 installation 事件到达。"
	case errorCodeReconcileInProgress:
		return "已有对账任务在进行中，请稍后再试。"
	case errorCodeAIFieldLocked:
		return "该字段已由环境变量设置，管理台不能覆盖；请修改部署配置后重启。"
	case errorCodeAIReloadFailed:
		return "AI 配置已写入，但热加载失败：库内配置无法解析或密钥信封无法解密，运行时保持上一份有效配置。"
	case errorCodeAIReviewNotEnabled:
		return "AI 代码审查未启用，请先在设置中开启智能值守的代码审查能力并配置 API Key。"
	case errorCodeAIReviewInProgress:
		return "该 PR 已有审查任务在进行中，请稍后展开 AI 审查报告查看结果。"
	case errorCodeAITriageNotEnabled:
		return "AI Issue 分诊能力未启用，请先在设置中开启智能分诊能力并配置 API Key。"
	case errorCodeAITriageInProgress:
		return "该 Issue 已有分诊任务正在进行中，请稍后查看分诊结果。"
	case errorCodeJevTestFailed:
		return "Jev 决策引擎连通性测试失败，请检查 Base URL、API Key 或网络状态。"
	case errorCodeMethodNotAllowed:
		return "当前请求方法不受支持。"
	default:
		return "服务器暂时无法完成请求，请使用 request_id 排查。"
	}
}
