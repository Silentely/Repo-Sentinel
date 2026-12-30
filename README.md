<p align="center">
  <img src="docs/public/logo.svg" width="80" height="80" alt="RepoSentinel Logo">
</p>

<h1 align="center">RepoSentinel</h1>

<p align="center">
  <strong>自托管 GitHub 仓库值守平台</strong><br>
  Webhook · 对账补漏 · 安全告警 · Telegram 通知
</p>

<p align="center">
  <img src="https://img.shields.io/badge/go-1.26+-00ADD8" alt="Go">
  <img src="https://img.shields.io/badge/node-24+-green" alt="Node.js">
  <img src="https://img.shields.io/badge/version-0.13.0-C45C26" alt="Version">
  <img src="https://img.shields.io/badge/license-see%20repo-lightgrey" alt="License">
</p>

<p align="center">
  <a href="https://repo.cosr.eu.org/guide/quick-start.html"><strong>快速开始</strong></a>
  ·
  <a href="https://repo.cosr.eu.org/deploy/docker.html">Docker 部署</a>
  ·
  <a href="https://repo.cosr.eu.org/reference/configuration.html">配置参考</a>
  ·
  <a href="https://repo.cosr.eu.org/README.html">文档总览</a>
</p>

<p align="center">
  <a href="https://repo.cosr.eu.org"><img src="https://img.shields.io/badge/docs-在线文档-C45C26" alt="Docs"></a>
</p>

---

## 项目简介

RepoSentinel 是面向个人与小团队的 **GitHub 仓库监控控制台**。它通过 GitHub App Webhook 实时接收 Issue、Pull Request、Actions 与安全告警，用 API 对账补漏，并把重要变化推送到 Telegram、企业微信、飞书、钉钉、Discord、Bark、Slack 或通用 HTTP Webhook。默认使用 SQLite，可选 PostgreSQL；单进程部署，管理后台嵌入同一二进制。

> 适合公网 VPS / 自建机房：一个容器（或一个二进制）即可完成值守，不依赖多用户 SaaS。

---

## 界面预览

#### 仪表盘（昼间浅色主题）

<p align="center">
  <img src="docs/public/images/dashboard-preview.png" alt="RepoSentinel 仪表盘浅色主题预览" width="100%">
</p>

<details>
<summary><b>展开查看更多界面截图（深色主题、全局指令面板、上游同步、AI 代码审查、多渠道通知、移动端等）</b></summary>

<br>

#### 仪表盘（夜间深色主题）
<p align="center">
  <img src="docs/public/images/dashboard-dark-preview.png" alt="RepoSentinel 仪表盘深色主题预览" width="100%">
</p>

#### 全局指令面板（⌘K 液态玻璃浮层）
<p align="center">
  <img src="docs/public/images/command-palette-preview.png" alt="全局指令面板预览" width="100%">
</p>

#### Fork Sync 上游同步与实时进度
<p align="center">
  <img src="docs/public/images/fork-sync-preview.png" alt="Fork Sync 上游同步预览" width="100%">
</p>

#### Pull Requests 智能代码审查与合规裁决
<p align="center">
  <img src="docs/public/images/pull-requests-ai-preview.png" alt="PR AI 审查报告预览" width="100%">
</p>

#### 仓库管理与外部公开仓监控
<p align="center">
  <img src="docs/public/images/repos-preview.png" alt="仓库管理预览" width="100%">
</p>

#### 多渠道通知矩阵（Telegram、飞书、钉钉、企微等）
<p align="center">
  <img src="docs/public/images/notifications-preview.png" alt="通知渠道配置预览" width="100%">
</p>

#### 外发通知 Outbox 投递追踪
<p align="center">
  <img src="docs/public/images/outbox-preview.png" alt="投递记录预览" width="100%">
</p>

#### Webhook 检查与事件回放 (Inspector)
<p align="center">
  <img src="docs/public/images/webhooks-preview.png" alt="Webhook Inspector 预览" width="100%">
</p>

#### Star Release 公开仓库依赖动态追踪
<p align="center">
  <img src="docs/public/images/starred-releases-preview.png" alt="Star Release 预览" width="100%">
</p>

#### GitHub App 账户授权与作用域管理
<p align="center">
  <img src="docs/public/images/github-preview.png" alt="GitHub App 账户授权与作用域管理预览" width="100%">
</p>

#### 智能值守、弹簧开关与系统偏好设置
<p align="center">
  <img src="docs/public/images/settings-preview.png" alt="系统设置预览" width="100%">
</p>

#### 移动端抽屉导航与响应式适配（深色主题）
<p align="center">
  <img src="docs/public/images/mobile-dashboard-preview.png" alt="移动端深色主题仪表盘预览" width="45%">
</p>

#### 管理员登录与安全认证
<p align="center">
  <img src="docs/public/images/login-preview.png" alt="登录页面预览" width="85%">
</p>

</details>

---

## 功能概览

| 模块 | 能力 |
|------|------|
| **实时采集** | GitHub App Webhook：Issue / PR / star / watch / workflow_run / Dependabot / Code Scanning / Secret Scanning |
| **安装与仓库** | installation / installation_repositories / repository 生命周期；自有仓与外部公开仓登记 |
| **可靠入库** | Delivery 幂等、事件指纹、乱序陈旧写入丢弃、首次基线抑制通知洪流 |
| **通知** | Outbox 持久化传递；多渠道矩阵（Telegram、飞书、企业微信、钉钉、Discord、Bark、Slack、自定义 Webhook）；失败重试与死信重试 |
| **定期报告（可选）** | 每日摘要 + 每周/每月报告，可按渠道独立订阅；正文可由 LLM 生成自然语言总结，失败自动回退模板 |
| **AI 告警分诊（可选）** | 新安全告警通知附带 AI 影响分析与处理建议；默认关闭，支持 OpenAI 兼容端点（可接本地模型） |
| **Jev 判别式决策（可选）** | TypeSafe AI 判别式决策引擎（通知降噪、PR 级联审查门控、ChatOps 安全护栏）；默认关闭（`enabled: false`），开启默认为影子观察（shadow），支持 15 分钟应急旁路降级与熔断防护 |
| **效能与分诊** | 维护者分诊收件箱（Inbox / Archived）与真人事件受控自动唤醒；前缀式高阶搜索语法（`is:open`、`author:` 等）；Cmd+K 全局指令面板与键盘快捷流 |
| **智能降噪** | 机器账号精准识别（Bot）；渠道级 Issue/PR 免打扰抑制与免打扰静默时段（安全高危告警严格豁免）；活跃仓对账时效遥测与态势胶囊 |
| **上游同步（Fork Sync）** | 通过 GitHub App 发现已授权 Fork，支持默认/自定义多分支映射、安全快进（Direct）、同名分歧分支 Merge Upstream、待审核 PR 流程、预演与定时同步 |
| **账户级模块作用域** | 按个人账户与组织 Installation 独立控制普通值守、Issues、PR、Actions、安全告警、Fork Sync 与 AI 审查等模块能力矩阵，严格遵循上层安全门控 |
| **统一任务中心** | 只读聚合对账、外部仓轮询、Star 列表同步、Release 轮询、Fork Sync 与 Outbox 投递的运行状态、失败详情与模块下钻（`/tasks`） |
| **AI 审查与配置中心** | 独立 `/ai` 模块集中管理模型配置、功能开关、PR 审查策略、Issue 分诊、CI 故障诊断、Token 用量与月度预算熔断 |
| **管理后台** | 基于统一设计系统构建四大语义导航分组（概览 / 工作区 / 自动化与运维 / 系统），支持表格与卡片视图切换、策略配置抽屉、展开行下钻、Cmd+K 指令面板与亮/暗主题 |
| **智能运维** | 原生 Web 与多渠道 ChatOps 闭环（一键采纳首响应、一键关闭工单）；GitHub App 60秒免手填 Manifest 配置向导；微内核插件基座契约 |
| **高危守卫** | 保护分支直推与强制推送实时秒级报警；AI 遥测持久化与月度预算熔断守卫；仓库重命名与转移自动愈合；通知渠道故障自动转移 |
| **决策雷达** | 动态仓库健康评分（A/B/C/D）与停滞工单哨兵；CI 失败故障归因聚类（Flaky网络/环境/测试/构建）；Release 破坏性变更与本地依赖影响雷达 |
| **安全基线** | 单管理员、Argon2id、Session + CSRF、主密钥 AES-GCM、敏感配置掩码 |
| **运维** | 健康检查、`/metrics`、结构化日志、Docker/GHCR、Compose |

---

## 技术栈

```
┌─────────────────────────────────────────────────────────┐
│  Frontend          React 19 + TypeScript                 │
│                    TanStack Router / Query               │
│                    Vite + Tailwind CSS                   │
├─────────────────────────────────────────────────────────┤
│  Backend           Go 模块化单体 + chi                    │
│                    Ent + Atlas 迁移                      │
│                    slog 结构化日志                       │
├─────────────────────────────────────────────────────────┤
│  Storage           默认 SQLite（WAL）                     │
│                    可选 PostgreSQL                       │
├─────────────────────────────────────────────────────────┤
│  Integration       GitHub App Webhook + REST             │
│                    Telegram Bot API / HTTP Webhook       │
├─────────────────────────────────────────────────────────┤
│  Infrastructure    GHCR 镜像 · Compose 单容器样例        │
└─────────────────────────────────────────────────────────┘
```

---

## 快速开始

### 前置条件

- Docker 24+ 与 Docker Compose（推荐生产路径）
- 或：Go 1.26+、Node.js 24+、pnpm 10.34.5（源码构建）
- 一个 GitHub App（接收 Webhook）与可选的 Telegram Bot

### Docker Compose

```bash
cp .env.example .env
# 必填 REPOSENTINEL_ENCRYPTION_KEY（openssl rand -base64 32）
# 建议填写 Webhook Secret、管理员账号或首次本机初始化

docker compose pull
docker compose up -d
curl -fsS http://127.0.0.1:8080/health/ready
```

默认镜像：`ghcr.io/silentely/repo-sentinel:latest`。私有包需先 `docker login ghcr.io`。

常用环境变量（完整见 [`.env.example`](.env.example) 与 [配置参考](https://repo.cosr.eu.org/reference/configuration.html)）：

| 变量 | 用途 |
|------|------|
| `REPOSENTINEL_ENCRYPTION_KEY` | 主密钥（必填，`openssl rand -base64 32`） |
| `REPOSENTINEL_PUBLIC_BASE_URL` | 对外 URL，生产用 HTTPS |
| `REPOSENTINEL_DATABASE_DRIVER` | `sqlite`（默认）或 `postgres` |
| `REPOSENTINEL_DATABASE_URL` | SQLite 文件 DSN 或 Postgres 连接串 |
| `REPOSENTINEL_GITHUB_WEBHOOK_SECRET` | GitHub 入站 Webhook Secret（也可在管理台 GitHub App 页填写） |
| `REPOSENTINEL_ADMIN_USERNAME` / `PASSWORD` | 可选，预置唯一管理员 |

浏览器打开 <http://127.0.0.1:8080>，完成唯一管理员创建（或使用环境变量预置）。

GitHub App Webhook URL：

```text
https://你的域名/webhooks/github
```

GitHub App 常用监控权限：Metadata、Contents、Issues、Pull requests、Checks、Commit statuses、Actions 均设为 Read-only；安全告警和写入功能按需授权。已有安装增加权限后，需要在 GitHub 批准新增权限。详见 [权限清单与生效步骤](https://repo.cosr.eu.org/deploy/docker.html#_4-5-repository-permissions-按功能授权)。

完整步骤见 [Docker 部署](https://repo.cosr.eu.org/deploy/docker.html) 与 [快速开始](https://repo.cosr.eu.org/guide/quick-start.html)。

### 源码运行

```bash
pnpm --dir web install && pnpm --dir web build
OUTPUT=.tmp/reposentinel BUILD_CHANNEL=local make build-production

REPOSENTINEL_HTTP_ADDR=127.0.0.1:8080 \
REPOSENTINEL_DATABASE_DRIVER=sqlite \
REPOSENTINEL_DATABASE_URL=file:./.tmp/reposentinel.db \
REPOSENTINEL_ENCRYPTION_KEY="$(openssl rand -base64 32)" \
REPOSENTINEL_GITHUB_WEBHOOK_SECRET=dev-secret \
.tmp/reposentinel serve
```

---

### Fork Sync 上游同步

管理员可在 **上游同步**（`/fork-sync`）发现 GitHub App 已获授权的 Fork，检查与直接上游的差异，按仓库选择只读监控、安全快进或提交待审核 PR，并查看逐仓运行历史。

1. 确认 GitHub App 已安装到目标 Fork。在 **上游同步** 保留默认 `Monitor`，先执行手动检查。
2. 对小范围试点仓库批准所需的 GitHub App 写权限，设置 `PR` 或 `Direct` 策略后先执行 **预演**。确认上游、目标分支与拟执行动作，再手动同步。
3. 确认试点结果后，按需在 **设置** 启用定时同步。默认关闭定时同步，管理员仍可手动执行。

参见 [Fork Sync 配置、运维与 Forkkeeper 迁移指南](docs/guide/fork-sync.md)。

## 文档

完整使用文档见已部署的**文档站**：[https://repo.cosr.eu.org](https://repo.cosr.eu.org)。

| 文档 | 说明 |
|------|------|
| [快速开始](https://repo.cosr.eu.org/guide/quick-start.html) | 构建、启动、首次管理员 |
| [Docker 部署](https://repo.cosr.eu.org/deploy/docker.html) | 镜像、环境变量、SQLite/Postgres、Webhook |
| [源码部署](https://repo.cosr.eu.org/deploy/source.html) | 本地源码构建与运行 |
| [反向代理](https://repo.cosr.eu.org/deploy/reverse-proxy.html) | HTTPS/反代部署 |
| [配置参考](https://repo.cosr.eu.org/reference/configuration.html) | 全部环境变量、数据库、主密钥 |
| [运维手册](https://repo.cosr.eu.org/reference/ops.html) | 健康检查、备份、升级 |
| [管理员与 Session](https://repo.cosr.eu.org/guide/administrator.html) | 初始化、改密、CLI 重置 |
| [健康与版本](https://repo.cosr.eu.org/guide/health-and-version.html) | 运行状态查询与版本 |
| [列表 API](https://repo.cosr.eu.org/guide/list-api.html) | 事件等列表接口 |
| [Jev 决策引擎运维](https://repo.cosr.eu.org/guide/jev-operations.html) | 架构定位、上线门禁、密钥轮换与应急降级 |
| [系统架构](https://repo.cosr.eu.org/reference/architecture.html) | 模块与数据流 |
| [功能介绍](https://repo.cosr.eu.org/features.html) | 能力边界与非目标 |
| [常见问题](https://repo.cosr.eu.org/faq.html) | 部署与使用排障 |
| [文档总览](https://repo.cosr.eu.org/README.html) | 完整导航 |

以下为面向维护者与贡献者的仓库文档：

| 文档 | 说明 |
|------|------|
| [贡献指南](CONTRIBUTING.md) | Issue / PR 要求与开发约定 |
| [安全策略](SECURITY.md) | 漏洞报告与部署基线 |

---

## 开发与验证

```bash
go test ./...
go vet ./...
pnpm --dir web test -- --run
pnpm --dir web typecheck
pnpm --dir web build
pnpm --dir docs install
pnpm run docs:build
```

CLI：`serve` · `version` · `config validate` · `admin reset-password` · `doctor` · `healthcheck` · `backup` · `restore`。

---

## 目录结构（节选）

```text
Repo-Sentinel/
├── cmd/reposentinel/     # 入口
├── internal/             # 配置、认证、HTTP、存储、规范化、规则、通知、Jev 决策引擎
├── migrations/           # SQLite / PostgreSQL Atlas 迁移
├── web/                  # React 管理后台（可嵌入二进制）
├── docs/                 # VitePress 文档
├── deployments/          # 测试用 Compose 等
├── Dockerfile
├── docker-compose.yml
└── VERSION
```

---

## 安全提示

- 主密钥 `REPOSENTINEL_ENCRYPTION_KEY` 与数据库**一并**纳入运维备份；密钥丢失则库内加密凭据无法解密。
- 首次 Web setup 默认仅 loopback；公网初始化需显式 `REPOSENTINEL_SETUP_ALLOW_REMOTE=true`，完成后关闭。
- Session 使用 HttpOnly Cookie；写操作需要 CSRF。
- Secret Scanning 相关路径不保存真实 Secret 明文。

---

## 版本

当前版本以仓库根目录 [`VERSION`](VERSION) 为准（SemVer，无 `v` 前缀）。构建可通过 `make` 的 ldflags 注入 Git SHA 与构建时间。
