# internal

[根目录](../CLAUDE.md) > **internal**

## 模块职责

后端全部业务代码所在层（Go internal 包）。单进程模块化单体：HTTP 管理面、Webhook 管线、通知 Worker、对账调度、配置与加密等均在此组装。

## 包索引

| 包 | 一句话职责 | 文档 |
|----|------------|------|
| `app` | 装配 Store/HTTP/后台任务与优雅关闭 | [app/CLAUDE.md](app/CLAUDE.md) |
| `cli` | 子命令分派与运维工具 | [cli/CLAUDE.md](cli/CLAUDE.md) |
| `config` | 配置加载、Secret、校验 | [config/CLAUDE.md](config/CLAUDE.md) |
| `httpapi` | Chi 路由、REST、中间件、SPA | [httpapi/CLAUDE.md](httpapi/CLAUDE.md) |
| `chatops` | ChatOps 单兵运维交互、操作令牌与就地反馈 | [chatops/CLAUDE.md](chatops/CLAUDE.md) |
| `sideeffect` | 外部副作用执行收据与幂等原语 | [sideeffect/CLAUDE.md](sideeffect/CLAUDE.md) |
| `store` | 领域模型 + Ent 持久化 | [store/CLAUDE.md](store/CLAUDE.md) |
| `auth` | 管理员、Session、CSRF、限流 | [auth/CLAUDE.md](auth/CLAUDE.md) |
| `githubx` | GitHub App/REST/验签/运行时配置 | [githubx/CLAUDE.md](githubx/CLAUDE.md) |
| `webhooksvc` | Webhook 规范化→规则→状态机 | [webhooksvc/CLAUDE.md](webhooksvc/CLAUDE.md) |
| `normalizer` | 事件规范化与指纹 | [normalizer/CLAUDE.md](normalizer/CLAUDE.md) |
| `rules` | 实时通知决策与聚合 | [rules/CLAUDE.md](rules/CLAUDE.md) |
| `notify` | Outbox 投递 Worker | [notify/CLAUDE.md](notify/CLAUDE.md) |
| `syncx` | 对账、外部轮询、Scheduler | [syncx/CLAUDE.md](syncx/CLAUDE.md) |
| `ai` | LLM 客户端、摘要、分诊 | [ai/CLAUDE.md](ai/CLAUDE.md) |
| `cryptox` | AES-GCM 信封与 KeyRing | 见下文 |
| `digest` | 日/周/月报告生成 | 见下文 |
| `buildinfo` | 版本/GitSHA 等 ldflags 元数据 | 见下文 |
| `updatecheck` | 关于页远程版本检查 | 见下文 |
| `textutil` | 跨包复用的文本工具（UTF-8 安全截断等） | 见下文 |

## 入口与启动

调用链：

```text
cmd/reposentinel → cli.Run → serve → config.Load → app.Build → app.Run
```

`app.Build` 顺序：校验配置 → 打开 Store（含迁移）→ 校验加密主密钥 → 加载前端 FS → 管理员引导 → 装配 GitHub/AI/聚合器/调度器 → `httpapi.New` → 就绪。

## 对外接口

HTTP 面由 `httpapi` 暴露，摘要见 [httpapi/CLAUDE.md](httpapi/CLAUDE.md)。  
CLI 面由 `cli` 暴露。

## 支撑包摘要

### cryptox

- `KeyRing`：当前/上一把主密钥
- `envelope`：AES-GCM 加解密；通知渠道密钥等使用固定 AAD（与 `notify.AAD` 一致）

### digest

- `Generator`：按渠道 `DigestEnabled` 生成日报/周报/月报
- 可注入 `ai.Client` 生成自然语言摘要，失败回退模板

### buildinfo

- `Current()` 读取 ldflags 注入的 version / gitSHA / buildTime / buildChannel

### updatecheck

- soft-fail 远程版本检查；优先 HTML releases 302 解析 tag，回退 JSON API

### textutil

- `TruncateUTF8Bytes`：按字节上限截断且不破坏多字节 UTF-8 字符（先清理非法字节，再回退到完整字符边界）
- 供 `ai` 的 release notes 输入与 `syncx` 的 release 说明存储共用，避免两处各自实现漂移

## 数据模型

统一以 `store` 领域模型为准，表结构见 `store/ent/schema` 与 [migrations/CLAUDE.md](../migrations/CLAUDE.md)。

## 测试与质量

- 后端测试：`go test ./internal/...`（约 60 个 `*_test.go`）
- 建议全量：`make verify`
- 包间依赖原则：`httpapi` 不编排领域长流程（Webhook 已抽到 `webhooksvc`）；`notify` 不依赖 `httpapi`（指标用回调）

## 常见问题 (FAQ)

**Q: 新增业务应放哪个包？**  
A: HTTP 适配进 `httpapi`；领域流程进专用包（如 `webhooksvc`/`syncx`）；持久化只经 `store` 接口。

**Q: 如何避免循环依赖？**  
A: 领域常量与共享判定放在 `store`（如 `RepoAllowsKind`、`IsFailureConclusion`）；上层包依赖 store，反向禁止。

## 相关文件清单

- 各子包 `*.go`（见上表）
- 生成代码：`store/ent/**`（勿手改，除 schema）

## 变更记录 (Changelog)

| 日期 | 版本 / 范围 | 说明 |
|------|------------|------|
| 2026-12-14 | v0.12.0 | 新增 Fork 上游同步与多分支映射、账户级模块能力策略、组织历史数据治理及只读任务聚合 API。修复通知错投、事件去重与漏发、安装作用域和同步状态问题，收紧后台操作权限 |
| 2026-11-14 | v0.10.0 | 新增 Telegram Mini App 后端接口与认证中间件、Bot 菜单与内联按钮、工作项删除与 Issue 删除同步、Telegram 允许用户 ID 配置、定期报告 Jev 态势，以及 ChatOps PR 评论、免打扰更新与工作流日志能力；升级依赖并修复文档站与前端依赖安全告警 |
| 2026-10-28 | v0.9.0 | 新增 Jev 判别式决策引擎与智能运维能力：通知降噪、PR 级联门控、ChatOps 护栏、渠道故障转移、CI 失败聚类、仓库健康评分、依赖雷达与插件基座；新增 GitHub App Manifest 配置、Web ChatOps 动作条、AI 月度预算、保护分支直推告警与对账补偿；修复健康探针鉴权、插件 panic、登录信号量与 Outbox 投递问题 |
| 2026-10-18 | v0.8.0 | 每日汇总区分已修复与已关闭状态：指标速览卡区分剩余未解决数量与已修复/关闭数量，告警全部修复时徽章转为健康平稳；AI 摘要补充状态标签强化进展归纳；Telegram 对已修复条目用 ✅ 高亮；定期报告增加批次收敛与实体对账状态富集 |
| 2026-09-25 | 性能优化 | 优化定时报告渲染与格式化性能；优化信封加解密与版本解析内存开销 |
| 2026-08-05 | 模块初始化 | 初始化模块 AI 上下文文档 |

> 完整历史变更请查阅根目录 [`CHANGELOG.md`](../CHANGELOG.md)。
