package httpapi

import (
	"net/http"
	"strings"
)

// numberFlowStyleCSPHash 仅放行 @number-flow/react 运行时向 Shadow DOM 注入的固定样式表，
// 在保持禁止 'unsafe-inline' 的前提下确保生产 CSP 下滚动数字正常裁切与定位。
// 若升级 @number-flow/react，web/src/components/motion/motion.test.tsx 会自动校验此哈希是否同步。
const numberFlowStyleCSPHash = "'sha256-HR6/MuuYfB8aijiNP5MPm3YOR8WqVmL7UkE3Q8OslTs='"

// securityHeadersMiddleware 下发基础安全响应头。
// HSTS 仅在 HTTPS 部署（PublicBaseURL 为 https）时下发：明文部署下发会令浏览器
// 拒绝后续访问，反而破坏可用性；upgrade-insecure-requests 同理按部署方式裁剪。
// 当 TMA 启用且请求路径为 /tma 或 /tma/* 时，CSP 允许 https://web.telegram.org 作为 frame-ancestors，
// 且不设置 X-Frame-Options: DENY，以支持 Telegram Web/桌面端以 iframe 形式嵌入 Mini App。
func (s *server) securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secure := usesSecureCookies(s.effectivePublicBaseURL())
		tmaEnabled := s.dependencies.Config.HTTP.TMA.Enabled
		isTMAPath := tmaEnabled && (r.URL.Path == "/tma" || strings.HasPrefix(r.URL.Path, "/tma/"))

		var csp string
		if isTMAPath {
			csp = "default-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'self' https://web.telegram.org; img-src 'self' data: https://avatars.githubusercontent.com https://github.com; style-src 'self' " + numberFlowStyleCSPHash + "; form-action 'self'"
		} else {
			csp = "default-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; img-src 'self' data: https://avatars.githubusercontent.com https://github.com; style-src 'self' " + numberFlowStyleCSPHash + "; form-action 'self'"
		}
		if secure {
			csp += "; upgrade-insecure-requests"
		}
		w.Header().Set("Content-Security-Policy", csp)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !isTMAPath {
			w.Header().Set("X-Frame-Options", "DENY")
		}
		w.Header().Set(
			"Permissions-Policy",
			"accelerometer=(), camera=(), geolocation=(), gyroscope=(), magnetometer=(), microphone=()",
		)
		if secure {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}
