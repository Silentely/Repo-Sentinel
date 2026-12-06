# 架构设计

RepoSentinel 采用单进程模块化单体设计，强调**私有部署的高可用性**与**易维护性**。

## 顶层分层

```text
┌──────────────────────────────────────────────┐
│ GitHub Webhook / Polling / Reconcile         │
├──────────────────────────────────────────────┤
│ Event Normalizer & Fingerprinting            │
│ Event Store → Rule Engine                    │
│ Notification Outbox → Multi-Channel Delivery │
│ REST API + 嵌入式 React 管理后台             │
└──────────────────────┬───────────────────────┘
                       ▼
              SQLite 或 PostgreSQL
```

单进程模块化单体：HTTP Server、后台规范化、Notification Worker、Session 清理等。异步通知持久化在数据库中，进程重启可恢复传递。

## 运行时结构

```text
CLI (serve | version | config validate | admin reset-password)
        │
        ▼
   bootstrap / config / cryptox keyring
        │
        ▼
   store (Ent + Atlas 迁移)
        │
        ▼
   httpapi (chi)
        ├── /health/live|ready
        ├── /webhooks/github
        ├── /api/v1/setup|auth|...
        ├── /api/v1/dashboard|repositories|events|...
        └── SPA (嵌入 dist 或 fallback)
        │
        ▼
   notify worker (Outbox 传递)
```

## 后端包边界

| 包 | 职责 |
|----|------|
| `cmd/reposentinel` | 入口 |
| `internal/cli` | 命令行分派 |
| `internal/config` | 加载与校验 |
| `internal/cryptox` | 主密钥与信封加密 |
| `internal/store` | 打开库、迁移、领域持久化 |
| `internal/auth` | 密码、Session、CSRF、登录限流 |
| `internal/digest` | 每日摘要与周/月定期报告生成与调度 |
| `internal/forksync` | Fork 上游同步、多分支映射、租约、预演、Direct/Merge Upstream/PR 执行器 |
| `internal/githubx` | Webhook 验签、App Token 缓存与解耦、Manifest 交换等 |
| `internal/jev` | TypeSafe AI 判别式决策引擎与应急旁路熔断 |
| `internal/normalizer` | Webhook 规范化、指纹、乱序保护、仓库重命名自愈 |
| `internal/notify` | Outbox 传递 Worker、多渠道适配、短时聚合与死信 |
| `internal/plugin` | 微内核插件基座契约 |
| `internal/rules` | 实时通知规则、高危直推/强推守卫 |
| `internal/sideeffect` | 外部副作用执行收据与幂等原语 |
| `internal/stats` | 仓库活跃度快照与统计聚合 |
| `internal/syncx` | 周期对账、补偿通知管道、Star Release 追踪轮询 |
| `internal/webhooksvc` | Webhook 投递记录检查、脱敏与受控回放服务 |
| `internal/httpapi` | 路由、中间件、模块作用域/任务聚合 API、JSON 错误、SPA |
| `internal/ai` | AI 代码审查、Issue 分诊、CI 故障诊断与月度预算熔断 |
| `internal/botutil` | 机器账号识别与渠道免打扰判定 |
| `internal/chatops` | ChatOps 交互运维动作、令牌防重放与状态回写 |
| `internal/app` | 装配与生命周期 |
| `internal/buildinfo` | ldflags 版本元数据 |
| `web` | React 前端与 embed |

## 核心数据

- 管理员与 Session、审计、系统设置
- GitHub Installation、`ModuleCapabilityPolicy`（账户级模块能力矩阵）、Repository（含同步/基线状态）
- Fork Sync 状态、自定义分支映射（含 `revision` / `config_version`）、运行批次与明细、数据库租约（`SystemLease`）
- Webhook Delivery、WorkItem、WorkflowRun、SecurityAlert、Event
- NotificationChannel、NotificationOutbox、SyncCursor、StarredRepoTracker

## 作用域与任务聚合

- **五层模块作用域解析**：按全局开关 → Installation 授权与吊销状态 → 普通值守/Fork Sync 上层门控 → 账户级模块能力策略（`ModuleCapabilityPolicy`）→ 仓库级覆盖逐层裁决，下级配置不可绕过上层停用或 GitHub 撤权。
- **只读任务聚合**：`GET /api/v1/tasks` 仅管理员 Cookie 会话可访问。对账、外部仓轮询、Star 列表同步和 Release 轮询使用最近一次调度快照，进程重启后重新采集。Outbox 汇总当前队列状态。Fork Sync 最多纳入最近 100 批持久化运行，完整历史见上游同步模块。响应的 `overview` 在模块与时间筛选后、状态筛选与分页前计算。

## 前端结构

- **统一导航壳层**：`web/src/app/navigation.ts` 作为单一事实源，统一驱动桌面侧边栏、移动端抽屉导航与 `Cmd+K` 全局指令面板，划分为四大语义分组：
  - **概览**：仪表盘（`/`）、仓库管理（`/repos`）、上游同步（`/fork-sync`）
  - **工作区**：Issues（`/issues`）、Pull Requests（`/pull-requests`）、Actions（`/actions`）、安全告警（`/security`）
  - **自动化与运维**：任务中心（`/tasks`）、AI 审查与配置（`/ai`）、Star Release（`/starred-releases`）、渠道配置（`/notifications`）、投递记录（`/notifications/outbox`）、Webhook 检查（`/webhooks`）
  - **系统**：GitHub App（`/github`）、设置（`/settings`）、关于（`/about`）
- **领域 Feature 目录**：`web/src/features/` 下按业务领域拆分为 `dashboard/`、`repositories/`、`fork-sync/`、`issues/`、`pull-requests/`、`actions/`、`security/`、`tasks/`、`ai/`、`starred-releases/`、`notifications/`、`webhooks/`、`github-app/`、`settings/`、`auth/`、`tma/` 等独立模块。
- **共享设计系统**：`web/src/components/module/`（页头、标签页、指标卡、筛选工具栏、数据表/卡片视图、分段操作、语义状态、抽屉、执行历史、设置分组等）与 `web/src/styles/tokens.css`、`web/src/styles/module.css`。

## 视觉与文案

产品视觉与文案原则见仓库根目录 `.impeccable.md`（若存在）。
