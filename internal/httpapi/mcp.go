package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/oklog/ulid/v2"
)

const (
	// mcpDefaultProtocolVersion 是服务器默认支持的 MCP 协议版本。
	mcpDefaultProtocolVersion = "2025-06-18"
	// mcpMaxBodyBytes 限制 MCP 请求体大小。
	mcpMaxBodyBytes = 1 << 20
)

// mcpJSONRPCErrorCode 对齐 JSON-RPC 2.0 标准错误码。
const (
	mcpParseError     = -32700
	mcpInvalidRequest = -32600
	mcpMethodNotFound = -32601
	mcpInvalidParams  = -32602
	mcpInternalError  = -32603
)

// mcpTool 描述 MCP 工具（name/description/inputSchema 与执行函数）。
type mcpTool struct {
	name        string
	description string
	inputSchema map[string]any
	execute     func(context.Context, map[string]any) (any, error)
}

// mcpJSONRPCRequest 是最小 JSON-RPC 2.0 请求结构。
type mcpJSONRPCRequest struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      any            `json:"id"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params"`
}

// mcpTools 返回本站点暴露给 Agent 的只读工具集。
func (s *server) mcpTools() []mcpTool {
	emptySchema := map[string]any{"type": "object", "properties": map[string]any{}}
	return []mcpTool{
		{
			name:        "get_dashboard",
			description: "获取 RepoSentinel 概览统计：开放 Issue/PR、失败 Actions、开放安全告警、24 小时事件数、Outbox 死信、仓库与渠道状态。",
			inputSchema: emptySchema,
			execute: func(ctx context.Context, _ map[string]any) (any, error) {
				return s.dependencies.Store.Dashboard(ctx)
			},
		},
		{
			name:        "list_repositories",
			description: "列出仓库，可按 type=github_installation|external_public 过滤，支持分页。",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"type":     map[string]any{"type": "string", "enum": []string{"github_installation", "external_public"}},
					"page":     map[string]any{"type": "integer", "minimum": 1},
					"per_page": map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
			execute: func(ctx context.Context, args map[string]any) (any, error) {
				filter := mcpListFilter(args)
				filter.Kind = mcpStringArg(args, "type")
				items, page, err := s.dependencies.Store.Repositories().List(ctx, filter)
				if err != nil {
					return nil, err
				}
				return mcpListResult(items, page), nil
			},
		},
		{
			name:        "list_work_items",
			description: "列出 Issue/PR，可按 kind=issue|pull_request、state=open|closed、repository_id 过滤，支持分页。",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind":          map[string]any{"type": "string", "enum": []string{"issue", "pull_request"}},
					"state":         map[string]any{"type": "string", "enum": []string{"open", "closed"}},
					"repository_id": map[string]any{"type": "string"},
					"page":          map[string]any{"type": "integer", "minimum": 1},
					"per_page":      map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
			execute: func(ctx context.Context, args map[string]any) (any, error) {
				filter := mcpListFilter(args)
				filter.Kind = mcpStringArg(args, "kind")
				filter.State = mcpStringArg(args, "state")
				filter.RepositoryID = mcpStringArg(args, "repository_id")
				items, page, err := s.dependencies.Store.WorkItems().List(ctx, filter)
				if err != nil {
					return nil, err
				}
				return mcpListResult(items, page), nil
			},
		},
		{
			name:        "list_workflow_runs",
			description: "列出 GitHub Actions 运行，可按 conclusion（如 failure）、repository_id 过滤，支持分页。",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"conclusion":    map[string]any{"type": "string"},
					"repository_id": map[string]any{"type": "string"},
					"page":          map[string]any{"type": "integer", "minimum": 1},
					"per_page":      map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
			execute: func(ctx context.Context, args map[string]any) (any, error) {
				filter := mcpListFilter(args)
				filter.Status = mcpStringArg(args, "conclusion")
				filter.RepositoryID = mcpStringArg(args, "repository_id")
				items, page, err := s.dependencies.Store.WorkflowRuns().List(ctx, filter)
				if err != nil {
					return nil, err
				}
				return mcpListResult(items, page), nil
			},
		},
		{
			name:        "list_security_alerts",
			description: "列出安全告警，可按 state（open/fixed/dismissed/auto_dismissed/withdrawn 等）、severity 过滤，支持分页。",
			inputSchema: map[string]any{
				// state 自由透传（与 REST 一致）：枚举会挡住 withdrawn 等新状态。
				"state":    map[string]any{"type": "string"},
				"severity": map[string]any{"type": "string"},
				"page":     map[string]any{"type": "integer", "minimum": 1},
				"per_page": map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			},
			execute: func(ctx context.Context, args map[string]any) (any, error) {
				filter := mcpListFilter(args)
				filter.State = mcpStringArg(args, "state")
				filter.Status = mcpStringArg(args, "severity")
				items, page, err := s.dependencies.Store.SecurityAlerts().List(ctx, filter)
				if err != nil {
					return nil, err
				}
				return mcpListResult(items, page), nil
			},
		},
		{
			name:        "list_events",
			description: "列出最近事件流，支持按仓库和类型过滤，支持分页。",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repository_id": map[string]any{"type": "string"},
					"kind":          map[string]any{"type": "string"},
					"page":          map[string]any{"type": "integer", "minimum": 1},
					"per_page":      map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
			execute: func(ctx context.Context, args map[string]any) (any, error) {
				filter := mcpListFilter(args)
				filter.RepositoryID = mcpStringArg(args, "repository_id")
				filter.Kind = mcpStringArg(args, "kind")
				items, page, err := s.dependencies.Store.Events().List(ctx, filter)
				if err != nil {
					return nil, err
				}
				return mcpListResult(items, page), nil
			},
		},
		{
			name:        "get_star_trend",
			description: "获取 Star 增长趋势数据，支持按天数范围过滤（7/30/90/0，0 表示全部）。",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"days": map[string]any{"type": "integer", "enum": []int{7, 30, 90, 0}},
				},
			},
			execute: func(ctx context.Context, args map[string]any) (any, error) {
				return s.dependencies.Store.StarTrend(ctx, mcpStarTrendDays(args))
			},
		},
		{
			name:        "list_starred_releases",
			description: "列出 Star Release 追踪列表，支持按 state（tracking/inactive/disabled/unavailable）过滤与分页。",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"state":    map[string]any{"type": "string", "enum": []string{"tracking", "inactive", "disabled", "unavailable"}},
					"page":     map[string]any{"type": "integer", "minimum": 1},
					"per_page": map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
			execute: func(ctx context.Context, args map[string]any) (any, error) {
				filter := mcpListFilter(args)
				filter.State = mcpStringArg(args, "state")
				items, page, err := s.dependencies.Store.StarredTrackers().List(ctx, filter)
				if err != nil {
					return nil, err
				}
				return mcpListResult(items, page), nil
			},
		},
		{
			name:        "list_outbox",
			description: "列出通知发件箱条目及其投递状态，支持分页与状态过滤。",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"status":       map[string]any{"type": "string", "enum": []string{"pending", "sending", "sent", "failed", "dead"}},
					"channel_type": map[string]any{"type": "string"},
					"page":         map[string]any{"type": "integer", "minimum": 1},
					"per_page":     map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
			execute: func(ctx context.Context, args map[string]any) (any, error) {
				filter := mcpListFilter(args)
				filter.Status = mcpStringArg(args, "status")
				filter.Kind = mcpStringArg(args, "channel_type")
				items, page, err := s.dependencies.Store.Outbox().List(ctx, filter)
				if err != nil {
					return nil, err
				}
				return mcpListResult(items, page), nil
			},
		},
		{
			name:        "get_work_item_ai_review",
			description: "获取指定 PR 工作项的最新 AI 审查报告（健康评分、破坏性变更、安全风险、改进建议与审查总结）。",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"work_item_id": map[string]any{"type": "string", "description": "工作项 ID（仅支持 PR）"},
				},
				"required": []string{"work_item_id"},
			},
			execute: func(ctx context.Context, args map[string]any) (any, error) {
				id := mcpStringArg(args, "work_item_id")
				if id == "" {
					return nil, fmt.Errorf("work_item_id is required")
				}
				setting, err := s.dependencies.Store.Settings().Get(ctx, "ai.pr_review."+id)
				if err != nil {
					return nil, err
				}
				var res any
				if err := json.Unmarshal(setting.ValueJSON, &res); err != nil {
					return nil, err
				}
				return res, nil
			},
		},
		{
			name:        "trigger_work_item_ai_review",
			description: "手动触发对指定 PR 工作项的 AI 代码审查。任务异步入队，返回 head_sha；稍后用 get_work_item_ai_review 轮询，报告的 head_sha 与 reviewed_at 更新即本次审查完成。",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"work_item_id": map[string]any{"type": "string", "description": "工作项 ID（仅支持 PR）"},
				},
				"required": []string{"work_item_id"},
			},
			execute: func(ctx context.Context, args map[string]any) (any, error) {
				id := mcpStringArg(args, "work_item_id")
				if id == "" {
					return nil, fmt.Errorf("work_item_id is required")
				}
				if s.webhookSvc == nil {
					return nil, fmt.Errorf("webhook service is unavailable")
				}
				headSHA, err := s.webhookSvc.TriggerWorkItemReview(ctx, id)
				if err != nil {
					return nil, err
				}
				return map[string]any{"status": "queued", "work_item_id": id, "head_sha": headSHA}, nil
			},
		},
		{
			name:        "trigger_reconciliation",
			description: "触发仓库数据对账。可指定 repository_id 针对单仓对账；不传则触发全量活跃仓库对账。",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repository_id": map[string]any{"type": "string", "description": "仓库 ID（可选）"},
				},
			},
			execute: func(ctx context.Context, args map[string]any) (any, error) {
				if s.dependencies.Reconciler == nil {
					return nil, fmt.Errorf("reconciler_unavailable")
				}
				repoID := mcpStringArg(args, "repository_id")
				if repoID != "" {
					repo, err := s.dependencies.Store.Repositories().Get(ctx, repoID)
					if err != nil {
						return nil, err
					}
					s.safeGo("mcp_reconcile_repo", func() {
						_ = s.dependencies.Reconciler.ReconcileRepository(s.dependencies.Background, repo)
					})
					return map[string]any{"status": "queued", "repository_id": repoID}, nil
				}
				if !s.reconcileAllRunning.CompareAndSwap(false, true) {
					return map[string]any{"status": "in_progress", "message": "全量对账已在进行中"}, nil
				}
				s.safeGo("mcp_reconcile_all", func() {
					defer s.reconcileAllRunning.Store(false)
					_ = s.dependencies.Reconciler.ReconcileAll(s.dependencies.Background, 20)
				})
				return map[string]any{"status": "queued", "scope": "all"}, nil
			},
		},
		{
			name:        "retry_failed_outbox",
			description: "重新排队重试失败的通知（Outbox Dead 状态）。可指定 id 重试单条，或指定 channel_type 批量重试，均不传则重试所有失败通知。",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":           map[string]any{"type": "string", "description": "通知 Outbox ID（可选）"},
					"channel_type": map[string]any{"type": "string", "description": "渠道类型（可选）"},
				},
			},
			execute: func(ctx context.Context, args map[string]any) (any, error) {
				id := mcpStringArg(args, "id")
				if id != "" {
					if err := s.dependencies.Store.Outbox().RetryDead(ctx, id, time.Now().UTC()); err != nil {
						return nil, err
					}
					return map[string]any{"status": "queued", "id": id, "retried": 1}, nil
				}
				chType := mcpStringArg(args, "channel_type")
				var channelIDs []string
				if chType != "" {
					channels, err := s.dependencies.Store.Channels().List(ctx)
					if err != nil {
						return nil, err
					}
					channelIDs = resolveChannelIDsByType(channels, chType)
					if len(channelIDs) == 0 {
						return map[string]any{"status": "queued", "retried": 0}, nil
					}
				}
				n, err := s.dependencies.Store.Outbox().RetryAllDead(ctx, channelIDs, time.Now().UTC())
				if err != nil {
					return nil, err
				}
				return map[string]any{"status": "queued", "retried": n}, nil
			},
		},
		{
			name:        "replay_webhook_delivery",
			description: "根据 Webhook Delivery ID 或内部 ID 重放历史 Webhook 事件，触发规则处理与通知。",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "description": "Webhook 记录的内部 ID 或 GitHub delivery_id"},
				},
				"required": []string{"id"},
			},
			execute: func(ctx context.Context, args map[string]any) (any, error) {
				id := mcpStringArg(args, "id")
				if id == "" {
					return nil, fmt.Errorf("id_required")
				}
				d, err := s.dependencies.Store.WebhookDeliveries().Get(ctx, id)
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						d, err = s.dependencies.Store.WebhookDeliveries().GetByDeliveryID(ctx, id)
					}
					if err != nil {
						return nil, err
					}
				}
				if len(d.Payload) == 0 {
					return nil, fmt.Errorf("webhook payload has been dehydrated/archived and cannot be replayed")
				}
				replayDeliveryID := d.DeliveryID + "-replay-" + strconv.FormatInt(time.Now().UnixNano(), 10)
				newRecord, err := s.dependencies.Store.WebhookDeliveries().Create(ctx, store.WebhookDelivery{
					ID:                 ulid.Make().String(),
					DeliveryID:         replayDeliveryID,
					EventType:          d.EventType,
					Action:             d.Action,
					RepositoryFullName: d.RepositoryFullName,
					Status:             store.DeliveryAccepted,
					Payload:            d.Payload,
					ReceivedAt:         time.Now().UTC(),
				})
				if err != nil {
					return nil, err
				}
				claimToken, ok, err := s.dependencies.Store.WebhookDeliveries().ClaimWebhookForProcessing(ctx, newRecord.ID, s.getWorkerID(), 3*time.Minute)
				if err != nil {
					return nil, err
				}
				if !ok {
					return nil, fmt.Errorf("webhook replay claim unavailable")
				}
				s.processWebhookAsync(newRecord.ID, newRecord.EventType, newRecord.DeliveryID, claimToken, newRecord.Payload)
				return map[string]any{
					"status":      "replayed",
					"id":          newRecord.ID,
					"delivery_id": newRecord.DeliveryID,
				}, nil
			},
		},
	}
}

func mcpListFilter(args map[string]any) store.ListFilter {
	return store.ListFilter{
		Page:    mcpIntArg(args, "page"),
		PerPage: mcpIntArg(args, "per_page"),
	}
}

func mcpIntArg(args map[string]any, key string) int {
	if args == nil {
		return 0
	}
	switch value := args[key].(type) {
	case float64:
		return int(value)
	case int:
		return value
	case int64:
		return int(value)
	case json.Number:
		if n, err := value.Int64(); err == nil {
			return int(n)
		}
	}
	return 0
}

// mcpStarTrendDays 收敛 get_star_trend 的 days 参数。
// inputSchema 的 enum 只是对外声明，服务端必须自行收敛：与 REST
// /api/v1/stats/star-trend 同一白名单，越界/缺失值回退 30。
// 缺少该收敛时，调用方传入的任意整数会原样进入 store 的逐日聚合，
// 与已声明的契约不一致。
func mcpStarTrendDays(args map[string]any) int {
	// 先判类型：mcpIntArg 对非数值回退 0，而 0 恰是合法枚举值（全部历史）。
	// 不区分会把 {"days":"7"} 这类类型错误静默变成「全部历史」而非回退默认值。
	switch args["days"].(type) {
	case float64, int, int64, json.Number:
	default:
		return 30
	}
	switch days := mcpIntArg(args, "days"); days {
	case 7, 30, 90, 0:
		return days
	default:
		return 30
	}
}

func mcpStringArg(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	if value, ok := args[key].(string); ok {
		return strings.TrimSpace(value)
	}
	return ""
}

func mcpListResult(items any, page store.PageResult) map[string]any {
	return map[string]any{
		"items":    items,
		"page":     page.Page,
		"per_page": page.PerPage,
		"total":    page.Total,
	}
}

// mcpJSONError 构造 JSON-RPC 错误响应体。
func mcpJSONError(requestID any, code int, message string) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      requestID,
		"error":   map[string]any{"code": code, "message": message},
	}
}

// mcpJSONErrorWithCode 在 JSON-RPC error.data 里附上对外错误码（data 是协议预留的扩展位）。
// 用途是让日志的 error_code 与客户端看到的错误码取同一取值：MCP 的数值码没有授权类
// 语义（这里仍用 mcpInvalidParams 表示「请求不被接受」），只按数值码排障时，
// 服务端日志的域错误码与线上响应无法对照。
func mcpJSONErrorWithCode(requestID any, code int, message, errorCode string) map[string]any {
	response := mcpJSONError(requestID, code, message)
	response["error"].(map[string]any)["data"] = map[string]any{"error_code": errorCode}
	return response
}

// mcpJSONResult 构造 JSON-RPC 成功响应体。
func mcpJSONResult(requestID any, result any) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      requestID,
		"result":  result,
	}
}

// handleMCP 实现 MCP Streamable HTTP（POST 单请求 JSON-RPC，无状态）。
// 认证复用管理 API：Session Cookie 或 OAuth Bearer 均可。
func (s *server) handleMCP(w http.ResponseWriter, r *http.Request) {
	// MCP Streamable HTTP 规定 JSON-RPC 体为 application/json；部分既有客户端仍发送
	// text/plain，保留其兼容性。安全检查（认证 / CSRF）在后续中间件与处理路径中照常执行，
	// 接收 text/plain 不削弱边界。
	mediaType := strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0])
	if mediaType != "application/json" && mediaType != "text/plain" {
		s.writeAPIError(w, r, http.StatusUnsupportedMediaType, errorCodeValidationFailed, nil)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, mcpMaxBodyBytes))
	if err != nil {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	var request mcpJSONRPCRequest
	if err := json.Unmarshal(body, &request); err != nil {
		// 请求体不可解析：仍是合法 JSON-RPC 响应载体。
		writeMCPJSON(w, mcpJSONError(nil, mcpParseError, "Parse error"))
		return
	}
	if request.JSONRPC != "2.0" || request.Method == "" {
		writeMCPJSON(w, mcpJSONError(request.ID, mcpInvalidRequest, "Invalid Request"))
		return
	}
	// 通知（无 id）不返回响应体。
	if request.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	response := s.dispatchMCP(r, request)
	writeMCPJSON(w, response)
}

// dispatchMCP 分派 MCP 方法并返回 JSON-RPC 响应。
func (s *server) dispatchMCP(r *http.Request, request mcpJSONRPCRequest) map[string]any {
	switch request.Method {
	case "initialize":
		protocolVersion := mcpDefaultProtocolVersion
		if requested, ok := request.Params["protocolVersion"].(string); ok {
			switch requested {
			case "2025-03-26", "2025-06-18":
				protocolVersion = requested
			}
		}
		return mcpJSONResult(request.ID, map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{
				"name":    "reposentinel",
				"version": mcpServerVersion(s.dependencies.BuildInfo.Version),
			},
		})
	case "ping":
		return mcpJSONResult(request.ID, map[string]any{})
	case "tools/list":
		tools := make([]any, 0, len(s.mcpTools()))
		for _, tool := range s.mcpTools() {
			// 按作用域过滤：read 令牌看不到写工具，避免广告注定被拒的调用。
			if !mcpVisibleTool(r.Context(), tool.name) {
				continue
			}
			tools = append(tools, map[string]any{
				"name":        tool.name,
				"description": tool.description,
				"inputSchema": tool.inputSchema,
			})
		}
		return mcpJSONResult(request.ID, map[string]any{"tools": tools})
	case "tools/call":
		return s.handleMCPToolCall(r.Context(), request)
	default:
		return mcpJSONError(request.ID, mcpMethodNotFound, "Method not found")
	}
}

// mcpWriteTools 是会改变服务端状态的 MCP 工具：与 REST 的 mutating 组同等要求写作用域。
// /mcp 只经 authenticationMiddleware 认证，不在 mutating 组内，故必须在此单独收口。
// tools/list 同样据此过滤：向 read 令牌广告注定被拒的工具，只会把「调用失败」变成
// 客户端的默认体验。
var mcpWriteTools = map[string]bool{
	"trigger_work_item_ai_review": true,
	"trigger_reconciliation":      true,
	"retry_failed_outbox":         true,
	"replay_webhook_delivery":     true,
}

// mcpVisibleTool 判定当前主体是否应在 tools/list 中看到该工具；非 Agent 主体（浏览器会话）全部可见。
func mcpVisibleTool(ctx context.Context, name string) bool {
	if !mcpWriteTools[name] {
		return true
	}
	if _, ok := agentClientIDFromContext(ctx); !ok {
		return true
	}
	return agentHasWriteScope(ctx)
}

func (s *server) handleMCPToolCall(ctx context.Context, request mcpJSONRPCRequest) map[string]any {
	name, _ := request.Params["name"].(string)
	arguments, _ := request.Params["arguments"].(map[string]any)
	if arguments == nil {
		arguments = map[string]any{}
	}
	// 写工具与 REST mutating 组同一作用域口径：read 令牌不得触发状态变更。
	if mcpWriteTools[name] {
		if _, ok := agentClientIDFromContext(ctx); ok && !agentHasWriteScope(ctx) {
			if s.dependencies.Logger != nil {
				s.dependencies.Logger.Warn("mcp write tool rejected by scope",
					"tool", name, "request_id", requestIDFromContext(ctx), "error_code", errorCodeForbidden)
			}
			return mcpJSONErrorWithCode(request.ID, mcpInvalidParams,
				"当前令牌仅有 read 作用域，写工具需浏览器会话或 write 作用域令牌。", errorCodeForbidden)
		}
	}
	for _, tool := range s.mcpTools() {
		if tool.name != name {
			continue
		}
		result, err := tool.execute(ctx, arguments)
		if err != nil {
			reqID := requestIDFromContext(ctx)
			if s.dependencies.Logger != nil {
				// 完整错误进日志：DB/网络细节不对 MCP 客户端透出，避免暴露内部结构。
				s.dependencies.Logger.Warn("mcp tool call failed",
					"tool", name, "request_id", reqID, "error_code", "mcp_tool_failed", "error", err.Error())
			}
			return mcpJSONResult(request.ID, map[string]any{
				"content": []any{
					map[string]any{"type": "text", "text": "工具执行失败，请稍后重试。"},
				},
				"isError": true,
			})
		}
		encoded, err := json.Marshal(result)
		if err != nil {
			return mcpJSONError(request.ID, mcpInternalError, "Internal error")
		}
		return mcpJSONResult(request.ID, map[string]any{
			"content": []any{
				map[string]any{"type": "text", "text": string(encoded)},
			},
			"isError": false,
		})
	}
	return mcpJSONError(request.ID, mcpInvalidParams, "Unknown tool: "+name)
}

// mcpServerVersion 返回对外展示的版本：dev 构建的 BuildInfo.Version 为空时回退 "dev"，
// 与 MCP Server Card 的取值一致。
func mcpServerVersion(version string) string {
	if version == "" {
		return "dev"
	}
	return version
}

// writeMCPJSON 以 application/json 输出 MCP 响应并携带协议版本头：
// initialize 协商出的版本随响应回写，其余方法回默认版本。
func writeMCPJSON(w http.ResponseWriter, body map[string]any) {
	version := mcpDefaultProtocolVersion
	if result, ok := body["result"].(map[string]any); ok {
		if v, ok := result["protocolVersion"].(string); ok && v != "" {
			version = v
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Mcp-Protocol-Version", version)
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(body)
}
