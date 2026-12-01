package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/auth"
	"github.com/Silentely/Repo-Sentinel/internal/buildinfo"
	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/cryptox"
	"github.com/Silentely/Repo-Sentinel/internal/httpapi"
	"github.com/Silentely/Repo-Sentinel/internal/notify"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/oklog/ulid/v2"
)

// Run 启动 HTTP、通知 Worker 与 Session 清理，并在取消时按 gracefulShutdownTimeout 预算优雅关闭。
func (a *App) Run(ctx context.Context) error {
	if a == nil || a.httpServer == nil {
		return newPublicError("internal_error", "应用尚未完成装配。", nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	workerCtx := a.workerCtx
	if workerCtx == nil {
		var cancel context.CancelFunc
		workerCtx, cancel = context.WithCancel(context.Background())
		a.workerCancel = cancel
		a.workerCtx = workerCtx
	}
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		a.runSessionCleanup(workerCtx)
	}()
	retentionDone := make(chan struct{})
	go func() {
		defer close(retentionDone)
		a.runRetentionCleanup(workerCtx)
	}()
	notifyDone := make(chan struct{})
	go func() {
		defer close(notifyDone)
		var failoverRouter *notify.FailoverRouter
		if a.config.Notify.Failover.Enabled {
			routeMap := make(map[string]string, len(a.config.Notify.Failover.RouteMap))
			for k, v := range a.config.Notify.Failover.RouteMap {
				routeMap[k] = v
			}
			if len(routeMap) == 0 {
				routeMap = map[string]string{
					store.ChannelTelegram:    store.ChannelFeishu,
					store.ChannelWeCom:       store.ChannelFeishu,
					store.ChannelDingTalk:    store.ChannelFeishu,
					store.ChannelDiscord:     store.ChannelSlack,
					store.ChannelHTTPWebhook: store.ChannelFeishu,
				}
			}
			maxFailures := a.config.Notify.Failover.MaxFailures
			if maxFailures <= 0 {
				maxFailures = 3
			}
			failoverRouter = notify.NewFailoverRouter(a.data, notify.FailoverConfig{
				Enabled:     true,
				MaxFailures: maxFailures,
				RouteMap:    routeMap,
			}, notify.DefaultHealthTracker, a.logger)
		}

		(&notify.Worker{
			Store:                 a.data,
			KeyRing:               a.keyRing,
			Logger:                a.logger,
			FailoverRouter:        failoverRouter,
			PublicBaseURL:         a.effectivePublicBaseURL(),
			PublicBaseURLProvider: a.effectivePublicBaseURL,
			TMAEnabled:            a.config.HTTP.TMA.Enabled,
			Config:                a.config,
			OnSent:                httpapi.MetricsIncOutboxSent,
			OnDead:                httpapi.MetricsIncOutboxDead,
			OnStateChange: func(id, status string) {
				if a.sseHub != nil {
					a.sseHub.Broadcast(httpapi.SSEEvent{
						ID:         ulid.Make().String(),
						Topic:      "outbox.changed",
						Version:    1,
						OccurredAt: time.Now().UTC(),
						Resource:   "outbox",
						ResourceID: id,
					})
				}
			},
		}).Run(workerCtx, 5*time.Second)
	}()
	schedDone := make(chan struct{})
	go func() {
		defer close(schedDone)
		if a.scheduler != nil {
			a.scheduler.Run(workerCtx)
		}
	}()
	maintDone := make(chan struct{})
	go func() {
		defer close(maintDone)
		if a.databaseDriver != "sqlite" || a.databaseURL == "" {
			return
		}
		maintDB, err := store.OpenMaintenanceDB(a.databaseURL)
		if err != nil {
			if a.logger != nil {
				a.logger.Warn("sqlite maintenance db open failed", "error", err.Error())
			}
			return
		}
		defer maintDB.Close()

		jitter := time.Duration(rand.Intn(30)) * time.Minute
		timer := time.NewTimer(jitter)
		defer timer.Stop()

		for {
			select {
			case <-workerCtx.Done():
				return
			case <-timer.C:
				if err := store.RunMaintenanceTask(workerCtx, maintDB); err != nil && a.logger != nil {
					a.logger.Warn("sqlite maintenance run failed", "error", err.Error())
				}
				nextDuration := 24*time.Hour + time.Duration(rand.Intn(30))*time.Minute
				timer.Reset(nextDuration)
			}
		}
	}()

	serverResult := make(chan error, 1)
	// 先显式监听再宣告就绪：此前 Build 末尾即 Set(true) + ready 日志，
	// 端口占用时进程先报 ready 再以 http_server_failed 退出（假就绪窗口）。
	ln, err := net.Listen("tcp", a.httpServer.Addr())
	if err != nil {
		if a.workerCancel != nil {
			a.workerCancel()
		}
		<-workerDone
		<-retentionDone
		<-notifyDone
		<-schedDone
		<-maintDone
		_ = a.Close()
		return newPublicError("http_server_failed", "HTTP Server 监听失败。", err)
	}
	if a.readiness != nil {
		a.readiness.Set(true)
	}
	info := buildinfo.Current()
	a.logger.Info(
		"reposentinel ready",
		"version", info.Version,
		"git_sha", info.GitSHA,
		"build_time", info.BuildTime,
		"build_channel", info.BuildChannel,
		"database_driver", a.databaseDriver,
		"schema_version", SupportedSchemaVersionFor(a.config.Database.Driver),
		"http_addr", a.httpAddr,
	)
	if base := a.effectivePublicBaseURL(); a.config.HTTP.TMA.Enabled && strings.HasPrefix(strings.ToLower(base), "https://") {
		go func() {
			defer func() {
				if r := recover(); r != nil && a.logger != nil {
					a.logger.Warn("tma: setChatMenuButton failed", "error", fmt.Sprintf("panic: %v", r))
				}
			}()
			baseURL := strings.TrimRight(base, "/")
			menuURL := baseURL + "/tma/dashboard"
			var kr cryptox.KeyRing
			if a.keyRing != nil {
				kr = *a.keyRing
			}
			botToken, err := httpapi.ResolveBotToken(workerCtx, a.data, kr, a.config.Notify.Telegram.Token.Reveal())
			if err != nil {
				if a.logger != nil {
					a.logger.Warn("tma: setChatMenuButton failed", "error_code", "tma_bot_token_unavailable", "action", "setChatMenuButton")
				}
				return
			}
			if botToken == "" {
				if a.logger != nil {
					a.logger.Warn("tma: setChatMenuButton failed", "error_code", "bot_token_not_resolved", "action", "setChatMenuButton")
				}
				return
			}
			if err := notify.SetBotMenuButton(workerCtx, botToken, menuURL); err != nil {
				if a.logger != nil {
					a.logger.Warn("tma: setChatMenuButton failed",
						"error_code", "telegram_set_chat_menu_button_failed",
						"action", "setChatMenuButton",
						"error", notify.LogSafeDeliveryError(err),
					)
				}
				return
			}
			if a.logger != nil {
				a.logger.Info("tma: setChatMenuButton registered successfully", "menu_url", menuURL)
			}
		}()
	}
	go func() {
		serverResult <- a.httpServer.Serve(ln)
	}()

	var runErr error
	select {
	case <-ctx.Done():
	case err := <-serverResult:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			runErr = newPublicError("http_server_failed", "HTTP Server 运行失败。", err)
		}
	}

	if a.readiness != nil {
		a.readiness.Set(false)
	}
	if a.workerCancel != nil {
		a.workerCancel()
	}
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), gracefulShutdownTimeout)
	defer cancelShutdown()
	shutdownErr := a.httpServer.Shutdown(shutdownCtx)
	a.drainHTTPAndStopReviews(shutdownCtx)
	<-workerDone
	<-retentionDone
	<-notifyDone
	<-schedDone
	<-maintDone
	// 最终排空使用独立预算：httpServer.Shutdown 与后台 goroutine 等待可能已耗尽共享的
	// shutdownCtx（存在长连接 SSE 时尤其明显），若继续复用它，聚合刷盘会在已取消的父
	// ctx 下先删除 bucket 再失败，导致待发通知被静默丢弃。
	drainCtx, cancelDrain := context.WithTimeout(context.Background(), gracefulShutdownTimeout)
	a.drainBeforeClose(drainCtx)
	cancelDrain()
	closeErr := a.Close()

	if runErr != nil {
		return runErr
	}
	if shutdownErr != nil && !errors.Is(shutdownErr, http.ErrServerClosed) {
		return newPublicError("shutdown_failed", "HTTP Server 未能在 "+gracefulShutdownTimeout.String()+" 内关闭。", shutdownErr)
	}
	if closeErr != nil {
		return newPublicError("database_unavailable", "关闭数据库资源失败。", closeErr)
	}
	return nil
}

func (a *App) runSessionCleanup(ctx context.Context) {
	if a.sessionService == nil || a.cleanupInterval <= 0 {
		<-ctx.Done()
		return
	}
	// 启动 1 分钟后先执行首次清理对齐，避免频繁部署或重启导致从未清理过期 Session
	startup := time.NewTimer(time.Minute)
	ticker := time.NewTicker(a.cleanupInterval)
	defer startup.Stop()
	defer ticker.Stop()

	runOnce := func() {
		deleted, err := a.sessionService.CleanupExpired(ctx)
		if err != nil {
			if a.logger != nil {
				a.logger.Error("session cleanup failed", "error_code", "database_unavailable", "error", err.Error())
			}
			return
		}
		if a.logger != nil {
			// 无论删除量都留痕（Debug）：排查"过期 Session 有没有清"不依赖删除数。
			a.logger.Debug("session cleanup ran", "deleted", deleted)
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-startup.C:
			runOnce()
		case <-ticker.C:
			runOnce()
		}
	}
}

// runRetentionCleanup 按系统设置定期清理过期事件、终态 Outbox 与旧 delivery。
func (a *App) runRetentionCleanup(ctx context.Context) {
	if a.data == nil {
		<-ctx.Done()
		return
	}
	// 启动后短暂延迟，避免与迁移/对账启动风暴重叠。
	startup := time.NewTimer(2 * time.Minute)
	ticker := time.NewTicker(defaultRetentionCleanupInterval)
	defer startup.Stop()
	defer ticker.Stop()

	runOnce := func() {
		policy := a.loadRetentionPolicy(ctx)
		result, err := a.data.CleanupRetention(ctx, policy, time.Now().UTC())
		if err != nil {
			if a.logger != nil {
				a.logger.Error("retention cleanup failed", "error_code", "database_unavailable", "error", err.Error())
			}
			return
		}
		// 临时设置行（ChatOps 令牌/领取标记、自动打标回执）按各自规则过期，
		// 不受保留策略影响，始终随同一节拍清理。
		transientDeleted, transientErr := a.data.CleanupTransientSettings(ctx, time.Now().UTC())
		if transientErr != nil && a.logger != nil {
			a.logger.Warn("transient settings cleanup failed", "error_code", "database_unavailable", "error", transientErr.Error())
		}
		if a.logger != nil && (result.EventsDeleted > 0 || result.OutboxDeleted > 0 || result.WebhookDeliveriesDeleted > 0) {
			a.logger.Info(
				"retention cleanup completed",
				"events_deleted", result.EventsDeleted,
				"outbox_deleted", result.OutboxDeleted,
				"webhook_deliveries_deleted", result.WebhookDeliveriesDeleted,
				"transient_settings_deleted", transientDeleted,
				"events_days", policy.EventsDays,
				"outbox_days", policy.OutboxDays,
				"webhook_deliveries_days", policy.WebhookDeliveriesDays,
			)
		} else if a.logger != nil {
			// 无过期数据也留痕（Debug）：排查"清理到底跑没跑、策略是什么"时不必依赖删除量。
			a.logger.Debug(
				"retention cleanup ran",
				"events_deleted", result.EventsDeleted,
				"outbox_deleted", result.OutboxDeleted,
				"webhook_deliveries_deleted", result.WebhookDeliveriesDeleted,
				"transient_settings_deleted", transientDeleted,
				"events_days", policy.EventsDays,
				"outbox_days", policy.OutboxDays,
				"webhook_deliveries_days", policy.WebhookDeliveriesDays,
			)
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-startup.C:
			runOnce()
		case <-ticker.C:
			runOnce()
		}
	}
}

func (a *App) loadRetentionPolicy(ctx context.Context) store.RetentionPolicy {
	policy := store.DefaultRetentionPolicy()
	if a.data == nil {
		return policy
	}
	policy.EventsDays = a.readRetentionDays(ctx, settingRetentionEventsDays, policy.EventsDays)
	policy.OutboxDays = a.readRetentionDays(ctx, settingRetentionOutboxDays, policy.OutboxDays)
	policy.WebhookDeliveriesDays = a.readRetentionDays(ctx, settingRetentionDeliveriesDays, policy.WebhookDeliveriesDays)
	return policy
}

func (a *App) readRetentionDays(ctx context.Context, key string, fallback int) int {
	setting, err := a.data.Settings().Get(ctx, key)
	if err != nil {
		return fallback
	}
	var raw any
	if err := json.Unmarshal(setting.ValueJSON, &raw); err != nil {
		return fallback
	}
	days := intFromAny(raw)
	if days < 0 {
		return fallback
	}
	if days > 3650 {
		return 3650
	}
	return days
}

func intFromAny(v any) int {
	// 收敛逻辑与设置解析（CoerceInt）共用，非法值统一回退 -1。
	n, ok := store.CoerceInt(v)
	if !ok {
		return -1
	}
	return n
}

// ResetAdminPassword 打开本地依赖、校验主密钥并执行审计化密码恢复。
func ResetAdminPassword(ctx context.Context, cfg config.Config, newPassword string) (returnedErr error) {
	if err := cfg.Validate(); err != nil {
		return err
	}
	data, err := store.Open(ctx, cfg.Database)
	if err != nil {
		return mapStoreOpenError(err)
	}
	defer func() {
		if closeErr := data.Close(); returnedErr == nil && closeErr != nil {
			returnedErr = newPublicError("database_unavailable", "关闭数据库资源失败。", closeErr)
		}
	}()
	if _, err := validateEncryptionKey(ctx, data, cfg.Encryption); err != nil {
		if errors.Is(err, cryptox.ErrInvalidEncryptionKey) {
			return newPublicError(
				"invalid_encryption_key",
				"主密钥格式非法：需 64 位 hex 或 32 字节 base64（与数据库无关，请检查 REPOSENTINEL_ENCRYPTION_KEY 取值）。",
				cryptox.ErrInvalidEncryptionKey,
			)
		}
		if errors.Is(err, cryptox.ErrEncryptionKeyMismatch) {
			return newPublicError(
				"encryption_key_mismatch",
				"无法验证加密主密钥，请检查当前/上一把密钥与数据库是否匹配。",
				cryptox.ErrEncryptionKeyMismatch,
			)
		}
		return newPublicError("database_unavailable", "无法校验数据库中的加密状态。", err)
	}
	service := auth.NewAdminService(data, auth.NewPasswordHasher())
	if err := service.ResetPassword(ctx, newPassword); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return newPublicError("not_found", "数据库中尚无管理员账户。", err)
		}
		return err
	}
	return nil
}

// ResetAdmin2FA 打开本地依赖、校验主密钥并清除 2FA 设置。
func ResetAdmin2FA(ctx context.Context, cfg config.Config) (returnedErr error) {
	if err := cfg.Validate(); err != nil {
		return err
	}
	data, err := store.Open(ctx, cfg.Database)
	if err != nil {
		return mapStoreOpenError(err)
	}
	defer func() {
		if closeErr := data.Close(); returnedErr == nil && closeErr != nil {
			returnedErr = newPublicError("database_unavailable", "关闭数据库资源失败。", closeErr)
		}
	}()
	if _, err := validateEncryptionKey(ctx, data, cfg.Encryption); err != nil {
		if errors.Is(err, cryptox.ErrInvalidEncryptionKey) {
			return newPublicError(
				"invalid_encryption_key",
				"主密钥格式非法：需 64 位 hex 或 32 字节 base64（与数据库无关，请检查 REPOSENTINEL_ENCRYPTION_KEY 取值）。",
				cryptox.ErrInvalidEncryptionKey,
			)
		}
		if errors.Is(err, cryptox.ErrEncryptionKeyMismatch) {
			return newPublicError(
				"encryption_key_mismatch",
				"无法验证加密主密钥，请检查当前/上一把密钥与数据库是否匹配。",
				cryptox.ErrEncryptionKeyMismatch,
			)
		}
		return newPublicError("database_unavailable", "无法校验数据库中的加密状态。", err)
	}
	return data.WithTx(ctx, func(txStore store.Store) error {
		if err := auth.DisableTOTP(ctx, txStore); err != nil {
			return err
		}
		account, err := txStore.Admins().GetOnly(ctx)
		if err == nil {
			if _, err := txStore.Sessions().DeleteOthers(ctx, account.ID, ""); err != nil {
				return err
			}
			now := time.Now().UTC()
			// 审计写失败不回滚事务（应急重置 2FA 的意图必须落定），但必须 Warn 留痕：
			// 静默丢弃会让「谁在何时重置了 2FA」在审计表里凭空消失且无从排查。
			if _, err := txStore.Audits().Append(ctx, store.AuditLog{
				ID:           ulid.Make().String(),
				Action:       "admin.2fa_reset_cli",
				ActorType:    "cli",
				ActorID:      "local",
				TargetType:   "admin",
				TargetID:     account.ID,
				MetadataJSON: []byte(`{"reset_2fa":true}`),
				IPAddress:    "127.0.0.1",
				CreatedAt:    now,
			}); err != nil {
				slog.Default().Warn("audit log append failed",
					"error_code", "audit_append_failed",
					"action", "admin.2fa_reset_cli",
					"target_id", account.ID,
					"error", err.Error())
			}
		}
		return nil
	})
}
