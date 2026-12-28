# CLAUDE.md

## 变更记录 (Changelog)

| 日期 | 版本 / 范围 | 说明 |
|------|------------|------|
| 2026-12-28 | v0.13.0 | 新增管理台快捷键速查、仓库直达、GitHub App 分区和筛选链接，统一详情抽屉与全局操作反馈。修复通知预览与配置交互，改进 SSE 状态展示和 Telegram Mini App 样式 |
| 2026-12-14 | v0.12.0 | 新增 Fork 上游同步、自定义多分支映射、账户级模块能力矩阵、组织历史数据治理与统一任务中心。统一管理台模块、导航和哨塔台账视觉。修复通知错投、事件漏发、列表加载与同步状态问题，收紧模块操作权限并升级依赖。新增双数据库迁移，升级前需备份 |
| 2026-12-01 | v0.11.0 | 新增 Star Release 终态追踪记录删除与不可用仓库恢复自愈；收紧 ChatOps/MCP/SSRF/TMA 安全边界并新增 Fail-Closed 与故障转移配置项；拆分 SQLite 读写连接池与领域存储模块；修复 Outbox 租约比较、WithTx 隔离、运行时清空 PAT 与优雅停机聚合刷盘预算问题；拆分前端列表页面并升级 PWA 缓存上限与前后端依赖 |
| 2026-11-25 | v0.10.1 | 修正 Vercel 文档站构建入口与依赖收敛；补充构建清理目标与忽略规则；升级前后端及测试工具链依赖 |
| 2026-11-14 | v0.10.0 | 新增 Telegram Mini App（管理界面、Bot 菜单与内联入口、TMA 认证与幂等接口、任务日志与反向代理文档）；新增工作项删除与 GitHub Issue 删除同步、Telegram 允许用户 ID 配置、定期报告 Jev 运行态势与 ChatOps PR 评论动作；升级前后端依赖并修复文档站文件访问、前端反序列化安全告警 |
| 2026-10-28 | v0.9.0 | 新增 Jev 判别式决策引擎（通知降噪、PR 级联门控、ChatOps 护栏）与智能运维能力（渠道故障转移、CI 失败聚类、仓库健康评分、依赖雷达、插件基座）；新增 GitHub App Manifest 一键配置、原生 Web ChatOps、AI 月度预算熔断、保护分支直推告警、对账补偿与仓库重命名自愈；修复健康探针鉴权、插件 panic、登录信号量与 Outbox 投递问题，统一前端组件样式 |
| 2026-10-21 | Unreleased (Jev 判别式决策) | 集成 TypeSafe AI (SystemOne) 判别式决策引擎；支持通知降噪、PR 级联审查门控与 ChatOps 指令安全护栏；支持三面独立预算与断路器隔离、AES-GCM 加密密钥与轮换、15 分钟应急旁路降级、严格离线标注集/真实 API/负载上线门禁；更新前端配置与渠道标签 |
| 2026-10-18 | v0.8.0 | 新增每日汇总区分已修复/已关闭状态、健康平稳徽章、摘要状态标签与报告终态富集；修复 gofmt 缩进分歧、docker.yml 语法与 pnpm 版本同步；升级前端 react-router/zod 及 Go 依赖、合并 12 个依赖升级 |
| 2026-10-15 | v0.7.0 | 新增 ChatOps 收件箱分诊流、Issue 智能分诊与 AI 审查增强、统一多分支合并闭环；新增 Slack 与飞书渠道 Block Kit / 交互式卡片及跨渠道一致性；支持 PWA 离线、报告渠道级订阅与摘要趋势分析；加固密钥轮换、2FA 凭证加密与通知脱敏；修复 ChatOps 白名单越权、静默时段与超频窗口告警风暴等问题 |
| 2026-10-11 | Unreleased (加固与收敛) | 通知脱敏覆盖私钥正文与 URL/请求头凭据、事件体掩码补充 camelCase 与值内嵌凭据；渠道备份导出脱敏 target；修复聚合同窗口第二批通知被唯一约束静默丢弃、Telegram 裸 `&` 与连写 `<<` 转义、Bark 打扰档位非法取值、静音审计丢原因、摘要历史只扫单页；能力矩阵改为真实构建信息并删除未接线实现 |
| 2026-10-02 | Unreleased (渠道与免打扰) | 新增 Slack 通知渠道与渠道级免打扰静默时段（安全高危告警穿透豁免）、PWA 离线支持、PR 审查防抖与 AI 成本遥测；定期报告支持日/周/月独立订阅；修复报告子开关被静默改写与前端免打扰字段名不一致 |
| 2026-10-01 | Unreleased (安全与分诊) | 新增 Issue 智能分诊与首响应建议；加固 Agent OAuth 作用域与 2FA 独立限流；修复安装绑定丢失与外部仓类型误判 |
| 2026-09-23 | v0.6.1 | 优化管理台热点查询、外部仓并发轮询与 PR 对账性能；修复已取消星标仓库误推送与私有仓审查安装 ID 解析 |
| 2026-09-16 | v0.6.0 | 新增 PR AI 智能代码审查引擎、Diff 风险嗅探与 Actions CI 失败诊断；新增飞书、企微、钉钉等五种通知渠道 |
| 2026-09-06 | v0.5.0 | 新增两阶段 2FA 登录流程与 TOTP 认证；支持反向代理真实 IP 解析与登录渐进防爆破；扩展 MCP 运维工具集 |
| 2026-08-18 | v0.4.0 | 新增 GitHub Star 仓库 Release 追踪与更新速览；支持安全告警差集对账；优化前端深色主题与无障碍交互 |
| 2026-08-06 | v0.3.8 | 新增 Agent 协议发现（MCP / OpenAPI 3.1 / OAuth Client-Credentials）；新增 Star 增长趋势分析 |
| 2026-07-28 | v0.1.0 ~ v0.3.0 | 项目初始化，完成 GitHub Webhook 接收、规则引擎评估、多渠道通知出站与管理面板基础框架 |

> 完整历史变更请查阅 [`CHANGELOG.md`](./CHANGELOG.md)。

## 项目愿景

RepoSentinel 是面向个人与小团队的 **自托管 GitHub 仓库值守平台**。  
通过 GitHub App Webhook 实时接收 Issue / PR / Actions / 安全告警，用 REST API 对账补漏，经规则引擎与 Outbox 将重要变化推送到 Telegram 或 HTTP Webhook；可选智能简报与安全告警分诊。  

默认 SQLite、可选 PostgreSQL；单进程模块化单体，管理后台嵌入同一二进制，适合公网 VPS / 自建机房一键部署。

当前版本见根目录 `VERSION`（初始化时为 `0.3.8`）。

## 项目概览

RepoSentinel — 自托管 GitHub 仓库值守平台。Go 后端 + React 前端，Ent ORM + Atlas 迁移，SQLite 默认 / PostgreSQL 可选，Docker 单容器部署。

## 架构总览

```text
                    GitHub
       ┌──────────────────────────────┐
       │                             │
 GitHub App Webhook             GitHub REST API
 自有仓库实时事件          对账 / 外部仓扩展
       │                             ▲
       ▼                             │
┌─────────────────────────────────────────────────────────┐
│              HTTPS 反向代理（可选）                  │
└──────────────────────┬──────────────────────────────────┘
                       ▼
┌─────────────────────────────────────────────────────────┐
│                RepoSentinel（单进程）                │
│ CLI → app 装配 → httpapi (chi)                      │
│ Webhook → webhooksvc → normalizer → rules/agg       │
│ notify Worker（Outbox）+ syncx Scheduler            │
│ REST API + 嵌入式 React 管理后台                    │
└──────────────────────┬──────────────────────────────────┘
                       ▼
              SQLite 或 PostgreSQL
```

运行时后台任务（由 `internal/app.Run` 启动）：

- Session 清理（默认 15m）
- 历史保留清理（默认 24h）
- 通知 Outbox Worker（默认 5s tick）
- 调度器：对账 ~6h、外部仓轮询 ~10m、摘要/周报/月报 ~1h

## 模块结构图

```mermaid
graph TD
  Root["RepoSentinel 根"]
  CMD["cmd/reposentinel"]
  INT["internal"]
  WEB["web"]
  MIG["migrations"]
  DOCS["docs"]
  CFG["configs"]
  DEP["deployments"]
  SCR["scripts"]

  Root --> CMD
  Root --> INT
  Root --> WEB
  Root --> MIG
  Root --> DOCS
  Root --> CFG
  Root --> DEP
  Root --> SCR

  INT --> APP["app 装配与生命周期"]
  INT --> CLI["cli 命令分派"]
  INT --> CFGPKG["config 配置"]
  INT --> HTTP["httpapi 路由与 API"]
  INT --> STORE["store 领域持久化"]
  INT --> AUTH["auth 认证会话"]
  INT --> GH["githubx GitHub 客户端"]
  INT --> WH["webhooksvc Webhook 管线"]
  INT --> NORM["normalizer 规范化"]
  INT --> RULES["rules 通知规则"]
  INT --> NTF["notify Outbox 传递"]
  INT --> SYNC["syncx 对账与调度"]
  INT --> AI["ai LLM 集成"]
  INT --> JEV["jev 判别式决策引擎"]
  INT --> CRYPTO["cryptox 信封加密"]
  INT --> DIGEST["digest 日报周报"]
  INT --> UPD["updatecheck 版本检查"]
  INT --> BI["buildinfo 构建元数据"]

  CMD --> CLI
  CLI --> APP
  APP --> HTTP
  APP --> STORE
  APP --> NTF
  APP --> SYNC
  HTTP --> WH
  WH --> NORM
  WH --> RULES
  RULES --> NTF
  STORE --> MIG
  WEB --> HTTP

  click CMD "./cmd/CLAUDE.md"
  click INT "./internal/CLAUDE.md"
  click WEB "./web/CLAUDE.md"
  click MIG "./migrations/CLAUDE.md"
  click DOCS "./docs/CLAUDE.md"
  click CFG "./configs/CLAUDE.md"
  click DEP "./deployments/CLAUDE.md"
  click SCR "./scripts/CLAUDE.md"
  click APP "./internal/app/CLAUDE.md"
  click CLI "./internal/cli/CLAUDE.md"
  click CFGPKG "./internal/config/CLAUDE.md"
  click HTTP "./internal/httpapi/CLAUDE.md"
  click STORE "./internal/store/CLAUDE.md"
  click AUTH "./internal/auth/CLAUDE.md"
  click GH "./internal/githubx/CLAUDE.md"
  click WH "./internal/webhooksvc/CLAUDE.md"
  click NORM "./internal/normalizer/CLAUDE.md"
  click RULES "./internal/rules/CLAUDE.md"
  click NTF "./internal/notify/CLAUDE.md"
  click SYNC "./internal/syncx/CLAUDE.md"
  click AI "./internal/ai/CLAUDE.md"
  click JEV "./internal/jev/CLAUDE.md"
```

## 模块索引

| 路径 | 职责 | 模块文档 |
|------|------|----------|
| `cmd/reposentinel` | 进程入口，委托 `internal/cli` | [cmd/CLAUDE.md](cmd/CLAUDE.md) |
| `internal` | 后端全部业务包（见子索引） | [internal/CLAUDE.md](internal/CLAUDE.md) |
| `internal/app` | 依赖装配、生命周期、后台任务 | [internal/app/CLAUDE.md](internal/app/CLAUDE.md) |
| `internal/cli` | serve/version/config/admin/doctor/healthcheck/backup/restore | [internal/cli/CLAUDE.md](internal/cli/CLAUDE.md) |
| `internal/config` | YAML + 环境变量加载与校验 | [internal/config/CLAUDE.md](internal/config/CLAUDE.md) |
| `internal/httpapi` | Chi 路由、REST API、中间件、SPA、Agent 发现端点 | [internal/httpapi/CLAUDE.md](internal/httpapi/CLAUDE.md) |
| `internal/store` | 领域模型、Store 接口、Ent 适配 | [internal/store/CLAUDE.md](internal/store/CLAUDE.md) |
| `internal/auth` | 管理员、密码、Session、CSRF、登录限流 | [internal/auth/CLAUDE.md](internal/auth/CLAUDE.md) |
| `internal/githubx` | App JWT、Webhook 验签、REST、运行时配置 | [internal/githubx/CLAUDE.md](internal/githubx/CLAUDE.md) |
| `internal/webhooksvc` | Webhook 业务管线编排 | [internal/webhooksvc/CLAUDE.md](internal/webhooksvc/CLAUDE.md) |
| `internal/normalizer` | 负载规范化、指纹、乱序保护 | [internal/normalizer/CLAUDE.md](internal/normalizer/CLAUDE.md) |
| `internal/rules` | 实时通知规则与短时聚合 | [internal/rules/CLAUDE.md](internal/rules/CLAUDE.md) |
| `internal/notify` | Outbox 领取、Telegram/HTTP 传递 | [internal/notify/CLAUDE.md](internal/notify/CLAUDE.md) |
| `internal/syncx` | 安装仓对账、外部仓轮询、调度 | [internal/syncx/CLAUDE.md](internal/syncx/CLAUDE.md) |
| `internal/ai` | OpenAI 兼容客户端、简报与分诊 | [internal/ai/CLAUDE.md](internal/ai/CLAUDE.md) |
| `internal/jev` | TypeSafe AI 判别式决策客户端、断路器、缓存与运行时 | [internal/jev/CLAUDE.md](internal/jev/CLAUDE.md) |
| `web` | React 管理台 + Go embed | [web/CLAUDE.md](web/CLAUDE.md) |
| `migrations` | Atlas 双轨 SQL 迁移嵌入 | [migrations/CLAUDE.md](migrations/CLAUDE.md) |
| `docs` | VitePress 用户/运维/架构文档 | [docs/CLAUDE.md](docs/CLAUDE.md) |
| `configs` | 示例 YAML 配置 | [configs/CLAUDE.md](configs/CLAUDE.md) |
| `deployments` | 测试用 Compose 等 | [deployments/CLAUDE.md](deployments/CLAUDE.md) |
| `scripts` | 文档站资源准备脚本 | [scripts/CLAUDE.md](scripts/CLAUDE.md) |

较小支撑包（文档并入 `internal/CLAUDE.md`）：`cryptox`、`digest`、`buildinfo`、`updatecheck`。

## 技术栈

| 层 | 技术 |
|---|------|
| 后端 | Go 1.26+，Chi 路由，Ent ORM，Atlas 迁移 |
| 前端 | React 19，TanStack Router/Query，Vite，pnpm 10.34.10，TypeScript |
| 数据库 | SQLite（默认）+ PostgreSQL（可选），双轨迁移 |
| 部署 | Docker / GHCR，CI 由 Tag `v*` 或 main/dev 推送触发 |
| 文档站 | VitePress（`docs/package.json`） |

## 开发命令

```bash
# 后端
go test ./...
go vet ./...
make build                    # 本地构建
make build-production         # 嵌入前端的生产构建（-tags production）

# 前端
pnpm --dir web install
pnpm --dir web typecheck      # 必须通过
pnpm --dir web test -- --run
pnpm --dir web build
# 可选 e2e：pnpm --dir web e2e

# 文档站
pnpm --dir docs install
pnpm run docs:dev
pnpm run docs:build

# 综合验证
make verify                   # fmt + test + vet + build + test-frontend
gofmt -l cmd internal migrations # CI 格式检查门禁，提交前必须无输出
```

## 提交规范

格式：`<emoji> <type>: <中文描述>`

| Emoji | 类型 | 说明 |
|-------|------|------|
| ✨ | feat | 新功能 |
| 🔧 / 🐛 | fix | 修复 |
| 🎨 | fix | UI/样式修复 |
| 📝 | docs | 文档 |

- 描述使用简体中文
- 禁止出现 `Co-Authored-By: Claude` 等 AI 生成标识
- 一个提交解决一个问题，不做无关改动
- **提交前必须执行代码格式化（强制）**：
  - 任何包含 Go 代码修改的提交，在 `git commit` 前**必须**对修改涉及的文件执行 `gofmt -w <相关文件>`（或运行 `gofmt -w cmd internal migrations`）。
  - 提交前必须执行 `gofmt -l cmd internal migrations`，确保输出为空。
  - CI (`.github/workflows/docker.yml`) 的 `Gofmt check` 步骤会在检测到任何未格式化文件时以 exit code 1 失败并阻断 Docker 镜像构建。

## 文档与提交措辞（强制）

- 变更记录（本文件变更记录表、`CHANGELOG.md`、`docs/`）与提交信息中，禁止出现「打磨」「全项目」「迭代」「第 X 轮 / N 轮」「批次」等描述执行过程或轮次的字眼。
- 变更记录只直述改动内容、原因与影响，不描述「做了几轮、怎么打磨」等过程信息；提交描述同理。
- **文档与变更记录规范**:
  - CHANGELOG.md 与 Releases 历史推荐按变更类型进行小节分类（如 `### 优化`、`### 新增`、`### 修复`、`### 安全`），条目采用 `- 模块/领域：自然语言说明` 格式，避免每行机械重复类型前缀。
  - 变更描述**必须使用简明、通俗的人类自然语言**，直述业务目的与影响，**严禁机械化罗列底层函数名、堆栈、变量细节或测试统计数字**。
  - 禁止出现「打磨全项目」「10 轮」「迭代」「补扫」等过程性空话。
  - CLAUDE.md 仅保留精简的高层级版本概括表格，完整历史与细节记录在 `CHANGELOG.md` 中。

## 数据库迁移（重要）

修改 Ent schema 后必须执行完整迁移流程：

```bash
# 1. 修改 schema 文件（internal/store/ent/schema/*.go）

# 2. 重新生成 Ent 代码
go generate ./internal/store/ent/...

# 3. 创建 Atlas 迁移（SQLite + PostgreSQL 各一份）
#    文件名格式：migrations/{sqlite,postgres}/YYYYMMDDHHMMSS_description.sql

# 4. 重算 atlas.sum 校验和（必须，否则 CI 失败）
go generate ./migrations/...

# 5. 验证迁移
go test ./migrations/...
```

注意事项：
- SQLite 和 PostgreSQL 迁移文件必须同步创建（部分仅 PG 需要的变更如 `bigint`/`jsonb` 可仅出现在 postgres 目录，但语义需一致）
- PostgreSQL 的 `integer`（int4）最大值 2,147,483,647；GitHub ID 已超过此值，相关字段必须用 `bigint`
- Ent 的 `field.Int64` 在 PostgreSQL 需要 `bigint` 迁移，不是 `integer`
- `atlas.sum` 校验和必须用 `go generate ./migrations/...` 重算，不可手写
- 迁移文件为不可变：已提交的迁移不要修改，只新增

## Ent ORM 约定

- Schema 定义在 `internal/store/ent/schema/`，修改后必须 `go generate`
- 领域模型在 `internal/store/domain.go`，Store 接口在同一文件（管理员/会话等亦见 `store.go`）
- 实现在 `internal/store/domain_stores.go` 及 `*_store.go`
- 物理表名通过 `entsql.Annotation{Table: "..."}` 固定，与 Atlas 迁移一致
- 新增字段需同步更新：schema → domain 模型 → store 实现 → fromEntity 映射

## 前端约定

- 路由：TanStack Router，路由树定义在 `web/src/app/router.tsx`（非 `web/src/routes/`）
- 数据获取：TanStack Query，`queryOptions` 模式
- API 客户端：`web/src/lib/api/client.ts`
- 类型与监控 API：`web/src/features/monitor/api.ts` 导出共享类型
- 认证 API：`web/src/features/auth/api.ts`
- 工具函数：`web/src/lib/format.ts`（如 formatRelativeTime）
- 侧边栏与壳层：`web/src/app/root-layout.tsx`
- 样式：`web/src/styles/globals.css` + `tokens.css`（产品样式以设计令牌为主；构建链含 Tailwind 4 插件）

## CI/CD 发布流程

项目使用 **Tag 触发 CI 发布**：

```bash
# 1. 确保 VERSION 文件、CHANGELOG.md、README.md 版本号一致

# 2. 提交发布改动
git commit -m "✨ feat: ..."

# 3. 创建 annotated Tag（版本与 VERSION 一致，例如 0.3.8）
git tag -a v0.3.8 -m "v0.3.8"

# 4. 推送分支和 Tag
git push origin main
git push origin v0.3.8
```

CI 自动执行：test → build-and-push（v* Tag 触发双架构 amd64+arm64）→ 推送 GHCR

镜像标签规则：
- `v*` Tag → `vX.Y.Z` + `latest`
- `main` 分支 → `main` + `main-<sha>`
- `dev` 分支 → `dev` + `dev-<sha>`

## 版本号

- 位置：根目录 `VERSION` 文件（如 `0.3.8`）
- 遵循 SemVer
- 发布时需同步更新：`VERSION`、`CHANGELOG.md`、`README.md` 徽章
- 二进制通过 `Makefile` ldflags 注入 `internal/buildinfo`

## 安全注意

- 不在代码或提交中暴露密钥、Token、Secret
- 敏感配置通过环境变量或主密钥 AES-GCM 加密（`cryptox`）
- Webhook 验签使用 HMAC-SHA256（`githubx`）
- Session 使用 HttpOnly Cookie + 双提交 CSRF
- 单管理员模型；登录限流；首次 setup 默认仅 loopback（`setup.allow_remote`）

## 关键路径速查

| 用途 | 路径 |
|------|------|
| 进程入口 | `cmd/reposentinel/main.go` |
| 装配 | `internal/app/bootstrap.go` |
| 生命周期 | `internal/app/run.go` |
| HTTP 路由 | `internal/httpapi/server.go` |
| 领域模型 | `internal/store/domain.go` |
| Ent schema | `internal/store/ent/schema/` |
| 示例配置 | `configs/reposentinel.example.yaml` |
| 架构说明 | `docs/reference/architecture.md` |
| Jev 决策引擎 | `internal/jev/` |
