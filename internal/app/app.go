package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/auth"
	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/cryptox"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/httpapi"
	"github.com/Silentely/Repo-Sentinel/internal/plugin"
	"github.com/Silentely/Repo-Sentinel/internal/rules"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/Silentely/Repo-Sentinel/internal/syncx"
	"github.com/Silentely/Repo-Sentinel/internal/webhooksvc"
)

const (
	gracefulShutdownTimeout = 30 * time.Second
	defaultCleanupInterval  = 15 * time.Minute
	// defaultRetentionCleanupInterval 历史数据清理周期，默认每日一次。
	defaultRetentionCleanupInterval = 24 * time.Hour
)

// SupportedSchemaVersion 是当前二进制声明的最新 Atlas migration 版本（与嵌入迁移同源）。
var SupportedSchemaVersion = store.LatestMigrationVersion("sqlite")

// SupportedSchemaVersionFor 返回指定数据库方言的最新迁移版本号。
func SupportedSchemaVersionFor(driver string) string {
	if ver := store.LatestMigrationVersion(driver); ver != "" {
		return ver
	}
	return SupportedSchemaVersion
}

// 系统设置中的保留天数键。
const (
	settingRetentionEventsDays     = "retention.events_days"
	settingRetentionOutboxDays     = "retention.outbox_days"
	settingRetentionDeliveriesDays = "retention.webhook_deliveries_days"
)

type httpRuntime interface {
	Addr() string
	ListenAndServe() error
	Serve(net.Listener) error
	Shutdown(context.Context) error
}

// httpServerRuntime 包装 *http.Server 暴露 Addr 访问器（接口需要）。
type httpServerRuntime struct{ *http.Server }

func (r httpServerRuntime) Addr() string { return r.Server.Addr }

// App 保存完成装配的运行时及其生命周期资源。
type App struct {
	config          config.Config
	data            store.Store
	keyRing         *cryptox.KeyRing
	adminService    *auth.AdminService
	sessionService  *auth.SessionService
	httpServer      httpRuntime
	readiness       *readinessState
	logger          *slog.Logger
	cleanupInterval time.Duration
	workerCtx       context.Context
	workerCancel    context.CancelFunc
	scheduler       *syncx.Scheduler
	webhookService  *webhooksvc.Service
	aggregator      *rules.Aggregator
	httpDrainer     interface{ Drain(context.Context) error }
	githubRuntime   *githubx.RuntimeConfig
	sseHub          *httpapi.SSEHub
	pluginManager   *plugin.Manager
	// 就绪日志与监听地址/驱动：Build 记录，Run 在监听成功后才输出 ready。
	httpAddr       string
	databaseDriver string
	databaseURL    string
	drainOnce      sync.Once
	closeOnce      sync.Once
	closeErr       error
}

// Close 幂等关闭 App 持有的资源。
func (a *App) drainHTTPAndStopReviews(ctx context.Context) {
	if a == nil {
		return
	}
	if a.httpDrainer != nil {
		if err := a.httpDrainer.Drain(ctx); err != nil && a.logger != nil {
			a.logger.Warn("httpapi background drain incomplete", "error_code", "httpapi_drain_timeout", "error", err.Error())
		}
	}
	if a.webhookService != nil {
		// 先拒绝登记新审查任务，再由 WaitReviews 等待在途任务排空。
		a.webhookService.StopReviews()
	}
}

func (a *App) drainBeforeClose(ctx context.Context) {
	if a == nil {
		return
	}
	a.drainOnce.Do(func() {
		a.drainHTTPAndStopReviews(ctx)
		if a.aggregator != nil {
			if err := a.aggregator.FlushAll(ctx); err != nil && a.logger != nil {
				a.logger.Warn("aggregator flush on shutdown incomplete", "error_code", "aggregator_flush_timeout", "error", err.Error())
			}
		}
		if a.webhookService != nil {
			if err := a.webhookService.WaitReviews(ctx); err != nil && a.logger != nil {
				a.logger.Warn("ai code review drain incomplete", "error_code", "ai_review_shutdown_timeout", "error", err.Error())
			}
		}
		if a.pluginManager != nil {
			pluginCtx, pluginCancel := context.WithTimeout(ctx, 3*time.Second)
			_ = a.pluginManager.Shutdown(pluginCtx)
			pluginCancel()
		}
	})
}

func (a *App) effectivePublicBaseURL() string {
	if a == nil {
		return ""
	}
	if a.githubRuntime != nil {
		if base := strings.TrimSpace(a.githubRuntime.Snapshot().PublicBaseURL); base != "" {
			return base
		}
	}
	return strings.TrimSpace(a.config.HTTP.PublicBaseURL)
}

func (a *App) Close() error {
	if a == nil {
		return nil
	}
	a.closeOnce.Do(func() {
		if a.readiness != nil {
			a.readiness.Set(false)
		}
		if a.workerCancel != nil {
			a.workerCancel()
		}
		if a.sseHub != nil {
			_ = a.sseHub.Close()
		}
		waitCtx, cancel := context.WithTimeout(context.Background(), gracefulShutdownTimeout)
		a.drainBeforeClose(waitCtx)
		cancel()
		if a.data != nil {
			a.closeErr = a.data.Close()
		}
	})
	return a.closeErr
}

type readinessState struct {
	ready atomic.Bool
}

func (r *readinessState) Ready(ctx context.Context) error {
	if ctx != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
	}
	if !r.IsReady() {
		return errors.New("not ready")
	}
	return nil
}

func (r *readinessState) Set(ready bool) {
	r.ready.Store(ready)
}

func (r *readinessState) IsReady() bool {
	return r != nil && r.ready.Load()
}

// PublicError 对 CLI 暴露稳定错误码与不含内部原因的安全说明。
type PublicError struct {
	code    string
	message string
	cause   error
}

func (e *PublicError) Error() string {
	if e == nil {
		return "internal_error"
	}
	return e.code
}

// ErrorCode 返回稳定错误码。
func (e *PublicError) ErrorCode() string {
	if e == nil || e.code == "" {
		return "internal_error"
	}
	return e.code
}

// PublicMessage 返回可安全展示给本机管理员的说明。
func (e *PublicError) PublicMessage() string {
	if e == nil || e.message == "" {
		return "命令执行失败。"
	}
	return e.message
}

// Unwrap 保留程序内部的 errors.Is/errors.As 能力，但 CLI 不直接打印该原因。
func (e *PublicError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

func newPublicError(code, message string, cause error) *PublicError {
	return &PublicError{code: code, message: message, cause: cause}
}

func errorCodeOf(err error) string {
	type coded interface {
		ErrorCode() string
	}
	var target coded
	if errors.As(err, &target) {
		return target.ErrorCode()
	}
	return "internal_error"
}
