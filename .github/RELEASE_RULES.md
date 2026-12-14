# RepoSentinel 发布规则

> V3.0 轻量化发布模式（Lightweight Release Mode）。本文件为维护者和 Release Manager Agent 执行源码版本与 GitHub Release 发布的权威规则。
> 镜像标签与运维说明见 [发布与镜像](../docs/reference/release.md)。

## 发布职责与完成条件

发布流程为环境检查 → 发布状态识别 → 变更审计 → 版本判定 → 用户确认 → 更新版本与日志 → 提交 dev → 合并 main → 创建标签 → 创建 GitHub Release → 回同步 dev → 最终核验。

正式发布完成时，远端 main、发布 Commit、VERSION、CHANGELOG、正式 Git Tag 和 GitHub Release 必须一致。dev 必须包含发布 Commit，回同步受阻时单独报告待处理状态。

正常发版只需要一次明确的版本确认。确认后自动完成后续正常步骤。非快进合并、历史异常、标签或版本冲突、发布范围实质变化，以及规则或保护机制调整，需要专项授权。

执行过程中优先复用仓库已有机制，保持最小变更，保留用户和其他开发者的有效工作。先识别已完成步骤，再从最近安全节点续跑。

## 轻量化执行范围

### 发布一致性检查

允许读取与发布相关的文件、提交、PR 说明和历史 Release，执行 Git 状态、分支关系、Commit SHA、版本合法性、文件差异、标签及 Release 一致性检查。允许使用 `git diff --check` 检查发布文件差异。

### 测试、构建与镜像验证

发布 Agent 禁止为发版主动执行以下操作，也不得用其他形式的测试替代已取消项目。

- Go 测试、Race、覆盖率、Vet 和代码 Lint 等代码质量任务。
- 前端 Typecheck、Lint、单元测试、集成测试、E2E 和全量回归。
- Go 编译、`make build`、前端生产构建、性能与压力测试。
- 仅为测试或构建安装项目依赖、工具链或修改锁文件。
- Docker 镜像构建、拉取、容器运行、Compose 部署和容器冒烟测试。
- GHCR API、Manifest、多架构、latest 标签、镜像版本注入、容器健康与日志验证。
- Docker Image 工作流查询、等待或轮询。

上述任务从主动发版门禁中移除。未执行项目必须如实标注为未执行或跳过，禁止标记为通过，禁止声称镜像已经更新、可拉取或可运行。

### CI/CD 与 GitHub 强制保护

分支推送、版本更新、Tag 和 Release 创建可按现有配置被动触发 GitHub Actions。发布 Agent 不主动触发额外工作流，不等待非强制 CI，不取消或禁用运行中的工作流。

必须遵守 GitHub 分支与标签保护、仓库规则集、required checks 和 PR 合并要求。禁止通过管理员绕过、强推、修改保护规则或禁用 CI 解除阻塞。

正常推送或合并被拒绝，或已确认存在尚未满足的强制条件时，停止在安全节点，报告实际错误和所需条件。允许核实适用的强制保护条件，禁止因此恢复主动测试、构建、Docker Image 查询或工作流轮询。外部条件满足后重新核验并续跑。

发布准备及发版期间，禁止修改 CI/CD 配置、Dockerfile、Compose 镜像配置、GHCR 发布配置、测试与断言、业务代码、依赖及锁文件。发布规则或保护机制调整必须单独获得授权。

## 版本号与发布记录

采用正式 SemVer `MAJOR.MINOR.PATCH`，暂不使用 `-alpha`、`-beta` 或 `-rc`。引入预发布版本需要先获得授权并更新本规则。

| 类型 | 触发条件 |
|------|----------|
| MAJOR | 不兼容 API、配置或数据迁移，以及其他破坏性变更 |
| MINOR | 向后兼容的新功能、新模块或显著新增能力 |
| PATCH | Bug、UI、兼容性性能修复，以及符合发布条件的文档、CI 或依赖更新 |

混合变更取最高等级。结合实际代码差异、提交、PR 说明、CHANGELOG 和兼容性综合判定，禁止只按 Emoji 或提交类型机械递增。纯文档、CI 和依赖变更可以按 PATCH 评估，是否发布须纳入用户确认。

| 位置 | 规则 |
|------|------|
| 根目录 `VERSION` | 唯一产品版本源，纯 `X.Y.Z` 文本，无 `v` 前缀，以换行结束 |
| Git Tag | `vX.Y.Z`，使用 Annotated Tag，消息为纯 `vX.Y.Z` |
| Makefile ldflags 与 CI build-arg | 沿用既有版本读取和注入机制 |
| `web/package.json` 与根目录 `package.json` | 私有前端或文档工具包版本，发版时禁止修改其 version |
| `CHANGELOG.md` | Keep a Changelog，保留 Unreleased，新增目标版本章节 |
| 根目录与相关模块 `CLAUDE.md` | 记录精简中文版本摘要，按实际模块影响更新 |
| README 版本徽章与文档固定版本示例 | 与正式版本同步，保留其他无关内容 |

## Step 0 环境检查与发布状态识别

首先读取本规则，再精确检查 VERSION、CHANGELOG、CLAUDE、README、Makefile、发布相关工作流配置、`docs/deploy/docker.md` 及最近 3～5 个正式 GitHub Release。使用已知路径，避免无目的全仓扫描。

```bash
git rev-parse --show-toplevel
git remote -v
git branch --show-current
git status --porcelain
git fetch origin --prune --tags
gh auth status
git config user.name
git config user.email
git rev-parse dev origin/dev main origin/main
```

确认 origin 对应 `Silentely/Repo-Sentinel`、工作区干净、Git Author 有效、CLI 已认证、远端分支可访问且具备必要发布权限。正常新发版从 dev 开始。

本地 dev 和 origin/dev 必须直接比较 SHA。工作区干净且本地仅落后远端时，可使用 fast-forward 同步。存在本地独立提交、未经确认的修改或历史分叉时停止，禁止覆盖。

识别 VERSION 和目标 CHANGELOG 是否已预置、发布提交是否存在、dev/main 是否已推送、Tag/Release 是否存在，以及 dev 是否已包含发布提交。部分完成的事务优先恢复，禁止重复递增版本或创建相同对象。相同发布事务已有可靠的明确审批记录时，复用该审批。

## Step 1 发布范围与分支审计

```bash
git merge-base origin/main origin/dev
git merge-base --is-ancestor origin/main origin/dev
git log origin/main..origin/dev --oneline
git diff --stat origin/main...origin/dev
```

- main 是 dev 的祖先时，按 fast-forward 继续。
- 有共同祖先且双方存在独立提交时，列出双方提交、文件差异和风险，等待非快进合并专项授权。
- 无共同祖先时，停止自动发布，说明实际历史与文件树差异并请求专项授权。

未经授权禁止使用 `--allow-unrelated-histories`、`-X ours`、`-X theirs`、强制重置或强推处理异常历史。

确定最近正式 GitHub Release、最新正式 SemVer 标签、上次发布 Commit、可作为当前历史比较基准的已发布标签、尚未发布提交和实际文件差异。最新版本号与历史比较基准分别核实，禁止仅依赖 `git describe`。上次标签不在 dev 历史内时，结合 main、历史 Release、CHANGELOG 和实际 Diff 追溯范围。

不存在可发布新变更、当前版本已完整发布、范围无法可靠确定，或版本与标签存在未解决冲突时，停止正常新发版。

## Step 2 版本判定与用户确认

```bash
tr -d '[:space:]' < VERSION
git tag --list 'v*' --sort=-version:refname
```

版本必须是无前导零、无前缀和后缀的合法正式 SemVer。新版本必须高于最近正式发布版本。

- VERSION 等于已发布版本且存在新变更时，正常计算下一版本。
- VERSION 已提前升高且有对应 CHANGELOG 时，优先核验并复用候选预置版本。
- VERSION 低于已发布版本时，先调查漏同步、回滚或并行开发等原因，经版本审批后处理。

完成只读分析与轻量级检查后，输出发布预案，包含当前 VERSION、最近正式版本、建议版本、升级等级、待发布提交数量、功能与修复摘要、兼容性、分支关系、合并方式、预计修改文件、CHANGELOG 状态、历史 Release 格式来源及已知风险或阻塞。

预案明确标注测试、构建、非强制 CI 等待和 Docker/GHCR 验证按轻量化策略跳过，并询问 **是否确认发布 vX.Y.Z？**

获得明确确认后才允许修改发布文件、提交、推送、合并、创建 Tag 或 Release。预置版本仍须审批。

## Step 3 更新版本与日志

仅修改必要发布元数据和记录，已有正确内容直接复用。

1. 将已确认版本写入根目录 VERSION，使用 `X.Y.Z` 加换行。
2. 在 CHANGELOG 保留新的 Unreleased，创建或核对唯一的 `## [X.Y.Z] - YYYY-MM-DD` 章节。日期使用实际 UTC 发布日期，续跑时核实日期。沿用中文新增、优化、修复、安全等历史栏目，合并同主题内容并按需更新比较链接。
3. 根目录 CLAUDE 顶部版本表增加目标版本的精简摘要。重大模块按需同步模块 CLAUDE，日期沿用现有 UTC 格式。
4. 更新 README 已有版本徽章和 `docs/deploy/docker.md` 等文档中的既有固定版本示例。

内容优先描述已完成的用户可感知变化，准确说明兼容性和迁移事项。禁止机械复制全部提交、夸大能力、加入内部执行备注、重复章节或改写已发布历史。

## Step 4 提交并推送 dev

```bash
git diff --check
git diff --stat
git diff
```

核实版本与审批一致、记录准确、无敏感信息，且修改仅覆盖必要发布文件。按实际文件精确暂存，禁止无条件使用 `git add -A`。

```bash
git add VERSION CHANGELOG.md CLAUDE.md README.md
# 仅在实际修改时追加部署文档及相关模块 CLAUDE.md
git diff --cached --check
git diff --cached --stat
git commit -m "🔧 chore: 发布版本号同步至 X.Y.Z"
```

提交语言使用中文，遵循仓库 `<emoji> <type>: <中文描述>` 约定，发布同步使用 `chore`。保留既有 Author，禁止 AI 署名、空提交或混入功能开发代码。已有正确发布提交时直接复用。

推送前刷新远端，直接比较 origin/dev 与此前记录的 SHA，并复核 origin/main 和发布范围。出现竞争性更新时停止并重新评估，发布范围实质变化需重新审批。

```bash
git fetch origin --prune --tags
git push origin dev
git ls-remote origin refs/heads/dev
```

记录并核实远端发布候选 Commit SHA。推送失败停止，禁止强推。

## Step 5 合并 main

刷新远端并核验 origin/dev 包含已审批发布提交、版本文件一致、main 仍满足已审批分支关系、目标 Tag 无冲突，以及发布范围未实质变化。

```bash
git fetch origin --prune --tags
git merge-base --is-ancestor origin/main origin/dev
```

确认本地 main 已安全同步 origin/main。仅落后时可先 fast-forward，存在本地独立提交时停止。满足条件后执行发布快进，并核实目标为已记录的发布候选 Commit。

```bash
git switch main
git merge --ff-only origin/dev
git push origin main
git ls-remote origin refs/heads/main
```

GitHub 要求 PR 时使用仓库允许的正常 PR 合并方式。遇到强制检查或保护阻塞时保留当前状态并报告，禁止绕过。经过批准的非快进或 PR 合并产生新 Commit 时，记录最终 main 发布 Commit 并重新核验元数据和文件差异。

main 已包含目标发布提交且记录正确时，跳过重复合并。任何未经批准的历史异常均需先停止处理。

## Step 6 创建正式标签

先检查本地和远端同名标签。

```bash
git tag -l "vX.Y.Z"
git ls-remote --tags origin "refs/tags/vX.Y.Z" "refs/tags/vX.Y.Z^{}"
```

确认远端 main 已包含最终发布 Commit，再对明确 SHA 创建 Annotated Tag。`RELEASE_COMMIT` 为已核验的最终 main 发布 Commit。

```bash
git tag -a "vX.Y.Z" "$RELEASE_COMMIT" -m "vX.Y.Z"
git push origin "vX.Y.Z"
git ls-remote --tags origin "refs/tags/vX.Y.Z" "refs/tags/vX.Y.Z^{}"
```

核验对象类型为 Annotated Tag，并解引用核对 Commit。禁止将 Tag Object SHA 直接当作 Commit SHA。

已有标签类型和目标 Commit 均符合相同发布事务时复用。目标或类型冲突时停止，禁止删除、覆盖、移动公开标签或强推。

## Step 7 创建 GitHub Release

GitHub Release 为必做环节。核对最近 3～5 个正式 Release 的标题、语言、栏目、Emoji 和列表风格，沿用现行格式，默认标题为 `RepoSentinel vX.Y.Z`。

从 CHANGELOG 的目标二级版本标题开始，提取至下一个二级标题之前。保留有内容的栏目，排除 Unreleased、其他版本、空栏目、内部备注及敏感信息。正文必须非空且反映本次实际变更。

先查询目标 Release 是否存在。一致则复用，不一致时停止，禁止自动覆盖。将正文写入安全临时 Markdown 文件后创建，`RELEASE_NOTES_FILE` 指向该文件。

```bash
gh release create "vX.Y.Z" \
  --repo Silentely/Repo-Sentinel \
  --title "RepoSentinel vX.Y.Z" \
  --notes-file "$RELEASE_NOTES_FILE" \
  --verify-tag
```

禁止使用 `--generate-notes` 替代历史格式，禁止重复创建、误标 Prerelease、保留为 Draft 或上传未经要求的构建产物。核实标签、标题、正文、正式发布状态和 Release URL。

## Step 8 main → dev 回同步

```bash
git fetch origin --prune
```

- dev 已包含正式发布 Commit 时直接完成，避免空提交或无关 Merge Commit。
- origin/dev 是 origin/main 的祖先时，先确认本地 dev 可安全同步，再执行 fast-forward 回同步。

```bash
git switch dev
git merge --ff-only origin/main
git push origin dev
```

发布期间 dev 有新提交时保留全部工作，先核实 main 是否已被 dev 包含。需要非快进合并时等待专项授权，禁止强推、重置、覆盖分支或丢弃提交。

回同步阻塞时保留已完成的正式 Release，并报告“正式版本已发布，开发分支回同步未完成”。

## Step 9 最终核验与交付

最终核验限于 Git、发布元数据与 GitHub Release。

- 远端 main 包含最终发布 Commit。
- 远端 dev 包含该 Commit，或明确报告回同步待处理。
- 远端 Tag 存在，类型正确，解引用后指向最终发布 Commit。
- 标签对应 VERSION、CHANGELOG、README 和部署文档版本一致。
- Release 的 Tag、标题、正文与目标一致，正文非空，Draft 和 Prerelease 均为 false，URL 可获取。
- 发布提交的完整 Diff 已复核，范围仅包含必要发布文件。
- 安全切回 dev，确认工作区干净，仅清理本次自行创建的临时文件。

输出版本、上一版本、升级等级、发布 SHA、元数据检查结果、main/Tag/Release 状态、dev 回同步状态、当前分支、工作区、功能修复摘要、兼容性变化和 Release 链接。测试、构建、非强制 CI 等待和镜像相关验证逐项标注跳过。

发布阻塞时报告最后成功阶段、当前 main/dev/Tag/Release 状态、实际错误、已完成的远端修改、安全续跑条件及最小恢复操作。禁止把未完成步骤标记成功。

## 断点恢复与异常处理

| 当前状态 | 恢复方式 |
|----------|----------|
| 仅完成预案 | 核实范围并等待版本确认 |
| VERSION 已修改但未提交 | 确认变更来源及审批，核实工作区后续跑 |
| 正确发布提交已存在 | 复用提交 |
| dev 已推送 | 核验远端后继续 main |
| main 已更新 | 跳过重复合并 |
| Tag 已存在且正确 | 复用标签并继续 Release |
| Tag 已推送但 Release 缺失 | 保留标签，补建 Release |
| Release 已存在且一致 | 复用 Release，仅处理剩余步骤 |
| Release 完成但 dev 未同步 | 仅处理安全回同步 |
| 全流程完成 | 直接报告已发布 |
| 标签、版本或历史冲突 | 停止并报告，等待专项授权 |
| 强制保护未满足 | 保留状态并报告，外部条件满足后核验续跑 |
| API 请求超时或暂时失败 | 先查询远端真实状态，再对确认安全、幂等的操作有限重试 |

禁止自动回滚远端已成功步骤、删除公开标签、覆盖历史 Release、强推 main/dev 或重写共享历史。

## 紧急热修复与版本回退

热修复从最近正式标签创建独立分支。修复开发完成后，通常提升 PATCH，并遵循同样的版本确认、Git 安全检查、GitHub 强制保护、正式标签、Release 和 dev 同步流程。热修复采用本文件的轻量化发布范围。

已发布版本出现问题时保留公开历史，优先修复并发布新 PATCH。必要时经授权在 GitHub Release 标注问题版本。部署回退由单独的运维任务处理。
