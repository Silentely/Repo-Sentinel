import { type CodeReviewResult, type Repository } from "./api";
import { isBotUser } from "./list-shared";

export interface WorkItem {
  id: string;
  kind: string;
  number: number;
  title: string;
  state: string;
  html_url: string;
  author: string;
  author_is_bot?: boolean;
  repository_id?: string;
  repository_full_name?: string;
  draft?: boolean;
  merged?: boolean;
  labels?: string[];
  assignees?: string[];
  milestone?: string;
  source_updated_at?: string;
  review_state?: string;
  review_decision?: string;
  reviewers?: string[];
  check_status?: string;
  check_conclusion?: string;
  checks_total?: number;
  checks_passed?: number;
  ignored?: boolean;
}

/** 与后端搜索字段保持一致的前端防御性过滤；后端负责全量分页与 total。 */
export function filterWorkItemsByText(items: WorkItem[], textQuery: string): WorkItem[] {
  const lower = textQuery.trim().toLowerCase();
  if (!lower) return items;
  return items.filter((it) => {
    const titleMatch = it.title ? it.title.toLowerCase().includes(lower) : false;
    const authorMatch = it.author ? it.author.toLowerCase().includes(lower) : false;
    // 后端对纯数字搜索按工作项编号精确匹配，前端防御性过滤保持同一口径。
    const numMatch = String(it.number ?? "") === lower;
    const repoMatch = it.repository_full_name
      ? it.repository_full_name.toLowerCase().includes(lower)
      : false;
    return titleMatch || authorMatch || numMatch || repoMatch;
  });
}

/**
 * 按搜索语法的 `repo:` 引用解析活跃仓 ID：支持 full_name、短名（均忽略大小写）与仓库 ID 精确匹配。
 * 未命中（仓库不在活跃列表或拼写有误）返回空串，调用方据此清空而非残留上一次的仓库筛选。
 */
export function resolveRepoId(repos: Repository[], reference: string | undefined): string {
  if (!reference) return "";
  const lower = reference.toLowerCase();
  const found = repos.find(
    (r) =>
      r.full_name.toLowerCase() === lower ||
      r.name.toLowerCase() === lower ||
      r.id === reference,
  );
  return found?.id ?? "";
}

export interface WorkflowRun {
  id: string;
  workflow_name: string;
  run_number: number;
  head_branch: string;
  conclusion?: string | null;
  status: string;
  html_url: string;
  repository_id?: string;
  repository_full_name?: string;
  actor?: string;
  event?: string;
  run_attempt?: number;
  run_started_at?: string;
  run_completed_at?: string;
  ignored?: boolean;
}

export interface SecurityAlert {
  id: string;
  alert_kind: string;
  alert_number: number;
  state: string;
  severity: string;
  rule_or_dependency: string;
  html_url: string;
  repository_id?: string;
  repository_full_name?: string;
  ignored?: boolean;
}

// ---------- 分页列表共享构件 ----------

/** 分页列表查询封装：统一 per_page=50 翻页、items/total 提取，三张列表页共用。 */

export function isBotAuthor(author?: string, authorIsBot?: boolean): boolean {
  if (authorIsBot !== undefined) return authorIsBot;
  return isBotUser(author);
}

export function getReviewSkipMessage(review: CodeReviewResult): string {
  if (review.review_status !== "skipped") return "";
  return review.skip_reason === "jev_documentation_only"
    ? "已跳过深度审查：文档变更（Jev 门控）"
    : "已跳过深度审查：本地规则确认的文档变更";
}

export function formatReviewMarkdown(review: CodeReviewResult, item?: WorkItem): string {
  if (review.review_status === "skipped") {
    const skipMsg = getReviewSkipMessage(review);
    const parts: string[] = ["## 🤖 RepoSentinel AI Code Review\n"];
    parts.push(`> ⏭️ **${skipMsg}**\n`);
    if (item?.author) {
      const botTag = isBotAuthor(item.author, item.author_is_bot) ? " [Bot]" : "";
      parts.push(`**PR 作者**: @${item.author}${botTag}\n`);
    }
    if (review.summary) {
      parts.push(`> **审查说明**: ${review.summary}\n`);
    }
    if (review.head_sha) {
      parts.push(`\n*Commit: ${review.head_sha}*`);
    }
    return parts.filter(Boolean).join("\n");
  }
  const parts: string[] = ["## 🤖 RepoSentinel AI Code Review\n"];
  if (review.security_risks && review.security_risks.length > 0) {
    parts.push("> 🚨 **安全风险警示**：检测到潜在安全风险或不可信外部引用，合并前请务必人工核验！\n");
  } else if (review.score < 60) {
    parts.push("> ⚠️ **质量风险警示**：代码健康评分较低，建议优化修复后再行合入。\n");
  }
  const scoreBadge =
    review.score < 60 || (review.security_risks && review.security_risks.length > 0)
      ? "🔴 高危风险"
      : review.score < 80 || (review.breaking_risks && review.breaking_risks.length > 0)
      ? "🟡 需关注"
      : "🟢 健康";

  const conf = review.confidence && review.confidence >= 1 && review.confidence <= 5
    ? review.confidence
    : (review.score >= 80 && !review.diff_truncated ? 5 : 4);

  const category = review.category || "Code Change";
  let categoryBadge = category;
  if (categoryBadge.includes("Security")) categoryBadge = "🛡️ " + categoryBadge;
  else if (categoryBadge.includes("Bug")) categoryBadge = "🐛 " + categoryBadge;
  else if (categoryBadge.includes("Feature")) categoryBadge = "✨ " + categoryBadge;
  else if (categoryBadge.includes("Spam")) categoryBadge = "🚫 " + categoryBadge;

  const risk = review.merge_risk || (review.security_risks && review.security_risks.length > 0 ? "High" : review.score < 80 ? "Low" : "Minimal");
  let riskBadge = risk;
  switch (risk) {
    case "Critical": riskBadge = "🔴 Critical"; break;
    case "High": riskBadge = "🔴 High"; break;
    case "Medium": riskBadge = "🟠 Medium"; break;
    case "Low": riskBadge = "🟡 Low"; break;
    case "Minimal": riskBadge = "🟢 Minimal"; break;
  }

  const verdict = review.maintainer_verdict || deriveMaintainerVerdict(review);
  const verdictBadgeText = verdictBadge(verdict);

  parts.push("| 代码健康评分 | 审查置信度 | 变更类型 | 合并风险 | 维护者裁决 |");
  parts.push("| :---: | :---: | :---: | :---: | :---: |");
  parts.push(`| \`${review.score} / 100\` (${scoreBadge}) | \`${conf} / 5\` 🎯 | ${categoryBadge} | ${riskBadge} | ${verdictBadgeText} |\n`);

  parts.push(`**代码健康评分**: \`${review.score} / 100\` (${scoreBadge})\n`);
  if (item?.author) {
    const botTag = isBotAuthor(item.author, item.author_is_bot) ? " [Bot]" : "";
    parts.push(`**PR 作者**: @${item.author}${botTag}\n`);
  }
  if (review.diff_truncated) {
    parts.push("> ⚠️ 本次 Diff 超过输入上限，报告仅覆盖前部变更。\n");
  }
  if (review.summary) {
    parts.push(`> **概要评估**: ${review.summary}\n`);
  }
  if (review.maintainer_action) {
    parts.push(`> ☕ **致维护者行动建议**: ${review.maintainer_action}\n`);
  }
  if (review.effort_estimate) {
    parts.push(`> ⏱️ **预估精力**: ${review.effort_estimate}\n`);
  }
  if (review.maintainer_tip) {
    parts.push(`> 💡 **决策提要**: ${review.maintainer_tip}\n`);
  }
  if (review.quick_command) {
    parts.push(`> 💻 **推荐执行指令**: \`${review.quick_command}\`\n`);
  }
  if (review.sensitive_assets && review.sensitive_assets.length > 0) {
    parts.push(`\n### 🚨 哨兵关键资产变动预警\n` + review.sensitive_assets.map((a) => `- ${a}`).join("\n"));
  }
  if (review.security_risks && review.security_risks.length > 0) {
    parts.push(`\n### 🛡️ 安全与凭证审计\n` + review.security_risks.map((r) => `- ⚠️ ${r}`).join("\n"));
  }
  if (review.breaking_risks && review.breaking_risks.length > 0) {
    parts.push(`\n### ⚠️ 破坏性与兼容性检查\n` + review.breaking_risks.map((b) => `- ⚠️ ${b}`).join("\n"));
  }
  if (review.missing_tests && review.missing_tests.length > 0) {
    parts.push(`\n### 🧪 测试覆盖与回归审计\n` + review.missing_tests.map((t) => `- ⚠️ ${t}`).join("\n"));
  }
  if (review.code_smells && review.code_smells.length > 0) {
    parts.push(`\n### 💡 代码气味与优化建议\n` + review.code_smells.map((s) => `- 💡 ${s}`).join("\n"));
  }
  if (review.suggestions && review.suggestions.length > 0) {
    parts.push(`\n### 🛠️ 建议采纳与重构示范\n` + review.suggestions.map((s, idx) => {
      let text = `**建议 ${idx + 1}: ${s.title}**`;
      if (s.file_path) text += ` (\`${s.file_path}\`)`;
      if (s.description) text += `\n${s.description}`;
      if (s.suggested_code) text += `\n\n${s.suggested_code.trim()}\n`;
      return text;
    }).join("\n\n"));
  }
  if (review.head_sha) {
    parts.push(`\n*Commit: ${review.head_sha}*`);
  }
  return parts.filter(Boolean).join("\n");
}

// 列表重渲染（切换忽略忙碌态、筛选、分页）不应牵连所有审查卡片：props 未变的卡片跳过渲染。
/**
 * 审查结论清单：安全风险 / 破坏性兼容风险 / 优化建议三段结构完全相同，收敛为单一组件。
 * key 带下标前缀：同一条目文本在结果里可能重复，仅用文本作 key 会撞键导致渲染错乱。
 */

export function deriveMaintainerVerdict(review: CodeReviewResult): string {
  if (review.review_status === "skipped") {
    return "";
  }
  if ((review.security_risks?.length ?? 0) > 0 || review.score < 60 || review.merge_risk === "Critical") {
    return "Block Risk";
  }
  if ((review.sensitive_assets?.length ?? 0) > 0) {
    return "Needs Manual Review";
  }
  if ((review.missing_tests?.length ?? 0) > 0 || review.score < 80) {
    return "Needs Tests";
  }
  return "Ready to Merge";
}

const VERDICT_BADGES: Record<string, string> = {
  "Ready to Merge": "🟢 Ready to Merge",
  "Needs Tests": "🟡 Needs Tests",
  "Needs Manual Review": "🟠 Needs Manual Review",
  "Block Risk": "🔴 Block Risk",
};

/** 裁决徽章文案；未知裁决原样回显，不吞掉服务端新增取值。 */
export function verdictBadge(verdict: string): string {
  return VERDICT_BADGES[verdict] ?? verdict;
}

const VERDICT_STYLE_DEFAULT = { background: "var(--success-bg)", color: "var(--success-fg)" };

const VERDICT_STYLES: Record<string, { background: string; color: string }> = {
  "Ready to Merge": VERDICT_STYLE_DEFAULT,
  "Needs Tests": { background: "var(--warning-bg)", color: "var(--warning-fg)" },
  "Needs Manual Review": { background: "var(--bg-panel-warm)", color: "var(--ink)" },
  "Block Risk": { background: "var(--danger-bg)", color: "var(--danger-fg)" },
};

/** 裁决徽章配色；未知裁决回退为成功色，与徽章文案的回显策略一致。 */
export function verdictStyle(verdict: string): { background: string; color: string } {
  return VERDICT_STYLES[verdict] ?? VERDICT_STYLE_DEFAULT;
}

/**
 * 维护者行动胶囊配色：按动作与裁决语义动态映射（危险红 / 警告橙 / 成功绿），避免盲目硬编码成功色误导维护者。
 */
export function maintainerActionStyle(action: string, verdict?: string): { background: string; color: string; border?: string } {
  const act = (action || "").toLowerCase();
  const verd = (verdict || "").toLowerCase();
  if (
    verd.includes("block") ||
    act.includes("阻断") ||
    act.includes("拒绝") ||
    act.includes("垃圾") ||
    act.includes("invalid") ||
    act.includes("关闭")
  ) {
    return {
      background: "var(--danger-bg)",
      color: "var(--danger-fg)",
      border: "1px solid var(--border-subtle)",
    };
  }
  if (
    act.includes("通过") ||
    act.includes("放心合入") ||
    verd === "ready to merge"
  ) {
    return {
      background: "var(--success-bg)",
      color: "var(--success-fg)",
      border: "1px solid var(--border-subtle)",
    };
  }
  if (
    verd.includes("review") ||
    verd.includes("tests") ||
    act.includes("复核") ||
    act.includes("自检") ||
    act.includes("补测") ||
    act.includes("修改") ||
    act.includes("待补充") ||
    act.includes("待定") ||
    act.includes("规划") ||
    act.includes("评估") ||
    act.includes("待办") ||
    act.includes("待修")
  ) {
    return {
      background: "var(--warning-bg)",
      color: "var(--warning-fg)",
      border: "1px solid var(--border-subtle)",
    };
  }
  return {
    background: "var(--success-bg)",
    color: "var(--success-fg)",
    border: "1px solid var(--border-subtle)",
  };
}
