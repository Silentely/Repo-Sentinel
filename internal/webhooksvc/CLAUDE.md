# webhooksvc

[根目录](../../CLAUDE.md) > [internal](../CLAUDE.md) > **webhooksvc**

## 模块职责

GitHub Webhook **业务管线**（与 HTTP 解耦）：规范化 → 实时通知评估 → `WebhookDelivery` 状态机标记。使 `httpapi` 仅做请求适配与验签入库。另承载 PR AI 代码审查的编排入口（`code_review.go`）：webhook 自动触发与管理台手动触发共用同一条「拉 Diff → LLM 审计 → 持久化 → 可选评论回写 → 高危预警」管线。

## 入口与启动

- `Service.Process(rowID, eventType, deliveryID, body)`  
  在 `Background` context 上运行；关闭时用 `WithoutCancel` + 超时做状态标记，避免永久 `accepted`。

装配：`httpapi.New` 内创建 `webhooksvc.Service`，注入 Store、Logger、Aggregator（Evaluator）、AI、Background。

## 对外接口

- `Evaluator` 接口：`Evaluate(ctx, normalizer.Result, repoFullName)`  
  默认实现为 `rules.Aggregator`；nil 时回退 `rules.Engine`。

状态：

- 规范化失败 → `DeliveryFailed` / `normalize_failed`
- 规则失败 → `DeliveryFailed` / `rule_failed`
- 成功 → `DeliveryProcessed`

## 关键依赖与配置

- `normalizer.Processor`
- `rules`（Engine / Aggregator）
- 可选 `ai.Client`（安全告警分诊透传）

## 数据模型

读写 `store.WebhookDeliveries`、经 normalizer 写入 WorkItem/Event 等。

## 测试与质量

- `service_test.go`、`code_review_test.go`：Webhook 管线状态机与 PR 审查双触发路径
- `review_tracker_test.go`、`service_budget_test.go`：在途去重、等待与取消、处理预算
- `code_review_internal_test.go`（同包）：安装 ID 解析四条路径、审查结果幂等判定的边界

## 常见问题 (FAQ)

**Q: 为何从 httpapi 抽出？**  
A: 避免 HTTP 层编排领域流程；后台 panic/取消语义与请求生命周期分离。

**Q: SuppressNotify 时还标记 processed 吗？**  
A: 规范化成功且通知被抑制时仍标记 processed（不 Evaluate）。

**Q: 同一 PR 重放 webhook、重复点击手动触发会重复审查吗？**  
A: 不会。在途判定以 `<full_name>#<pr>#<headSHA>` 为键抢占（`reviewTracker.acquire`），命中即拒绝登记；手动触发另以 `<full_name>#<pr>#` 前缀快速拒绝，只要该 PR 有审查在途（**不限 head SHA**）即返回 `ai_review_in_progress`，省掉一次注定无法并行的令牌解析与 `GetPRDetail`。该前缀比 SHA 粒度更宽是有意的：同 PR 换 commit 后并发审查会重复消耗 AI 配额，并争抢同一 `ai.pr_review.<itemID>` 挂载点（后写覆盖先写）；代价是新 head SHA 的手动触发需等在途任务结束后重试。自动触发会跳过同一 head SHA 的已有审查结果，手动触发会强制刷新。排队后的任务在拉取 Diff 和调用 AI 前重新检查对应的自动或手动能力。

## 相关文件清单

- `service.go` — Process 管线与状态机
- `code_review.go` — PR 代码审查编排、安装 ID 解析、结果持久化
- `review_tracker.go` — 审查在途去重（前缀快速拒绝 + 等待/停止）

## 变更记录 (Changelog)

| 日期 | 版本 / 范围 | 说明 |
|------|------------|------|
| 2026-09-25 | 性能优化 | 优化在途审查任务排空等待性能与审查跟踪键格式化 |
| 2026-09-20 | 审查去重收敛 | 增加同 PR 在途审查快速拦截，防止并发审查重复消耗 AI 配额；优化结果单条直查 |
| 2026-09-16 | 功能扩展 | 支持 PR 打开/同步异步触发 AI 代码审查；新增投递失败状态显式标记 |
| 2026-08-05 | 模块初始化 | 初始化模块 AI 上下文文档 |

> 完整历史变更请查阅根目录 [`CHANGELOG.md`](../../CHANGELOG.md)。
