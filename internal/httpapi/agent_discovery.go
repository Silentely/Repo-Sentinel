package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/Silentely/Repo-Sentinel/internal/store"
)

// agentDiscoveryLinkHeader 是全部 GET/HEAD 响应携带的 Agent 发现 Link 头（RFC 8288）。
// 使用相对引用（相对请求 URI 解析），无需配置即可工作。
const agentDiscoveryLinkHeader = "</.well-known/api-catalog>; rel=\"api-catalog\"; type=\"application/linkset+json\", " +
	"</openapi.json>; rel=\"service-desc\"; type=\"application/openapi+json\", " +
	"</auth.md>; rel=\"service-doc\"; type=\"text/markdown\", " +
	"</sitemap.xml>; rel=\"describedby\"; type=\"application/xml\""

// discoveryCacheControl 是全部 Agent 发现文档的统一缓存策略（5 分钟）。
// 发现文档随部署配置变化，过长 TTL 会让配置变更迟迟不可见；此前 300/3600 两档混用无语义依据。
// Vary: Host 与 X-Forwarded-Proto 必不可少：这些文档内嵌由请求推导的站点 origin
// （siteOrigin 在 PublicBaseURL 未配置时取 r.Host 并读取反代协议），若前置共享缓存
// 忽略任一维度，一次伪造 Host 或协议的抓取就可能让后续调用方（含 AI Agent）拿到
// 指向错误 origin 的 token_endpoint 与 API 基址。
const discoveryCacheControl = "public, max-age=300, must-revalidate"

// setDiscoveryHeaders 统一设置动态 discovery 文档的缓存策略。
// 文档 Origin 由 Host 与反向代理协议头共同决定，两个请求头都必须参与缓存键，
// 否则共享缓存可能把 http/https 版本或不同 Host 的元数据交叉复用。
func setDiscoveryHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", discoveryCacheControl)
	w.Header().Set("Vary", "Host, X-Forwarded-Proto")
}

// spaCanonicalPaths 是管理台 SPA 的规范路由，须与 web/src/app/router.tsx 保持一致。
var spaCanonicalPaths = []string{
	"/",
	"/login",
	"/setup",
	"/notifications",
	"/notifications/outbox",
	"/issues",
	"/pull-requests",
	"/repos",
	"/actions",
	"/security",
	"/github",
	"/about",
	"/settings",
	"/starred-releases",
	"/webhooks",
	"/tma",
	"/tma/dashboard",
}

func (s *server) effectivePublicBaseURL() string {
	if s != nil && s.dependencies.GitHubRuntime != nil {
		if base := strings.TrimRight(strings.TrimSpace(s.dependencies.GitHubRuntime.Snapshot().PublicBaseURL), "/"); base != "" {
			return base
		}
	}
	if s != nil {
		return strings.TrimRight(strings.TrimSpace(s.dependencies.Config.HTTP.PublicBaseURL), "/")
	}
	return ""
}

// siteOrigin 返回站点的规范外部 Origin（无尾斜杠）。
// 优先使用运行时或配置的 PublicBaseURL；未配置时从请求推导（反代场景尊重 X-Forwarded-Proto）。
func (s *server) siteOrigin(r *http.Request) string {
	if base := s.effectivePublicBaseURL(); base != "" {
		return base
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	} else if forwarded := r.Header.Get("X-Forwarded-Proto"); forwarded != "" {
		if first := strings.TrimSpace(strings.Split(forwarded, ",")[0]); strings.EqualFold(first, "https") {
			scheme = "https"
		}
	}
	return scheme + "://" + r.Host
}

// siteAbsoluteURL 拼接 Origin 与站点内路径。
func (s *server) siteAbsoluteURL(r *http.Request, sitePath string) string {
	return s.siteOrigin(r) + sitePath
}

// escapeXMLText 转义文本中的 XML 特殊字符。
func escapeXMLText(text string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(text))
	return b.String()
}

// handleSitemapXML 输出按规范动态生成的 sitemap.xml（始终与当前路由/Origin 一致）。
func (s *server) handleSitemapXML(w http.ResponseWriter, r *http.Request) {
	origin := s.siteOrigin(r)
	var b strings.Builder
	b.WriteString(xml.Header)
	b.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for _, sitePath := range spaCanonicalPaths {
		b.WriteString("<url><loc>")
		b.WriteString(escapeXMLText(origin + sitePath))
		b.WriteString("</loc></url>")
	}
	b.WriteString("</urlset>")

	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	setDiscoveryHeaders(w)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

// handleRobotsTXT 输出 robots.txt：站点访问规则 + Sitemap + Content-Signals。
func (s *server) handleRobotsTXT(w http.ResponseWriter, r *http.Request) {
	origin := s.siteOrigin(r)
	body := fmt.Sprintf(`User-agent: *
Allow: /
Disallow: /api/
Disallow: /webhooks/
Disallow: /mcp
# Content Signals（https://contentsignals.org/）
Content-Signal: ai-train=no, search=yes, ai-input=no

Sitemap: %s/sitemap.xml
`, origin)

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	setDiscoveryHeaders(w)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

// agentLinkHeadersMiddleware 为页面类路径与 API 响应附加 Agent 发现 Link 头：
// 带扩展名的静态资产（JS/CSS/图片）与 /metrics 不附加——SPA 一次加载几十个资产，
// 每个响应都带约 300 字节 Link 头是无谓带宽。
func agentLinkHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
			r.URL.Path != "/metrics" && path.Ext(r.URL.Path) == "" {
			w.Header().Add("Link", agentDiscoveryLinkHeader)
		}
		next.ServeHTTP(w, r)
	})
}

// handleAuthMD 输出面向 Agent 的认证注册说明（WorkOS auth.md 格式）。
func (s *server) handleAuthMD(w http.ResponseWriter, r *http.Request) {
	body := s.authMDDocument(r)
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	setDiscoveryHeaders(w)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

func (s *server) authMDDocument(r *http.Request) string {
	origin := s.siteOrigin(r)
	return fmt.Sprintf(`# RepoSentinel auth.md

本文件面向希望以编程方式（AI Agent / 脚本 / CI）访问 RepoSentinel 管理 API 的调用方。

## 面向的调用方

- AI Agent：需要查询仓库状态、Issue/PR、Actions 运行、安全告警或通知状态。
- 脚本与自动化：需要只读访问管理 API。

## 资源标识

- 管理 API 基址：%[1]s/api/v1
- OpenAPI 描述：%[1]s/openapi.json
- 状态端点：%[1]s/health/ready
- MCP 网关：%[1]s/mcp
- API 目录：%[1]s/.well-known/api-catalog

## 认证：OAuth 2.0 客户端凭据（推荐）

1. 部署时配置 Agent 客户端凭据：
   - 环境变量 REPOSENTINEL_OAUTH_CLIENT_ID（默认 reposentinel-agent）
   - 环境变量 REPOSENTINEL_OAUTH_CLIENT_SECRET（必填，不写入配置文件）
2. 请求访问令牌（有效期 1 小时，可随时重新签发）：

   POST %[1]s/oauth/token
   Content-Type: application/x-www-form-urlencoded

   grant_type=client_credentials&client_id=reposentinel-agent&client_secret=YOUR_SECRET

   也支持 HTTP Basic Auth（用户名=client_id，密码=client_secret）。
3. 携带令牌访问 API：

   Authorization: Bearer <access_token>

## 浏览器会话（人类用户）

管理台仍使用 Session Cookie 登录（POST /api/v1/auth/login），与 Agent 令牌互不影响。

## 发现元数据

- 授权服务器：%[1]s/.well-known/oauth-authorization-server
- 受保护资源：%[1]s/.well-known/oauth-protected-resource
- 密钥标识（kid/算法发现，不携带密钥材料）：%[1]s/oauth/jwks

## 作用域

当前唯一作用域 read：全部 Agent 工具与查询端点均为只读。

## 项目与源码

- GitHub: https://github.com/Silentely/Repo-Sentinel
`, origin)
}

// handleWellKnownAPICatalog 输出 RFC 9727 API 目录（application/linkset+json）。
func (s *server) handleWellKnownAPICatalog(w http.ResponseWriter, r *http.Request) {
	origin := s.siteOrigin(r)
	body, err := json.Marshal(map[string]any{
		"linkset": []any{
			map[string]any{
				"anchor": origin + "/api/v1",
				"service-desc": []any{
					map[string]any{"href": origin + "/openapi.json", "type": "application/openapi+json"},
				},
				"service-doc": []any{
					map[string]any{"href": origin + "/auth.md", "type": "text/markdown"},
				},
				"status": []any{
					map[string]any{"href": origin + "/health/ready", "type": "application/json"},
				},
			},
		},
	})
	if err != nil {
		s.writeAPIError(w, r, http.StatusInternalServerError, errorCodeInternal, nil)
		return
	}
	w.Header().Set("Content-Type", "application/linkset+json; charset=utf-8")
	setDiscoveryHeaders(w)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// handleWellKnownOAuthAuthorizationServer 输出 RFC 8414 授权服务器元数据。
func (s *server) handleWellKnownOAuthAuthorizationServer(w http.ResponseWriter, r *http.Request) {
	origin := s.siteOrigin(r)
	setDiscoveryHeaders(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                origin,
		"authorization_endpoint":                origin + "/oauth/authorize",
		"token_endpoint":                        origin + "/oauth/token",
		"jwks_uri":                              origin + "/oauth/jwks",
		"response_types_supported":              []string{},
		"grant_types_supported":                 []string{"client_credentials"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_post", "client_secret_basic"},
		"scopes_supported":                      []string{"read"},
		"service_documentation":                 origin + "/auth.md",
	})
}

// handleWellKnownOAuthProtectedResource 输出 RFC 9728 受保护资源元数据。
func (s *server) handleWellKnownOAuthProtectedResource(w http.ResponseWriter, r *http.Request) {
	origin := s.siteOrigin(r)
	setDiscoveryHeaders(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 origin + "/api/v1",
		"authorization_servers":    []string{origin},
		"scopes_supported":         []string{"read"},
		"bearer_methods_supported": []string{"header"},
	})
}

// reposentinelAgentSkillMD 是发布给 Agent 的 RepoSentinel API 技能说明（SKILL.md）。
// 与 agent-skills 索引中的 digest 同源，两者必须一致。
func (s *server) reposentinelAgentSkillMD(r *http.Request) string {
	origin := s.siteOrigin(r)
	return fmt.Sprintf(`---
name: reposentinel-api
description: 查询 RepoSentinel 仓库值守平台的仓库、Issue/PR、Actions 运行、安全告警与通知状态。
---

# RepoSentinel API

RepoSentinel 是自托管的 GitHub 仓库值守平台。本技能说明如何通过管理 API 只读查询值守数据。

## 认证

1. 获取令牌：POST %[1]s/oauth/token，表单 grant_type=client_credentials，携带部署时配置的 client_id/client_secret。
2. 调用 API 时携带 Authorization: Bearer <access_token>。

## 查询端点（均只读）

- GET /api/v1/dashboard — 概览统计（开放 Issue/PR、失败 Actions、开放安全告警等）。
- GET /api/v1/repositories?type=github_installation|external_public — 仓库列表（github_installation=自有安装仓，external_public=外部公开仓）。
- GET /api/v1/work-items?kind=issue|pull_request&state=open|closed&repository_id=... — Issue/PR 列表。
- GET /api/v1/work-items/{id}/ai-review — 查看指定 PR 的 AI 代码审查与安全审计结果。
- GET /api/v1/work-items/{id}/ai-triage — 查看指定 Issue 的 AI 智能分诊与首响应建议结果。
- GET /api/v1/workflow-runs?conclusion=failure&repository_id=... — Actions 运行列表。
- GET /api/v1/security-alerts?state=open&severity=... — 安全告警列表（state 可取 open/fixed/dismissed/auto_dismissed/withdrawn 等）。
- GET /api/v1/events — 最近事件流。
- GET /api/v1/notifications/outbox — 通知发件箱（投递状态）。
- GET /api/v1/stats/star-trend?days=7|30|90|0 — Star 增长趋势（0 为全部）。
- GET /api/v1/starred-releases/trackers?state=tracking|inactive|disabled|unavailable — Star Release 追踪列表。
- GET /api/v1/webhook-deliveries — Webhook 投递历史列表与状态。
- GET /api/v1/stats/actions-insights — Actions 效能与 CI 稳定性指标看板。
- GET /api/v1/system/version — 版本与 GitHub 配置状态（需令牌）。
- GET /api/v1/system/build-info — 极简构建信息（仅版本号，公开无需令牌）。

## 分页

列表端点支持 page 与 per_page 查询参数，响应包含 items / page / per_page / total 四字段。

完整接口定义见 %[1]s/openapi.json。
`, origin)
}

// handleWellKnownAgentSkillsIndex 输出 Agent Skills Discovery 索引（v0.2.0）。
func (s *server) handleWellKnownAgentSkillsIndex(w http.ResponseWriter, r *http.Request) {
	artifact := []byte(s.reposentinelAgentSkillMD(r))
	digest := sha256.Sum256(artifact)
	setDiscoveryHeaders(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"$schema": "https://schemas.agentskills.io/discovery/0.2.0/schema.json",
		"skills": []any{
			map[string]any{
				"name":        "reposentinel-api",
				"type":        "skill-md",
				"description": "查询 RepoSentinel 仓库值守平台的仓库、Issue/PR、Actions 运行、安全告警与通知状态。",
				"url":         s.siteAbsoluteURL(r, "/.well-known/agent-skills/reposentinel-api/SKILL.md"),
				"digest":      "sha256:" + hex.EncodeToString(digest[:]),
			},
		},
	})
}

// handleAgentSkillsArtifact 输出技能索引引用的 SKILL.md 工件。
func (s *server) handleAgentSkillsArtifact(w http.ResponseWriter, r *http.Request) {
	body := s.reposentinelAgentSkillMD(r)
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	setDiscoveryHeaders(w)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

// handleWellKnownMCPCard 输出 MCP Server Card（SEP-1649 / experimental-ext-server-card）。
func (s *server) handleWellKnownMCPCard(w http.ResponseWriter, r *http.Request) {
	origin := s.siteOrigin(r)
	// dev 构建版本回退与 MCP initialize 同一来源。
	version := mcpServerVersion(s.dependencies.BuildInfo.Version)
	setDiscoveryHeaders(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"$schema": "https://static.modelcontextprotocol.io/schemas/v1/server-card.schema.json",
		"name":    "io.reposentinel/admin",
		"version": version,
		"title":   "RepoSentinel",
		"description": "RepoSentinel 管理 API 的 MCP 网关：提供仓库、工作项、Actions 运行、" +
			"安全告警与通知状态的只读查询工具。",
		"websiteUrl": origin,
		"repository": map[string]any{
			"url":    "https://github.com/Silentely/Repo-Sentinel",
			"source": "github",
		},
		"remotes": []any{
			map[string]any{
				"type":                      "streamable-http",
				"url":                       origin + "/mcp",
				"supportedProtocolVersions": []string{"2025-03-26", "2025-06-18"},
			},
		},
		// 兼容早期检查器期望的简化字段。
		"serverInfo": map[string]any{
			"name":    "reposentinel",
			"version": version,
		},
		"endpoint":     origin + "/mcp",
		"capabilities": map[string]any{"tools": map[string]any{}},
	})
}

// ---------- Markdown for Agents（Accept: text/markdown 内容协商） ----------

// acceptsMarkdown 判定请求是否显式要求 text/markdown。
func acceptsMarkdown(r *http.Request) bool {
	for _, headerValue := range r.Header.Values("Accept") {
		for _, part := range strings.Split(headerValue, ",") {
			mediaType := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
			if strings.EqualFold(mediaType, "text/markdown") {
				return true
			}
		}
	}
	return false
}

// isMarkdownNegotiablePath 判定路径是否适合返回 markdown 站点说明：
// 仅 SPA 规范路由（与 sitemap 同一来源）；任意不存在的无扩展名路径带 markdown 协商
// 时必须 404 而非 200，否则 Agent 抓错 URL 会把站点说明当有效内容收录。
func (s *server) isMarkdownNegotiablePath(requestPath string) bool {
	for _, p := range spaCanonicalPaths {
		if p == requestPath {
			return true
		}
	}
	if strings.HasPrefix(requestPath, "/tma") {
		return true
	}
	return false
}

// markdownNegotiationMiddleware 包装 SPA 兜底：Accept: text/markdown 时返回站点 markdown 说明。
func (s *server) markdownNegotiationMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
			acceptsMarkdown(r) {
			if !s.isMarkdownNegotiablePath(r.URL.Path) {
				s.writeAPIError(w, r, http.StatusNotFound, errorCodeNotFound, nil)
				return
			}
			s.writeSiteMarkdown(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// siteMarkdownDocument 返回站点的 markdown 说明（面向 Agent 的首页入口）。
func (s *server) siteMarkdownDocument(r *http.Request) string {
	origin := s.siteOrigin(r)
	return fmt.Sprintf(`# RepoSentinel

自托管的 GitHub 仓库值守平台：通过 Webhook 实时接收 Issue / PR / Actions / 安全告警，
经规则引擎推送 Telegram 或 HTTP Webhook，可选智能简报与安全告警分诊。

## 使用入口

- 管理台（登录后）：%[1]s/
- 登录：%[1]s/login
- 首次设置：%[1]s/setup

## 面向 Agent 的资源

- 认证与注册说明：%[1]s/auth.md
- OpenAPI 接口描述：%[1]s/openapi.json
- API 目录（RFC 9727）：%[1]s/.well-known/api-catalog
- 授权服务器：%[1]s/.well-known/oauth-authorization-server
- 受保护资源：%[1]s/.well-known/oauth-protected-resource
- MCP 网关（Streamable HTTP）：%[1]s/mcp
- MCP Server Card：%[1]s/.well-known/mcp/server-card.json
- 技能索引：%[1]s/.well-known/agent-skills/index.json
- 站点地图：%[1]s/sitemap.xml
- 健康检查：%[1]s/health/ready

## 数据模型（简）

管理台围绕仓库（Repository）组织：Issue/PR（WorkItem）、Actions 运行（WorkflowRun）、
安全告警（SecurityAlert）与事件流（Event），通知经 Outbox 投递并可查看状态。
`, origin)
}

// markdownTokenCount 估算 markdown 文本的 token 数（按空白分词）。
func markdownTokenCount(markdown string) int {
	return len(strings.Fields(markdown))
}

// writeSiteMarkdown 以 text/markdown 输出站点说明并附带 token 计数头。
func (s *server) writeSiteMarkdown(w http.ResponseWriter, r *http.Request) {
	body := s.siteMarkdownDocument(r)
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Markdown-Tokens", strconv.Itoa(markdownTokenCount(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

// openAPISpec 构建 OpenAPI 3.1 描述（随 Origin 动态生成）。
func (s *server) openAPISpec(r *http.Request) map[string]any {
	origin := s.siteOrigin(r)
	ref := func(name string) map[string]any { return map[string]any{"$ref": "#/components/schemas/" + name} }
	jsonResponse := func(description string, schema map[string]any) map[string]any {
		return map[string]any{
			"description": description,
			"content": map[string]any{
				"application/json": map[string]any{"schema": schema},
			},
		}
	}
	listResponse := func(itemSchema map[string]any) map[string]any {
		return jsonResponse("分页列表", map[string]any{
			"type": "object",
			"properties": map[string]any{
				"items":    map[string]any{"type": "array", "items": itemSchema},
				"page":     map[string]any{"type": "integer"},
				"per_page": map[string]any{"type": "integer"},
				"total":    map[string]any{"type": "integer"},
			},
		})
	}
	errorResponse := func() map[string]any {
		return jsonResponse("错误响应", ref("Error"))
	}
	authed := map[string]any{"bearerAuth": []string{}}
	adminSession := map[string]any{"adminSessionAuth": []string{}}
	adminMutation := map[string]any{"adminSessionAuth": []string{}, "csrfToken": []string{}}

	paths := map[string]any{
		"/health/live": map[string]any{
			"get": map[string]any{
				"summary":     "存活检查",
				"operationId": "healthLive",
				"responses": map[string]any{
					"200": jsonResponse("存活", map[string]any{
						"type":       "object",
						"properties": map[string]any{"status": map[string]any{"type": "string", "enum": []string{"ok"}}},
					}),
				},
			},
		},
		"/health/ready": map[string]any{
			"get": map[string]any{
				"summary":     "就绪检查",
				"operationId": "healthReady",
				"responses": map[string]any{
					"200": jsonResponse("就绪", map[string]any{
						"type":       "object",
						"properties": map[string]any{"status": map[string]any{"type": "string", "enum": []string{"ready"}}},
					}),
					"503": jsonResponse("未就绪", map[string]any{
						"type":       "object",
						"properties": map[string]any{"status": map[string]any{"type": "string", "enum": []string{"not_ready"}}},
					}),
				},
			},
		},
		"/metrics": map[string]any{
			"get": map[string]any{
				"summary":     "Prometheus 指标（可选 Bearer Token）",
				"operationId": "metrics",
				"responses": map[string]any{
					"200": map[string]any{
						"description": "Prometheus 文本格式指标",
						"content": map[string]any{
							"text/plain": map[string]any{"schema": map[string]any{"type": "string"}},
						},
					},
				},
			},
		},
		"/oauth/token": map[string]any{
			"post": map[string]any{
				"summary":     "OAuth 2.0 client_credentials 令牌签发",
				"operationId": "oauthToken",
				"requestBody": map[string]any{
					"required": true,
					"content": map[string]any{
						"application/x-www-form-urlencoded": map[string]any{
							"schema": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"grant_type":    map[string]any{"type": "string", "enum": []string{"client_credentials"}},
									"client_id":     map[string]any{"type": "string"},
									"client_secret": map[string]any{"type": "string", "format": "password"},
								},
								"required": []string{"grant_type", "client_id", "client_secret"},
							},
						},
					},
				},
				"responses": map[string]any{
					"200": jsonResponse("令牌", map[string]any{
						"type": "object",
						"properties": map[string]any{
							"access_token": map[string]any{"type": "string"},
							"token_type":   map[string]any{"type": "string", "enum": []string{"Bearer"}},
							"expires_in":   map[string]any{"type": "integer"},
							"scope":        map[string]any{"type": "string"},
						},
					}),
					"400": jsonResponse("grant_type 不支持或请求非法", map[string]any{"type": "object"}),
					"401": jsonResponse("客户端凭据无效", map[string]any{"type": "object"}),
				},
			},
		},
		"/oauth/jwks": map[string]any{
			"get": map[string]any{
				"summary":     "OAuth 密钥标识发现（kid/算法，不携带密钥材料）",
				"operationId": "oauthJwks",
				"responses": map[string]any{
					"200": jsonResponse("JWKS", map[string]any{
						"type":       "object",
						"properties": map[string]any{"keys": map[string]any{"type": "array"}},
					}),
				},
			},
		},
		"/api/v1/setup/status": map[string]any{
			"get": map[string]any{
				"summary":     "首次设置状态",
				"operationId": "setupStatus",
				"responses": map[string]any{
					"200": jsonResponse("状态", ref("SetupStatus")),
				},
			},
		},
		"/api/v1/setup": map[string]any{
			"post": map[string]any{
				"summary":     "创建初始管理员",
				"operationId": "setup",
				"requestBody": map[string]any{
					"required": true,
					"content": map[string]any{
						"application/json": map[string]any{"schema": ref("SetupRequest")},
					},
				},
				"responses": map[string]any{
					"200": jsonResponse("创建成功", ref("AuthResponse")),
					"409": errorResponse(),
				},
			},
		},
		"/api/v1/auth/login": map[string]any{
			"post": map[string]any{
				"summary":     "管理员登录",
				"operationId": "authLogin",
				"requestBody": map[string]any{
					"required": true,
					"content": map[string]any{
						"application/json": map[string]any{"schema": ref("LoginRequest")},
					},
				},
				"responses": map[string]any{
					"200": jsonResponse("登录成功", ref("AuthResponse")),
					"401": errorResponse(),
					"429": errorResponse(),
				},
			},
		},
		"/api/v1/auth/session": map[string]any{
			"get": map[string]any{
				"summary":     "当前会话",
				"operationId": "authSession",
				"security":    []any{authed},
				"responses": map[string]any{
					"200": jsonResponse("会话信息", ref("AuthResponse")),
					"401": errorResponse(),
				},
			},
		},
		"/api/v1/system/version": map[string]any{
			"get": map[string]any{
				"summary":     "版本信息",
				"operationId": "systemVersion",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("版本信息", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/system/build-info": map[string]any{
			"get": map[string]any{
				"summary":     "公开极简构建信息（仅版本号）",
				"operationId": "systemBuildInfo",
				// 公开端点：登录页页脚展示真实构建版本，不要求认证。
				"responses": map[string]any{"200": jsonResponse("构建信息", map[string]any{
					"type":       "object",
					"properties": map[string]any{"version": map[string]any{"type": "string"}},
				})},
			},
		},
		"/api/v1/system/capabilities": map[string]any{
			"get": map[string]any{
				"summary":     "运行时能力矩阵（真实版本与启用渠道）",
				"operationId": "systemCapabilities",
				"security":    []any{authed},
				"responses": map[string]any{"200": jsonResponse("能力清单", map[string]any{
					"type": "object",
					"properties": map[string]any{
						"version":            map[string]any{"type": "string"},
						"commit":             map[string]any{"type": "string"},
						"enabled_channels":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"supported_channels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"features": map[string]any{"type": "array", "items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"name":        map[string]any{"type": "string"},
								"category":    map[string]any{"type": "string"},
								"description": map[string]any{"type": "string"},
								"status":      map[string]any{"type": "string", "enum": []string{"active", "unavailable"}},
							},
						}},
					},
				})},
			},
		},
		"/api/v1/dashboard": map[string]any{
			"get": map[string]any{
				"summary":     "概览统计",
				"operationId": "dashboard",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("统计", ref("DashboardStats"))},
			},
		},
		"/api/v1/stats/star-trend": map[string]any{
			"get": map[string]any{
				"summary":     "Star 增长趋势",
				"operationId": "starTrend",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "days", "in": "query", "schema": map[string]any{"type": "integer", "enum": []int{7, 30, 90, 0}}},
				},
				"responses": map[string]any{"200": jsonResponse("按日趋势", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/repositories": map[string]any{
			"get": map[string]any{
				"summary":     "仓库列表",
				"operationId": "listRepositories",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "type", "in": "query", "schema": map[string]any{"type": "string"}},
					map[string]any{"name": "page", "in": "query", "schema": map[string]any{"type": "integer"}},
					map[string]any{"name": "per_page", "in": "query", "schema": map[string]any{"type": "integer"}},
				},
				"responses": map[string]any{"200": listResponse(ref("Repository"))},
			},
		},
		"/api/v1/repositories/external": map[string]any{
			"post": map[string]any{
				"summary":     "添加外部公开仓库",
				"operationId": "addExternalRepository",
				"security":    []any{authed},
				"responses": map[string]any{
					"201": jsonResponse("已添加", ref("Repository")),
					"200": jsonResponse("该仓库已在外部公开仓库列表中（幂等，不重置同步状态，响应体含 already_registered: true）", ref("Repository")),
					"409": errorResponse(),
				},
			},
		},
		"/api/v1/work-items": map[string]any{
			"get": map[string]any{
				"summary":     "Issue/PR 列表",
				"operationId": "listWorkItems",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "kind", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"issue", "pull_request"}}},
					map[string]any{"name": "state", "in": "query", "schema": map[string]any{"type": "string"}},
					map[string]any{"name": "repository_id", "in": "query", "schema": map[string]any{"type": "string"}},
					map[string]any{"name": "page", "in": "query", "schema": map[string]any{"type": "integer"}},
					map[string]any{"name": "per_page", "in": "query", "schema": map[string]any{"type": "integer"}},
				},
				"responses": map[string]any{"200": listResponse(ref("WorkItem"))},
			},
		},
		"/api/v1/work-items/{id}/ai-review": map[string]any{
			"get": map[string]any{
				"summary":     "获取指定 PR 的 AI 审查报告",
				"operationId": "getWorkItemAIReview",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
				},
				"responses": map[string]any{"200": jsonResponse("AI 审查结果", ref("CodeReviewResult")), "404": errorResponse()},
			},
			"post": map[string]any{
				"summary":     "手动触发指定 PR 的 AI 代码审查（异步入队）",
				"operationId": "triggerWorkItemAIReview",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
				},
				"responses": map[string]any{
					// 审查管线异步执行（同步执行会超过 HTTP WriteTimeout）：
					// 202 返回排队回执，凭 head_sha 轮询 GET 同端点比对 head_sha/reviewed_at。
					"202": map[string]any{
						"description": "审查任务已排队；轮询 GET 同端点直至报告的 head_sha 与 reviewed_at 更新",
						"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"status":       map[string]any{"type": "string", "enum": []string{"queued"}},
								"work_item_id": map[string]any{"type": "string"},
								"head_sha":     map[string]any{"type": "string"},
							},
							"required": []string{"status", "work_item_id", "head_sha"},
						}}},
					},
					"400": errorResponse(), "404": errorResponse(),
					"409": errorResponse(), "503": errorResponse(),
				},
			},
		},
		"/api/v1/work-items/{id}/ai-triage": map[string]any{
			"get": map[string]any{
				"summary":     "获取指定 Issue 的 AI 分诊与首响应建议",
				"operationId": "getWorkItemAITriage",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
				},
				"responses": map[string]any{"200": jsonResponse("AI 分诊与首响应结果", ref("IssueTriageResult")), "404": errorResponse()},
			},
			"post": map[string]any{
				"summary":     "手动触发指定 Issue 的 AI 智能分诊与首响应建议",
				"operationId": "triggerWorkItemAITriage",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
				},
				"responses": map[string]any{
					"202": jsonResponse("分诊任务已入队", ref("AITriageReceipt")),
					"400": errorResponse(), "403": errorResponse(), "404": errorResponse(), "409": errorResponse(), "503": errorResponse(),
				},
			},
		},
		"/api/v1/workflow-runs": map[string]any{
			"get": map[string]any{
				"summary":     "Actions 运行列表",
				"operationId": "listWorkflowRuns",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "conclusion", "in": "query", "schema": map[string]any{"type": "string"}},
					map[string]any{"name": "repository_id", "in": "query", "schema": map[string]any{"type": "string"}},
					map[string]any{"name": "page", "in": "query", "schema": map[string]any{"type": "integer"}},
					map[string]any{"name": "per_page", "in": "query", "schema": map[string]any{"type": "integer"}},
				},
				"responses": map[string]any{"200": listResponse(ref("WorkflowRun"))},
			},
		},
		"/api/v1/security-alerts": map[string]any{
			"get": map[string]any{
				"summary":     "安全告警列表",
				"operationId": "listSecurityAlerts",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "state", "in": "query", "schema": map[string]any{"type": "string"}},
					map[string]any{"name": "severity", "in": "query", "schema": map[string]any{"type": "string"}},
					map[string]any{"name": "page", "in": "query", "schema": map[string]any{"type": "integer"}},
					map[string]any{"name": "per_page", "in": "query", "schema": map[string]any{"type": "integer"}},
				},
				"responses": map[string]any{"200": listResponse(ref("SecurityAlert"))},
			},
		},
		"/api/v1/events": map[string]any{
			"get": map[string]any{
				"summary":     "事件流",
				"operationId": "listEvents",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "repository_id", "in": "query", "schema": map[string]any{"type": "string"}},
					map[string]any{"name": "kind", "in": "query", "schema": map[string]any{"type": "string"}},
					map[string]any{"name": "page", "in": "query", "schema": map[string]any{"type": "integer"}},
					map[string]any{"name": "per_page", "in": "query", "schema": map[string]any{"type": "integer"}},
				},
				"responses": map[string]any{"200": listResponse(ref("Event"))},
			},
		},
		"/api/v1/notifications/outbox": map[string]any{
			"get": map[string]any{
				"summary":     "通知发件箱",
				"operationId": "listOutbox",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "status", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"pending", "sending", "sent", "failed", "dead"}}},
					map[string]any{"name": "channel_type", "in": "query", "schema": map[string]any{"type": "string"}},
					map[string]any{"name": "page", "in": "query", "schema": map[string]any{"type": "integer"}},
					map[string]any{"name": "per_page", "in": "query", "schema": map[string]any{"type": "integer"}},
				},
				"responses": map[string]any{"200": listResponse(map[string]any{"type": "object"})},
			},
		},
		"/api/v1/notifications/channels": map[string]any{
			"get": map[string]any{
				"summary":     "通知渠道",
				"operationId": "listChannels",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("渠道列表", map[string]any{"type": "array", "items": map[string]any{"type": "object"}})},
			},
		},
		"/api/v1/github/installations": map[string]any{
			"get": map[string]any{
				"summary":     "GitHub App 安装列表",
				"operationId": "listInstallations",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("安装列表", map[string]any{"type": "array", "items": map[string]any{"type": "object"}})},
			},
		},
		"/api/v1/github/installations/{id}/scope": map[string]any{
			"put": map[string]any{
				"summary":     "设置 GitHub App 安装模块作用域",
				"operationId": "putInstallationScope",
				"security":    []any{authed},
				"parameters":  []any{map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "integer", "format": "int64"}}},
				"responses":   map[string]any{"204": map[string]any{"description": "已保存"}},
			},
		},
		"/api/v1/github/installations/{id}/capabilities": map[string]any{
			"get": map[string]any{
				"summary":     "获取 GitHub App 账户模块能力矩阵（含继承来源与五层语义）",
				"operationId": "getInstallationCapabilities",
				"security":    []any{adminSession},
				"parameters":  []any{map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "integer", "format": "int64"}}},
				"responses":   map[string]any{"200": jsonResponse("账户模块能力矩阵", map[string]any{"type": "object"})},
			},
			"put": map[string]any{
				"summary":     "更新 GitHub App 账户或指定仓库的模块能力策略（带审计）",
				"operationId": "putInstallationCapabilities",
				"security":    []any{adminMutation},
				"parameters":  []any{map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "integer", "format": "int64"}}},
				"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
					"type": "object", "required": []string{"module"}, "properties": map[string]any{
						"module":              map[string]any{"type": "string", "enum": store.AllCapabilityModules},
						"repository_id":       map[string]any{"type": "string", "description": "留空时更新账户策略，指定仓库时必须属于该安装"},
						"reset":               map[string]any{"type": "boolean", "description": "为 true 时清除显式配置并恢复继承"},
						"enabled":             map[string]any{"type": "boolean"},
						"auto_enabled":        map[string]any{"type": "boolean"},
						"manual_read_enabled": map[string]any{"type": "boolean"},
						"write_enabled":       map[string]any{"type": "boolean"},
					},
				}}}},
				"responses": map[string]any{
					"200": jsonResponse("更新范围内的模块能力解析结果", map[string]any{"type": "object"}),
					"400": errorResponse(), "403": errorResponse(), "404": errorResponse(), "409": errorResponse(), "413": errorResponse(), "415": errorResponse(),
				},
			},
		},
		"/api/v1/github/monitor-cleanup": map[string]any{
			"get": map[string]any{
				"summary":     "列出组织值守清理范围和归属未确认的历史仓库",
				"operationId": "monitorCleanupTargets",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("组织安装与未确认仓库", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/github/monitor-cleanup/{id}": map[string]any{
			"post": map[string]any{
				"summary":     "预览或执行组织值守数据清理",
				"operationId": "monitorCleanup",
				"security":    []any{authed},
				"parameters":  []any{map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "integer", "format": "int64"}}},
				"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
					"type": "object", "required": []string{"mode"}, "properties": map[string]any{
						"mode":                 map[string]any{"type": "string", "enum": []string{"stop", "baseline", "all"}},
						"confirmation":         map[string]any{"type": "string", "description": "留空时仅预览"},
						"confirm_installation": map[string]any{"type": "string", "description": "永久删除需输入安装 ID"},
					},
				}}}},
				"responses": map[string]any{
					"200": jsonResponse("清理预览", map[string]any{"type": "object"}),
					"204": map[string]any{"description": "已提交"},
					"409": map[string]any{"description": "范围已变化，请重新预览"},
				},
			},
		},
		"/api/v1/github/config": map[string]any{
			"get": map[string]any{
				"summary":     "GitHub 配置（掩码）",
				"operationId": "getGitHubConfig",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("配置", map[string]any{"type": "object"})},
			},
			"put": map[string]any{
				"summary":     "保存 GitHub 配置",
				"operationId": "putGitHubConfig",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("配置", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/ai/config": map[string]any{
			"get": map[string]any{
				"summary":     "AI 配置（掩码）",
				"operationId": "getAIConfig",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("配置", map[string]any{"type": "object"})},
			},
			"put": map[string]any{
				"summary":     "保存 AI 配置",
				"operationId": "putAIConfig",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("配置", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/starred-releases/config": map[string]any{
			"get": map[string]any{
				"summary":     "Star Release 追踪配置",
				"operationId": "getStarredReleasesConfig",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("配置", map[string]any{"type": "object"})},
			},
			"put": map[string]any{
				"summary":     "保存 Star Release 追踪配置",
				"operationId": "putStarredReleasesConfig",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("配置", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/starred-releases/trackers": map[string]any{
			"get": map[string]any{
				"summary":     "Star Release 追踪列表",
				"operationId": "listStarredTrackers",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "page", "in": "query", "schema": map[string]any{"type": "integer"}},
					map[string]any{"name": "per_page", "in": "query", "schema": map[string]any{"type": "integer"}},
				},
				"responses": map[string]any{"200": listResponse(map[string]any{"type": "object"})},
			},
		},
		"/api/v1/system/settings": map[string]any{
			"get": map[string]any{
				"summary":     "系统设置",
				"operationId": "getSystemSettings",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("设置", map[string]any{"type": "object"})},
			},
			"put": map[string]any{
				"summary":     "更新系统设置",
				"operationId": "putSystemSettings",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("设置", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/notifications/outbox/retry-dead": map[string]any{
			"post": map[string]any{
				"summary":     "批量重试死信通知",
				"operationId": "retryDeadOutbox",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("重试结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/notifications/outbox/{id}/retry": map[string]any{
			"post": map[string]any{
				"summary":     "重试单条死信通知",
				"operationId": "retryOutboxItem",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
				},
				"responses": map[string]any{"200": jsonResponse("重试结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/repositories/{id}": map[string]any{
			"delete": map[string]any{
				"summary":     "删除仓库",
				"operationId": "deleteRepository",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
				},
				"responses": map[string]any{"200": jsonResponse("删除结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/repositories/{id}/activate": map[string]any{
			"post": map[string]any{
				"summary":     "激活仓库（完成基线）",
				"operationId": "activateRepository",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
				},
				"responses": map[string]any{"200": jsonResponse("激活结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/repositories/{id}/reconcile": map[string]any{
			"post": map[string]any{
				"summary":     "触发单仓对账",
				"operationId": "reconcileRepository",
				"security":    []any{authed},
				"parameters": []any{
					map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
				},
				"responses": map[string]any{"200": jsonResponse("对账触发结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/sync/reconcile": map[string]any{
			"post": map[string]any{
				"summary":     "手动触发系统对账",
				"operationId": "manualReconcile",
				"security":    []any{authed},
				"responses":   map[string]any{"200": jsonResponse("对账触发结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/auth/login/2fa": map[string]any{
			"post": map[string]any{
				"summary":   "二次验证登录",
				"responses": map[string]any{"200": jsonResponse("登录成功", map[string]any{"$ref": "#/components/schemas/AuthResponse"})},
			},
		},
		"/api/v1/auth/logout": map[string]any{
			"post": map[string]any{
				"summary":   "登出当前会话",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("登出成功", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/auth/password": map[string]any{
			"post": map[string]any{
				"summary":   "修改管理员密码",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("密码修改结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/admin/2fa": map[string]any{
			"get": map[string]any{
				"summary":   "获取管理员 2FA 状态",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("2FA 状态", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/admin/2fa/setup": map[string]any{
			"post": map[string]any{
				"summary":   "生成 2FA 密钥与二维码",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("2FA 初始化数据", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/admin/2fa/enable": map[string]any{
			"post": map[string]any{
				"summary":   "启用 2FA",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("启用结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/admin/2fa/disable": map[string]any{
			"post": map[string]any{
				"summary":   "关闭 2FA",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("关闭结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/events/stream": map[string]any{
			"get": map[string]any{
				"summary":   "实时事件 SSE 流",
				"security":  []any{authed},
				"responses": map[string]any{"200": map[string]any{"description": "Server-Sent Events"}},
			},
		},
		"/api/v1/system/health": map[string]any{
			"get": map[string]any{
				"summary":   "系统运行健康摘要",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("系统健康状态", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/system/version/check": map[string]any{
			"post": map[string]any{
				"summary":   "手动检查新版本",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("版本检查结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/system/plugins": map[string]any{
			"get": map[string]any{
				"summary":   "列出已注册通知/能力扩展",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("扩展列表", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/system/jev": map[string]any{
			"get": map[string]any{
				"summary":   "获取 Jev 运行配置",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("Jev 配置", map[string]any{"type": "object"})},
			},
			"put": map[string]any{
				"summary":   "更新 Jev 运行配置",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("更新后的 Jev 配置", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/system/jev/test": map[string]any{
			"post": map[string]any{
				"summary":   "测试 Jev 连通性",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("Jev 测试结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/jev/config": map[string]any{
			"get": map[string]any{
				"summary":   "获取 Jev 运行配置",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("Jev 配置", map[string]any{"type": "object"})},
			},
			"put": map[string]any{
				"summary":   "更新 Jev 运行配置",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("更新后的 Jev 配置", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/jev/test": map[string]any{
			"post": map[string]any{
				"summary":   "测试 Jev 连通性",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("Jev 测试结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/ai/test": map[string]any{
			"post": map[string]any{
				"summary":   "测试 AI 推理连通性",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("AI 测试结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/notifications/channels/{type}": map[string]any{
			"put": map[string]any{
				"summary":   "创建或更新指定类型通知渠道",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("渠道详情", map[string]any{"type": "object"})},
			},
			"delete": map[string]any{
				"summary":   "删除指定类型通知渠道",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("删除结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/notifications/channels/{type}/test": map[string]any{
			"post": map[string]any{
				"summary":   "发送单渠道测试通知",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("测试结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/notifications/channels/{type}/toggle": map[string]any{
			"patch": map[string]any{
				"summary":   "切换渠道启用或免打扰状态",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("切换结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/notifications/channels/test-all": map[string]any{
			"post": map[string]any{
				"summary":   "测试全部已启用通知渠道",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("测试汇总", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/notifications/metrics": map[string]any{
			"get": map[string]any{
				"summary":   "获取通知投递指标与熔断状态",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("通知指标", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/notifications/backup": map[string]any{
			"get": map[string]any{
				"summary":   "导出通知配置脱敏备份",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("配置备份", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/notifications/sla": map[string]any{
			"get": map[string]any{
				"summary":   "获取通知 SLA 与延迟分位",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("通知 SLA", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/digest/history": map[string]any{
			"get": map[string]any{
				"summary":   "获取定期摘要发送历史",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("摘要历史", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/widget/status": map[string]any{
			"get": map[string]any{
				"summary":   "获取紧凑状态微件数据",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("状态微件", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/github/manifest": map[string]any{
			"get": map[string]any{
				"summary":   "获取 GitHub App Manifest",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("App Manifest", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/github/manifest/exchange": map[string]any{
			"post": map[string]any{
				"summary":   "用临时 code 兑换 GitHub App 凭据",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("兑换结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/github/sync-repositories": map[string]any{
			"post": map[string]any{
				"summary":   "从 GitHub Installation 同步仓库目录",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("同步结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/starred-releases/sync": map[string]any{
			"post": map[string]any{
				"summary":   "手动触发 Starred Releases 同步与轮询",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("同步结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/starred-releases/trackers/{id}/state": map[string]any{
			"post": map[string]any{
				"summary":   "更新 Star 追踪器状态",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("更新结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/starred-releases/trackers/{id}": map[string]any{
			"delete": map[string]any{
				"summary":   "删除 Star 追踪记录（仅限不可用/已停用终态）",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("删除结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/webhook-deliveries": map[string]any{
			"get": map[string]any{
				"summary":   "分页查询 Webhook 投递审计记录",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("Webhook 投递列表", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/webhook-deliveries/{id}": map[string]any{
			"get": map[string]any{
				"summary":   "获取单条 Webhook 投递详情",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("Webhook 投递详情", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/webhook-deliveries/{id}/replay": map[string]any{
			"post": map[string]any{
				"summary":   "重放单条 Webhook 投递",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("重放结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/stats/actions-insights": map[string]any{
			"get": map[string]any{
				"summary":   "获取 Actions 构建洞察统计",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("Actions 洞察", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/stats/health": map[string]any{
			"get": map[string]any{
				"summary":   "获取仓库健康度统计",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("仓库健康统计", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/rules/dry-run": map[string]any{
			"post": map[string]any{
				"summary":   "通知规则演练（不写库不外发）",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("演练结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/repositories/{id}/settings": map[string]any{
			"patch": map[string]any{
				"summary":   "更新单仓库监控能力开关",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("仓库配置", map[string]any{"$ref": "#/components/schemas/Repository"})},
			},
		},
		"/api/v1/work-items/{id}": map[string]any{
			"delete": map[string]any{
				"summary":   "删除工作项记录",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("删除结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/work-items/{id}/ignored": map[string]any{
			"patch": map[string]any{
				"summary":   "切换工作项忽略状态",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("更新结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/work-items/batch-ignore": map[string]any{
			"post": map[string]any{
				"summary":   "批量忽略或取消忽略工作项",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("批量结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/workflow-runs/{id}/ignored": map[string]any{
			"patch": map[string]any{
				"summary":   "切换 Workflow Run 忽略状态",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("更新结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/security-alerts/{id}/ignored": map[string]any{
			"patch": map[string]any{
				"summary":   "切换安全告警忽略状态",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("更新结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/chatops/web-action": map[string]any{
			"post": map[string]any{
				"summary":   "从管理台执行交互式维护动作",
				"security":  []any{authed},
				"responses": map[string]any{"200": jsonResponse("执行结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/tma/dashboard": map[string]any{
			"get": map[string]any{
				"summary":   "Telegram Mini App 仪表盘摘要",
				"responses": map[string]any{"200": jsonResponse("TMA 摘要", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/tma/events/{id}": map[string]any{
			"get": map[string]any{
				"summary":   "Telegram Mini App 事件详情",
				"responses": map[string]any{"200": jsonResponse("事件详情", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/tma/events/{id}/diff": map[string]any{
			"get": map[string]any{
				"summary":   "Telegram Mini App PR Diff 视图",
				"responses": map[string]any{"200": jsonResponse("Diff 视图", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/tma/events/{id}/logs": map[string]any{
			"get": map[string]any{
				"summary":   "Telegram Mini App 构建日志片段",
				"responses": map[string]any{"200": jsonResponse("日志片段", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/tma/actions": map[string]any{
			"post": map[string]any{
				"summary":   "Telegram Mini App 交互动作执行",
				"responses": map[string]any{"200": jsonResponse("动作结果", map[string]any{"type": "object"})},
			},
		},
		"/api/v1/tma/quiet-hours": map[string]any{
			"post": map[string]any{
				"summary":   "Telegram Mini App 免打扰开关",
				"responses": map[string]any{"200": jsonResponse("更新结果", map[string]any{"type": "object"})},
			},
		},
	}

	stringProps := func(props map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": props}
	}
	schemas := map[string]any{
		"Error": stringProps(map[string]any{
			"error_code": map[string]any{"type": "string"},
			"message":    map[string]any{"type": "string"},
		}),
		"SetupStatus": stringProps(map[string]any{
			"required": map[string]any{"type": "boolean"},
		}),
		"SetupRequest": stringProps(map[string]any{
			"username": map[string]any{"type": "string"},
			"password": map[string]any{"type": "string", "format": "password"},
		}),
		"LoginRequest": stringProps(map[string]any{
			"username": map[string]any{"type": "string"},
			"password": map[string]any{"type": "string", "format": "password"},
		}),
		"AuthResponse": stringProps(map[string]any{
			"admin":   map[string]any{"type": "object"},
			"session": map[string]any{"type": "object"},
		}),
		"DashboardStats": stringProps(map[string]any{
			"open_issues":      map[string]any{"type": "integer"},
			"open_pulls":       map[string]any{"type": "integer"},
			"failed_actions":   map[string]any{"type": "integer"},
			"open_security":    map[string]any{"type": "integer"},
			"events_24h":       map[string]any{"type": "integer"},
			"outbox_dead":      map[string]any{"type": "integer"},
			"repos_active":     map[string]any{"type": "integer"},
			"repos_baseline":   map[string]any{"type": "integer"},
			"channels_enabled": map[string]any{"type": "integer"},
			"freshness":        map[string]any{"type": "object"},
		}),
		"Repository": stringProps(map[string]any{
			"id":              map[string]any{"type": "string"},
			"type":            map[string]any{"type": "string"},
			"sync_status":     map[string]any{"type": "string"},
			"full_name":       map[string]any{"type": "string"},
			"is_archived":     map[string]any{"type": "boolean"},
			"is_private":      map[string]any{"type": "boolean"},
			"monitor_enabled": map[string]any{"type": "boolean"},
			"html_url":        map[string]any{"type": "string"},
			"default_branch":  map[string]any{"type": "string"},
		}),
		"WorkItem": stringProps(map[string]any{
			"id":                   map[string]any{"type": "string"},
			"repository_full_name": map[string]any{"type": "string"},
			"number":               map[string]any{"type": "integer"},
			"kind":                 map[string]any{"type": "string"},
			"state":                map[string]any{"type": "string"},
			"title":                map[string]any{"type": "string"},
			"author":               map[string]any{"type": "string"},
			"draft":                map[string]any{"type": "boolean"},
			"merged":               map[string]any{"type": "boolean"},
			"html_url":             map[string]any{"type": "string"},
			"ignored":              map[string]any{"type": "boolean"},
		}),
		"IssueTriageResult": stringProps(map[string]any{
			"category":          map[string]any{"type": "string"},
			"priority":          map[string]any{"type": "string"},
			"summary":           map[string]any{"type": "string"},
			"missing_details":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"suggested_reply":   map[string]any{"type": "string"},
			"confidence":        map[string]any{"type": "integer"},
			"maintainer_action": map[string]any{"type": "string"},
			"suspected_module":  map[string]any{"type": "string"},
			"is_self_issue":     map[string]any{"type": "boolean"},
			"triaged_at":        map[string]any{"type": "string", "format": "date-time"},
		}),
		"AITriageReceipt": stringProps(map[string]any{
			"status":       map[string]any{"type": "string", "example": "queued"},
			"work_item_id": map[string]any{"type": "string"},
		}),
		"CodeReviewResult": stringProps(map[string]any{
			"summary":            map[string]any{"type": "string"},
			"score":              map[string]any{"type": "integer"},
			"confidence":         map[string]any{"type": "integer"},
			"category":           map[string]any{"type": "string"},
			"merge_risk":         map[string]any{"type": "string"},
			"maintainer_verdict": map[string]any{"type": "string"},
			"maintainer_action":  map[string]any{"type": "string"},
			"maintainer_tip":     map[string]any{"type": "string"},
			"effort_estimate":    map[string]any{"type": "string"},
			"quick_command":      map[string]any{"type": "string"},
			"is_self_pr":         map[string]any{"type": "boolean"},
			"sensitive_assets":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"security_risks":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"breaking_risks":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"code_smells":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"missing_tests":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"suggestions": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"title":          map[string]any{"type": "string"},
						"file_path":      map[string]any{"type": "string"},
						"description":    map[string]any{"type": "string"},
						"suggested_code": map[string]any{"type": "string"},
					},
				},
			},
			"reviewed_at":     map[string]any{"type": "string", "format": "date-time"},
			"commented_on_pr": map[string]any{"type": "boolean"},
			"diff_truncated":  map[string]any{"type": "boolean"},
			"head_sha":        map[string]any{"type": "string"},
		}),
		"WorkflowRun": stringProps(map[string]any{
			"id":                   map[string]any{"type": "string"},
			"repository_full_name": map[string]any{"type": "string"},
			"workflow_name":        map[string]any{"type": "string"},
			"run_number":           map[string]any{"type": "integer"},
			"event":                map[string]any{"type": "string"},
			"head_branch":          map[string]any{"type": "string"},
			"head_sha":             map[string]any{"type": "string"},
			"status":               map[string]any{"type": "string"},
			"conclusion":           map[string]any{"type": "string"},
			"actor":                map[string]any{"type": "string"},
			"html_url":             map[string]any{"type": "string"},
			"ignored":              map[string]any{"type": "boolean"},
		}),
		"SecurityAlert": stringProps(map[string]any{
			"id":                   map[string]any{"type": "string"},
			"repository_full_name": map[string]any{"type": "string"},
			"alert_kind":           map[string]any{"type": "string"},
			"alert_number":         map[string]any{"type": "integer"},
			"state":                map[string]any{"type": "string"},
			"severity":             map[string]any{"type": "string"},
			"rule_or_dependency":   map[string]any{"type": "string"},
			"html_url":             map[string]any{"type": "string"},
			"ignored":              map[string]any{"type": "boolean"},
		}),
		"Event": stringProps(map[string]any{
			"id":          map[string]any{"type": "string"},
			"source":      map[string]any{"type": "string"},
			"kind":        map[string]any{"type": "string"},
			"action":      map[string]any{"type": "string"},
			"title":       map[string]any{"type": "string"},
			"severity":    map[string]any{"type": "string"},
			"actor":       map[string]any{"type": "string"},
			"occurred_at": map[string]any{"type": "string", "format": "date-time"},
		}),
	}

	for _, endpoint := range []struct{ path, method, operation, code string }{
		{"/overview", "get", "getForkSyncOverview", "200"},
		{"/settings", "get", "getForkSyncSettings", "200"},
		{"/settings", "put", "updateForkSyncSettings", "200"},
		{"/repositories", "get", "listForkSyncRepositories", "200"},
		{"/repositories/{repoID}/branches", "get", "listForkSyncBranches", "200"},
		{"/repositories/{repoID}/mappings", "get", "getForkSyncMappings", "200"},
		{"/repositories/{repoID}/mappings", "put", "updateForkSyncMappings", "200"},
		{"/repositories/{repoID}/mappings/{mappingID}/history", "get", "getForkSyncMappingHistory", "200"},
		{"/repositories/policy", "put", "updateForkSyncPolicy", "200"},
		{"/repositories/disable", "put", "disableForkSyncRepositories", "200"},
		{"/repositories/restore", "put", "restoreForkSyncRepositories", "200"},
		{"/runs", "get", "listForkSyncRuns", "200"},
		{"/runs", "post", "enqueueForkSyncRun", "202"},
		{"/runs/{id}", "get", "getForkSyncRun", "200"},
		{"/runs/{id}/cancel", "post", "cancelForkSyncRun", "202"},
		{"/runs/{id}/retry", "post", "retryForkSyncRun", "202"},
	} {
		path := "/api/v1/fork-sync" + endpoint.path
		entry, ok := paths[path].(map[string]any)
		if !ok {
			entry = map[string]any{}
			paths[path] = entry
		}
		operation := map[string]any{"operationId": endpoint.operation, "responses": map[string]any{endpoint.code: jsonResponse("Fork Sync", map[string]any{"type": "object"})}}
		if endpoint.method == "get" {
			operation["security"] = []any{authed}
		} else {
			operation["description"] = "需要管理员 Cookie 会话与 CSRF 令牌。"
		}
		var parameters []any
		for _, name := range []string{"id", "repoID", "mappingID"} {
			if strings.Contains(path, "{"+name+"}") {
				parameters = append(parameters, map[string]any{"name": name, "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
			}
		}
		if len(parameters) > 0 {
			operation["parameters"] = parameters
		}
		entry[endpoint.method] = operation
	}

	paths["/api/v1/tasks"] = map[string]any{
		"get": map[string]any{
			"operationId": "listTasks",
			"summary":     "聚合查询后台任务真实运行状态",
			"description": "需管理员 Cookie 会话。上游同步最多纳入最近 100 批，其他模块各返回一条运行状态。overview 在模块与时间筛选后、状态筛选与分页前计算。",
			"security":    []any{adminSession},
			"parameters": []any{
				map[string]any{"name": "module", "in": "query", "schema": map[string]any{"type": "string"}, "description": "按模块筛选（支持逗号分隔）"},
				map[string]any{"name": "status", "in": "query", "schema": map[string]any{"type": "string"}, "description": "按状态筛选（支持逗号分隔）"},
				map[string]any{"name": "from", "in": "query", "schema": map[string]any{"type": "string", "format": "date-time"}, "description": "起始时间（RFC3339）"},
				map[string]any{"name": "to", "in": "query", "schema": map[string]any{"type": "string", "format": "date-time"}, "description": "截止时间（RFC3339）"},
				map[string]any{"name": "page", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 1}},
				map[string]any{"name": "page_size", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}},
			},
			"responses": map[string]any{
				"200": jsonResponse("后台任务运行状态分页列表与概览", map[string]any{"type": "object"}),
				"400": jsonResponse("参数校验失败", map[string]any{"type": "object"}),
				"401": jsonResponse("未认证", map[string]any{"type": "object"}),
				"403": jsonResponse("仅管理员会话可访问", map[string]any{"type": "object"}),
			},
		},
	}

	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       "RepoSentinel 管理 API",
			"description": "自托管 GitHub 仓库值守平台的管理 API。Agent 可使用 OAuth 2.0 client_credentials 获取只读令牌。",
			"version":     s.dependencies.BuildInfo.Version,
		},
		"servers": []any{
			map[string]any{"url": origin},
		},
		"security": []any{},
		"paths":    paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]any{
					"type":         "http",
					"scheme":       "bearer",
					"bearerFormat": "JWT",
					"description":  "OAuth 2.0 client_credentials 签发的访问令牌（POST /oauth/token）。",
				},
				"adminSessionAuth": map[string]any{
					"type": "apiKey", "in": "cookie", "name": SessionCookieName,
				},
				"csrfToken": map[string]any{
					"type": "apiKey", "in": "header", "name": CSRFHeaderName,
					"description": "请求头值必须与管理员会话对应的 CSRF Cookie 匹配。",
				},
			},
			"schemas": schemas,
		},
	}
}

// handleOpenAPIJSON 输出当前实例的 OpenAPI 3.1 描述。
func (s *server) handleOpenAPIJSON(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/openapi+json; charset=utf-8")
	setDiscoveryHeaders(w)
	writeJSON(w, http.StatusOK, s.openAPISpec(r))
}
