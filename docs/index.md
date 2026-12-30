---
layout: home
title: RepoSentinel 文档
description: 自托管 GitHub 仓库动态与安全告警监控平台

hero:
  name: RepoSentinel
  text: 自托管的 GitHub 仓库值守
  tagline: Webhook · 安全告警 · 可靠通知 · SQLite / PostgreSQL
  image:
    src: /logo.svg
    alt: RepoSentinel
  actions:
    - theme: brand
      text: 快速开始
      link: /guide/quick-start
    - theme: alt
      text: 功能介绍
      link: /features
    - theme: alt
      text: Docker 部署
      link: /deploy/docker
    - theme: alt
      text: GitHub
      link: https://github.com/Silentely/Repo-Sentinel

features:
  - icon: 📡
    title: 实时 Webhook
    details: Issue、PR、Actions 与三类安全告警及时入库；Delivery 幂等，乱序不回滚。
  - icon: 🛡️
    title: 基线与可靠落库
    details: 新安装仓库先建快照基线，避免历史通知洪流；指纹去重与陈旧写入保护。
  - icon: 📣
    title: 可靠通知
    details: Outbox 持久化；Telegram 与 HTTPS Webhook；失败重试与死信重试。
  - icon: 🎛️
    title: 值守仪表盘
    details: KPI 滚动遥测、仓库与基线、可拖拽排序面板与投递记录；哨塔台账昼夜双主题界面。
  - icon: 🔐
    title: 单用户安全基线
    details: 唯一管理员、Session/CSRF、主密钥加密凭据、敏感字段掩码。
  - icon: 🐳
    title: 容器友好
    details: 多阶段镜像与 Compose 样例；默认 SQLite 卷持久化。
---

## 界面展示

RepoSentinel 控制台采用 **Watchtower Ledger（哨塔台账 / 矿物青石）** 视觉设计语言：冷调矿物青石底色、1px 结构细线、克制的柔和阴影与紧凑圆角，搭配统一的贝塞尔缓动曲线、滚动遥测数字、弹簧开关、进度环与浮层微交互，兼顾昼夜双主题下的生产级可读性。

### 监控控制台与核心仪表盘（昼间浅色）
::: tip 监控总览
仪表盘集中展示跨仓库核心 KPI 滚动指标、Fork Sync 与后台任务双栏健康状态、Star 增长曲线及可拖拽排序的近期事件面板。
:::

![仪表盘浅色主题预览](/images/dashboard-preview.png)

### 监控控制台与核心仪表盘（夜间深色）
::: tip 夜间哨塔（Night Watch）
低眩光深岩黑曜底色与雷达青信号轨，适配长时间值守与夜间排障场景。
:::

![仪表盘深色主题预览](/images/dashboard-dark-preview.png)

### 全局指令面板（⌘K 液态玻璃浮层）
::: tip 键盘优先导航
支持 `Cmd+K` / `Ctrl+K` 随时唤起全局指令面板、跨页快速跳转、仓库直达及危险操作二次确认；吸顶顶栏与指令浮层采用边缘折射液态玻璃材质（自动降级为清晰磨砂玻璃）。
:::

![全局指令面板预览](/images/command-palette-preview.png)

### Fork Sync 上游同步与实时进度
::: tip 多分支上游同步
统一展示任务进度环、动态进度条、分栏标签切换与 Fork 同步健康统计，支持只读检查、预演、安全快进及待审核 PR 工作流。
:::

![Fork Sync 上游同步预览](/images/fork-sync-preview.png)

### Pull Requests 智能代码审查与合规裁决
::: tip AI 代码审查与敏感资产嗅探
PR 提交或更新时异步审查 Diff，给出健康评分、破坏性风险与维护者合入裁决（Ready to Merge / Block Risk 等），秒级嗅探敏感资产变动。
:::

![Pull Requests AI 审查预览](/images/pull-requests-ai-preview.png)

### 仓库列表与外部公开仓监控
::: tip 仓库管理
支持对自有组织仓库与外部关键开源依赖仓进行分级管理、增量同步与基线健康检查。
:::

![仓库列表预览](/images/repos-preview.png)

### 多渠道通知矩阵与聚合调度
::: tip 全渠道触达与防刷屏
支持 Telegram、飞书、企业微信、钉钉、Discord、Bark、Slack 与 HTTP Webhook，支持视图切换、一键复制目标地址、独立订阅类型勾选与免打扰静默时段。
:::

![通知渠道配置预览](/images/notifications-preview.png)

### 通知投递 Outbox 与实时交付排障
::: tip 投递可靠性保障
所有外发通知落库入 Outbox，提供完整的投递状态追踪、详情排障抽屉与死信一键重试。
:::

![投递记录预览](/images/outbox-preview.png)

### Webhook 负载检查与实时回放 (Inspector)
::: tip 零丢失可追溯
实时记录每一笔入站 GitHub Webhook Delivery，支持结构化元数据穿透检查与事件一键重放。
:::

![Webhook 检查与回放预览](/images/webhooks-preview.png)

### Star Release 公开仓库动态追踪
::: tip 依赖上游更新雷达
关注关键开源依赖的最新版本发布，ETag 条件轮询节省配额，支持 AI 中文提炼更新速览。
:::

![Star Release 追踪预览](/images/starred-releases-preview.png)

### GitHub App 账户授权与作用域管理
::: tip 账户级模块能力矩阵
按个人账户与组织 Installation 独立控制普通值守、Fork Sync 及子模块能力，支持组织历史数据安全治理与凭据向导。
:::

![GitHub App 账户授权与作用域管理预览](/images/github-preview.png)

### 智能值守配置与系统偏好
::: tip 灵活配置
采用回弹开关与带状态反馈的保存按钮，可自定义运维时区、周期报告、数据保留策略、全局功能开关与双因素认证（2FA）。
:::

![系统设置预览](/images/settings-preview.png)

### 移动端抽屉与响应式设计（深色主题）
::: tip 随时随地掌上运维
完美适配移动端视口，提供流畅的离屏抽屉导航与无横向溢出卡片式排版。
:::

![移动端控制台预览](/images/mobile-dashboard-preview.png)

### 管理员登录与安全认证
::: tip 沉静坐标底图与安全边界
登录与首次初始化页采用低对比呼吸坐标网格与克制标题入场，支持亮/暗主题即时切换。
:::

![登录页面预览](/images/login-preview.png)
