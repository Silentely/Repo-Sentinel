import { memo, useEffect, useRef, useState } from "react";
import { Bot, Check, ChevronDown, ChevronUp, Copy, ExternalLink, Rocket, RotateCw, Zap } from "lucide-react";
import {
  type CodeReviewResult,
  fetchWorkItemAIReview,
  triggerWorkItemAIReview,
} from "../api";
import { BotBadge } from "../list-shared";
import {
  type WorkItem,
  formatReviewMarkdown,
  getReviewSkipMessage,
  isBotAuthor,
  maintainerActionStyle,
  verdictStyle,
} from "../work-item-helpers";
import { ReviewRiskList } from "./list-primitives";

export const AIReviewCard = memo(function AIReviewCard({ workItemId, item }: { workItemId: string; item?: WorkItem }) {
  const [open, setOpen] = useState(false);
  const [loading, setLoading] = useState(false);
  const [triggering, setTriggering] = useState(false);
  const [copied, setCopied] = useState(false);
  const [copiedCmd, setCopiedCmd] = useState(false);
  const [review, setReview] = useState<CodeReviewResult | null | undefined>(undefined);
  const [error, setError] = useState<string | null>(null);
  // 审查轮询循环在组件卸载后立即停止：卸载不会取消进行中的 async 函数，
  // 无此守卫会按 2s 节奏拉取审查结果到 90s 上限，并对已卸载组件写状态。
  const mountedRef = useRef(true);
  // 复制成功提示的复位定时器：卸载或再次复制时清除，避免悬挂定时器在卸载后写状态。
  const copiedTimerRef = useRef<number | undefined>(undefined);
  const copiedCmdTimerRef = useRef<number | undefined>(undefined);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (copiedTimerRef.current !== undefined) window.clearTimeout(copiedTimerRef.current);
      if (copiedCmdTimerRef.current !== undefined) window.clearTimeout(copiedCmdTimerRef.current);
    };
  }, []);

  const toggle = async () => {
    if (!open && review === undefined) {
      setLoading(true);
      setError(null);
      try {
        const res = await fetchWorkItemAIReview(workItemId);
        setReview(res);
      } catch {
        setError("审查结果加载失败，请稍后重试。");
      } finally {
        setLoading(false);
      }
    }
    setOpen((prev) => !prev);
  };

  const handleTrigger = async (forceDeep: boolean | unknown = false) => {
    setTriggering(true);
    setError(null);
    try {
      const isForce = forceDeep === true;
      // 触发前快照既有报告：审查管线异步入队（同步执行会超过服务端写超时），
      // 轮询以「head_sha 一致且 reviewed_at 晚于快照」判定本次审查完成，
      // 时间戳均来自服务端，不受客户端时钟偏差影响。
      const prev = review !== undefined ? review : await fetchWorkItemAIReview(workItemId);
      const receipt = await triggerWorkItemAIReview(workItemId, isForce);
      const prevReviewedAt = prev?.reviewed_at ? Date.parse(prev.reviewed_at) : 0;
      const pollIntervalMs = 2000;
      const pollDeadlineMs = 90_000;
      for (let waited = 0; waited <= pollDeadlineMs; waited += pollIntervalMs) {
        await new Promise((resolve) => setTimeout(resolve, waited === 0 ? 1000 : pollIntervalMs));
        if (!mountedRef.current) return;
        const latest = await fetchWorkItemAIReview(workItemId);
        if (latest && latest.head_sha === receipt.head_sha && Date.parse(latest.reviewed_at) > prevReviewedAt) {
          setReview(latest);
          if (!open) setOpen(true);
          return;
        }
      }
      setError("审查仍在进行中，未在等待窗口内完成；请稍后收起再展开查看结果。");
    } catch (err) {
      setError(err instanceof Error ? err.message : "触发 AI 审查失败，请稍后重试。");
    } finally {
      setTriggering(false);
    }
  };

  const handleCopy = async () => {
    if (!review) return;
    try {
      await navigator.clipboard.writeText(formatReviewMarkdown(review, item));
      setCopied(true);
      if (copiedTimerRef.current !== undefined) window.clearTimeout(copiedTimerRef.current);
      copiedTimerRef.current = window.setTimeout(() => {
        copiedTimerRef.current = undefined;
        setCopied(false);
      }, 2000);
    } catch {
      // 剪贴板异常降级
    }
  };

  const hasSecurityRisks = Boolean(review?.security_risks && review.security_risks.length > 0);

  return (
    <div className="ai-review-wrapper" style={{ marginTop: "0.5rem" }}>
      <div style={{ display: "flex", alignItems: "center", gap: "0.5rem", flexWrap: "wrap" }}>
        <button
          type="button"
          className="quiet-button quiet-button--compact"
          onClick={toggle}
          aria-expanded={open}
          aria-label="AI 代码审查报告"
          style={{ fontSize: "0.8rem" }}
        >
          <Bot size={14} aria-hidden="true" />
          <span>AI 代码审查报告</span>
          {loading ? "…" : open ? <ChevronUp size={13} aria-hidden="true" /> : <ChevronDown size={13} aria-hidden="true" />}
        </button>
        {review && review.review_status !== "skipped" && (
          <span
            className={`ai-tag ${
              hasSecurityRisks || review.score < 60
                ? "ai-tag--danger"
                : review.score >= 80
                ? "ai-tag--success"
                : "ai-tag--warning"
            }`}
          >
            {hasSecurityRisks ? "⚠️ " : ""}
            {review.score} 分
          </span>
        )}
      </div>
      {open && (
        <div className="ai-panel">
          {loading ? (
            <span className="muted">正在加载 AI 审查结果…</span>
          ) : error ? (
            <div style={{ display: "flex", flexDirection: "column", gap: "0.5rem" }}>
              <span className="error-text">{error}</span>
              <button
                type="button"
                className="quiet-button quiet-button--compact"
                onClick={() => handleTrigger(false)}
                disabled={triggering}
                aria-label="🔄 重新审查"
                style={{ alignSelf: "flex-start" }}
              >
                <RotateCw size={13} className={triggering ? "spin-icon" : undefined} aria-hidden="true" />
                <span>{triggering ? "正在发起审查…" : "重新审查"}</span>
              </button>
            </div>
          ) : !review ? (
            <div style={{ display: "flex", flexDirection: "column", gap: "0.5rem" }}>
              <span className="muted">
                {isBotAuthor(item?.author, item?.author_is_bot)
                  ? "🤖 机器人提交的 PR 默认跳过自动审查，可按需手动触发。"
                  : "暂无 AI 审查报告（可能未开启自动审查或正等待触发）。"}
              </span>
              <button
                type="button"
                className="quiet-button quiet-button--compact quiet-button--primary-ghost"
                onClick={() => handleTrigger(false)}
                disabled={triggering}
                aria-label="🚀 立即发起 AI 审查"
                style={{ alignSelf: "flex-start" }}
              >
                <Rocket size={13} aria-hidden="true" />
                <span>{triggering ? "正在审查…" : "立即发起审查"}</span>
              </button>
            </div>
          ) : review.review_status === "skipped" ? (
            <div className="ai-review-content">
              <div
                style={{
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "space-between",
                  flexWrap: "wrap",
                  gap: "0.5rem",
                  marginBottom: "0.5rem",
                  borderBottom: "1px dashed var(--border-subtle)",
                  paddingBottom: "0.5rem",
                }}
              >
                <div style={{ display: "flex", alignItems: "center", gap: "0.6rem", flexWrap: "wrap" }}>
                  <span
                    className="label"
                    style={{ fontSize: "0.75rem", background: "var(--bg-muted)", color: "var(--text-secondary)" }}
                  >
                    ⏭️ {getReviewSkipMessage(review)}
                  </span>
                  {review.head_sha && (
                    <span className="muted" style={{ fontSize: "0.75rem", fontFamily: "monospace" }}>
                      Commit: {review.head_sha}
                    </span>
                  )}
                </div>
                <div style={{ display: "flex", alignItems: "center", gap: "0.4rem" }}>
                  <button
                    type="button"
                    className="quiet-button quiet-button--compact"
                    onClick={() => handleTrigger(true)}
                    disabled={triggering}
                    aria-label="⚡ 强制深度审查"
                    style={{ fontSize: "0.75rem" }}
                  >
                    <Zap size={13} aria-hidden="true" />
                    <span>{triggering ? "正在发起深度审查…" : "强制深度审查"}</span>
                  </button>
                </div>
              </div>
              <p style={{ margin: "0.25rem 0 0.5rem" }}>{getReviewSkipMessage(review)}</p>
              {review.summary && (
                <p style={{ margin: "0.25rem 0 0.5rem", color: "var(--text-secondary)" }}>
                  {review.summary}
                </p>
              )}
            </div>
          ) : (
            <div className="ai-review-content">
              <div
                style={{
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "space-between",
                  flexWrap: "wrap",
                  gap: "0.5rem",
                  marginBottom: "0.5rem",
                  borderBottom: "1px dashed var(--border-subtle)",
                  paddingBottom: "0.5rem",
                }}
              >
                <div style={{ display: "flex", alignItems: "center", gap: "0.6rem", flexWrap: "wrap" }}>
                  <strong>健康评分:</strong>
                  <span
                    style={{
                      fontWeight: 600,
                      color:
                        hasSecurityRisks || review.score < 60
                          ? "var(--danger-fg)"
                          : review.score >= 80
                          ? "var(--success-fg)"
                          : "var(--warning-fg)",
                    }}
                  >
                    {review.score} / 100
                  </span>
                  {review.confidence && (
                    <span
                      className="label"
                      style={{ fontSize: "0.75rem", background: "rgba(59, 130, 246, 0.1)", color: "#3b82f6" }}
                    >
                      🎯 置信度 {review.confidence}/5
                    </span>
                  )}
                  {review.category && (
                    <span
                      className="label"
                      style={{ fontSize: "0.75rem", background: "var(--bg-muted)", color: "var(--text-secondary)" }}
                    >
                      🏷️ {review.category}
                    </span>
                  )}
                  {review.merge_risk && (
                    <span
                      className="label"
                      style={{
                        fontSize: "0.75rem",
                        background:
                          review.merge_risk === "Critical" || review.merge_risk === "High"
                            ? "var(--danger-bg)"
                            : review.merge_risk === "Medium"
                            ? "var(--warning-bg)"
                            : "var(--success-bg)",
                        color:
                          review.merge_risk === "Critical" || review.merge_risk === "High"
                            ? "var(--danger-fg)"
                            : review.merge_risk === "Medium"
                            ? "var(--warning-fg)"
                            : "var(--success-fg)",
                        border: "1px solid var(--border-subtle)",
                      }}
                    >
                      合并风险: {review.merge_risk}
                    </span>
                  )}
                  {review.maintainer_verdict && (
                    <span
                      className="label"
                      style={{ fontSize: "0.75rem", ...verdictStyle(review.maintainer_verdict) }}
                    >
                      裁决: {review.maintainer_verdict}
                    </span>
                  )}
                  {review.maintainer_action && (
                    <span
                      className="label"
                      style={{ fontSize: "0.75rem", fontWeight: 700, ...maintainerActionStyle(review.maintainer_action, review.maintainer_verdict) }}
                    >
                      ☕ 行动: {review.maintainer_action}
                    </span>
                  )}
                  {review.effort_estimate && (
                    <span
                      className="label"
                      style={{ fontSize: "0.75rem", background: "var(--bg-muted)", color: "var(--text-secondary)" }}
                    >
                      ⏱️ {review.effort_estimate}
                    </span>
                  )}
                  {hasSecurityRisks && (
                    <span
                      className="label"
                      style={{ fontSize: "0.75rem", background: "var(--danger-bg)", color: "var(--danger-fg)" }}
                    >
                      存在安全风险
                    </span>
                  )}
                  {review.commented_on_pr && (
                    <span
                      className="label"
                      style={{ fontSize: "0.75rem", background: "rgba(16, 185, 129, 0.1)", color: "#10b981" }}
                    >
                      已回写 GitHub PR
                    </span>
                  )}
                  {item?.author && (
                    <span className="muted" style={{ fontSize: "0.75rem" }}>
                      作者: @{item.author}
                      {isBotAuthor(item.author, item.author_is_bot) && <BotBadge />}
                    </span>
                  )}
                  {item?.html_url && (
                    <a
                      href={item.html_url}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="quiet-button quiet-button--compact"
                      style={{ fontSize: "0.75rem", textDecoration: "none" }}
                    >
                      <ExternalLink size={13} aria-hidden="true" />
                      <span>打开 PR</span>
                    </a>
                  )}
                  {review.head_sha && (
                    <span className="muted" style={{ fontSize: "0.75rem", fontFamily: "monospace" }}>
                      Commit: {review.head_sha.slice(0, 7)}
                    </span>
                  )}
                </div>
                <div style={{ display: "flex", alignItems: "center", gap: "0.4rem" }}>
                  <button
                    type="button"
                    className="quiet-button quiet-button--compact"
                    onClick={handleCopy}
                    aria-label={copied ? "已复制" : "复制报告"}
                    style={{ fontSize: "0.75rem" }}
                  >
                    {copied ? <Check size={13} aria-hidden="true" /> : <Copy size={13} aria-hidden="true" />}
                    <span>{copied ? "已复制" : "复制报告"}</span>
                  </button>
                  <button
                    type="button"
                    className="quiet-button quiet-button--compact"
                    onClick={() => handleTrigger(false)}
                    disabled={triggering}
                    aria-label="🔄 重新审查"
                    style={{ fontSize: "0.75rem" }}
                  >
                    <RotateCw size={13} className={triggering ? "spin-icon" : undefined} aria-hidden="true" />
                    <span>{triggering ? "正在审查…" : "重新审查"}</span>
                  </button>
                </div>
              </div>
              <p style={{ margin: "0.25rem 0 0.5rem" }}>{review.summary}</p>
              {review.maintainer_tip && (
                <div style={{ margin: "0.35rem 0", padding: "0.4rem 0.6rem", background: "var(--bg-panel-warm-light)", borderLeft: "3px solid var(--warning)", borderRadius: "4px", fontSize: "0.82rem", color: "var(--text-primary)" }}>
                  💡 <strong>维护者速览:</strong> {review.maintainer_tip}
                </div>
              )}
              {review.quick_command && (
                <div style={{ margin: "0.35rem 0 0.5rem", padding: "0.35rem 0.6rem", background: "var(--bg-muted)", border: "1px dashed var(--border-subtle)", borderRadius: "6px", display: "flex", alignItems: "center", justifyContent: "space-between", gap: "0.5rem" }}>
                  <code style={{ fontSize: "0.8rem", color: "var(--text-primary)", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                    $ {review.quick_command}
                  </code>
                  <button
                    type="button"
                    className="quiet-button quiet-button--compact"
                    onClick={async () => {
                      try {
                        await navigator.clipboard.writeText(review.quick_command!);
                        setCopiedCmd(true);
                        if (copiedCmdTimerRef.current !== undefined) window.clearTimeout(copiedCmdTimerRef.current);
                        copiedCmdTimerRef.current = window.setTimeout(() => {
                          copiedCmdTimerRef.current = undefined;
                          setCopiedCmd(false);
                        }, 2000);
                      } catch {
                        // 剪贴板异常静默降级
                      }
                    }}
                    aria-label={copiedCmd ? "已复制 CLI" : "复制 CLI"}
                    style={{ fontSize: "0.75rem", whiteSpace: "nowrap" }}
                  >
                    {copiedCmd ? <Check size={13} aria-hidden="true" /> : <Copy size={13} aria-hidden="true" />}
                    <span>{copiedCmd ? "已复制" : "复制 CLI"}</span>
                  </button>
                </div>
              )}
              {review.diff_truncated && (
                <p className="field-hint">Diff 超过审查输入上限，本报告仅覆盖前部变更。</p>
              )}
              {review.sensitive_assets && review.sensitive_assets.length > 0 && (
                <ReviewRiskList label="🚨 哨兵关键资产变动预警:" tone="warning" items={review.sensitive_assets} />
              )}
              {review.security_risks && review.security_risks.length > 0 && (
                <ReviewRiskList label="🛡️ 安全风险:" tone="danger" items={review.security_risks} />
              )}
              {review.breaking_risks && review.breaking_risks.length > 0 && (
                <ReviewRiskList label="⚠️ 破坏性兼容风险:" tone="warning" items={review.breaking_risks} />
              )}
              {review.missing_tests && review.missing_tests.length > 0 && (
                <ReviewRiskList label="🧪 缺失测试用例与回归风险:" tone="warning" items={review.missing_tests} />
              )}
              {review.code_smells && review.code_smells.length > 0 && (
                <ReviewRiskList label="💡 优化建议:" tone="muted" items={review.code_smells} />
              )}
              {review.suggestions && review.suggestions.length > 0 && (
                <div style={{ marginTop: "0.75rem" }}>
                  <strong style={{ color: "var(--text-primary)" }}>🛠️ 建议采纳与重构示范:</strong>
                  <div style={{ display: "flex", flexDirection: "column", gap: "0.5rem", marginTop: "0.35rem" }}>
                    {review.suggestions.map((s, idx) => (
                      <div
                        key={`${idx}-${s.title}`}
                        style={{
                          padding: "0.65rem 0.85rem",
                          background: "var(--bg-panel-warm-light)",
                          border: "1.5px solid var(--border-subtle)",
                          borderRadius: "10px",
                          boxShadow: "1.5px 1.5px 0 var(--shadow-neo)",
                        }}
                      >
                        <div style={{ fontWeight: 600, fontSize: "0.85rem" }}>
                          建议 {idx + 1}: {s.title}
                          {s.file_path && <span className="muted" style={{ fontWeight: 400, marginLeft: "0.4rem" }}>({s.file_path})</span>}
                        </div>
                        {s.description && <div style={{ marginTop: "0.25rem", color: "var(--text-secondary)" }}>{s.description}</div>}
                        {s.suggested_code && (
                          <pre style={{ marginTop: "0.4rem", padding: "0.6rem", borderRadius: "8px", border: "1.5px solid var(--border-subtle)", background: "var(--bg-surface)", overflowX: "auto", fontSize: "0.8rem", whiteSpace: "pre-wrap" }}>
                            <code>{s.suggested_code}</code>
                          </pre>
                        )}
                      </div>
                    ))}
                  </div>
                </div>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
});
