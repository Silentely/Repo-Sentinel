import { memo, useEffect, useRef, useState } from "react";
import { Bot, Check, ChevronDown, ChevronUp, Copy, ExternalLink, Pencil, Rocket, RotateCw } from "lucide-react";
import {
  fetchWorkItemAITriage,
  type IssueTriageResult,
  triggerWorkItemAITriage,
} from "../api";
import { type WorkItem } from "../work-item-helpers";
import { ChatOpsActionBar } from "./chatops-action-bar";
import { ReviewRiskList } from "./list-primitives";

export const IssueTriageCard = memo(function IssueTriageCard({ workItemId, item }: { workItemId: string; item?: WorkItem }) {
  const [open, setOpen] = useState(false);
  const [loading, setLoading] = useState(false);
  const [triggering, setTriggering] = useState(false);
  const [copied, setCopied] = useState(false);
  const [triage, setTriage] = useState<IssueTriageResult | null | undefined>(undefined);
  const [error, setError] = useState<string | null>(null);
  const mountedRef = useRef(true);
  const copiedTimerRef = useRef<number | undefined>(undefined);
  const [draftReply, setDraftReply] = useState<string | null>(null);
  const [isEditingDraft, setIsEditingDraft] = useState(false);

  useEffect(() => {
    setDraftReply(null);
    setIsEditingDraft(false);
  }, [triage?.suggested_reply]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (copiedTimerRef.current !== undefined) window.clearTimeout(copiedTimerRef.current);
    };
  }, []);

  const toggle = async () => {
    if (!open && triage === undefined) {
      setLoading(true);
      setError(null);
      try {
        const res = await fetchWorkItemAITriage(workItemId);
        setTriage(res);
      } catch {
        setError("分诊数据加载失败，请稍后重试。");
      } finally {
        setLoading(false);
      }
    }
    setOpen((prev) => !prev);
  };

  const handleTrigger = async () => {
    setTriggering(true);
    setError(null);
    try {
      await triggerWorkItemAITriage(workItemId);
      for (let waited = 0; waited <= 90_000; waited += 2_000) {
        await new Promise((resolve) => setTimeout(resolve, waited === 0 ? 1_000 : 2_000));
        if (!mountedRef.current) return;
        const latest = await fetchWorkItemAITriage(workItemId);
        if (latest) {
          setTriage(latest);
          if (!open) setOpen(true);
          return;
        }
      }
      setError("分诊任务仍在进行中，请稍后重新展开查看结果。");
    } catch (err) {
      if (mountedRef.current) {
        setError(err instanceof Error ? err.message : "触发 AI 分诊失败，请稍后重试。");
      }
    } finally {
      if (mountedRef.current) {
        setTriggering(false);
      }
    }
  };

  const activeReplyText = draftReply ?? triage?.suggested_reply ?? "";

  const handleCopyReply = async () => {
    if (!activeReplyText) return;
    try {
      await navigator.clipboard.writeText(activeReplyText);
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

  const handleGoToReply = async () => {
    if (activeReplyText) {
      try {
        await navigator.clipboard.writeText(activeReplyText);
        setCopied(true);
        if (copiedTimerRef.current !== undefined) window.clearTimeout(copiedTimerRef.current);
        copiedTimerRef.current = window.setTimeout(() => {
          copiedTimerRef.current = undefined;
          setCopied(false);
        }, 2000);
      } catch {
        // 剪贴板异常降级
      }
    }
  };

  return (
    <div className="ai-triage-wrapper" style={{ marginTop: "0.5rem" }}>
      <div style={{ display: "flex", alignItems: "center", gap: "0.5rem", flexWrap: "wrap" }}>
        <button
          type="button"
          className="quiet-button quiet-button--compact"
          onClick={toggle}
          aria-expanded={open}
          aria-label="AI Issue 分诊与首响应"
        >
          <Bot size={14} aria-hidden="true" />
          <span>AI Issue 分诊与首响应</span>
          {loading ? "…" : open ? <ChevronUp size={13} aria-hidden="true" /> : <ChevronDown size={13} aria-hidden="true" />}
        </button>
        {triage && (
          <>
            <span
              className={`ai-tag ${
                triage.priority.includes("P0") || triage.priority.toLowerCase().includes("blocker")
                  ? "ai-tag--danger"
                  : triage.priority.includes("P1") || triage.priority.toLowerCase().includes("high")
                  ? "ai-tag--warning"
                  : "ai-tag--info"
              }`}
            >
              {triage.priority}
            </span>
            <span className="ai-tag">
              {triage.category}
            </span>
            {triage.maintainer_action && (
              <span className="ai-tag ai-tag--warning">
                ☕ 建议: {triage.maintainer_action}
              </span>
            )}
            {triage.suspected_module && (
              <span className="ai-tag">
                🧩 {triage.suspected_module}
              </span>
            )}
            {triage.is_self_issue && (
              <span className="ai-tag ai-tag--warning">
                👤 自建任务
              </span>
            )}
          </>
        )}
      </div>
      {open && (
        <div className="ai-panel">
          {loading && <p className="muted" style={{ margin: 0 }}>正在拉取 AI 分诊数据…</p>}
          {error && (
            <p style={{ margin: 0, color: "var(--danger-fg)" }}>{error}</p>
          )}
          {!loading && !error && triage === null && (
            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "0.5rem", flexWrap: "wrap" }}>
              <span className="muted">该 Issue 暂无 AI 智能分诊结果。</span>
              <button
                type="button"
                className="quiet-button quiet-button--compact"
                onClick={handleTrigger}
                disabled={triggering}
                aria-label="立即分诊"
                style={{ fontSize: "0.75rem" }}
              >
                <Rocket size={13} aria-hidden="true" />
                <span>{triggering ? "正在分诊…" : "立即分诊"}</span>
              </button>
            </div>
          )}
          {!loading && !error && triage && (
            <div>
              <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "0.5rem", flexWrap: "wrap" }}>
                <div style={{ display: "flex", alignItems: "center", gap: "0.5rem" }}>
                  <span className="muted" style={{ fontSize: "0.75rem" }}>
                    分诊时间: {new Date(triage.triaged_at).toLocaleString()}
                  </span>
                  <span className="muted" style={{ fontSize: "0.75rem" }}>
                    · 置信度: {triage.confidence}/5
                  </span>
                </div>
                <div style={{ display: "flex", alignItems: "center", gap: "0.4rem" }}>
                  <button
                    type="button"
                    className="quiet-button quiet-button--compact"
                    onClick={handleCopyReply}
                    aria-label={copied ? "✓ 已复制回复" : "📋 复制建议首响应"}
                    style={{ fontSize: "0.75rem" }}
                  >
                    {copied ? <Check size={13} aria-hidden="true" /> : <Copy size={13} aria-hidden="true" />}
                    <span>{copied ? "已复制" : "复制回复"}</span>
                  </button>
                  <button
                    type="button"
                    className="quiet-button quiet-button--compact"
                    onClick={handleTrigger}
                    disabled={triggering}
                    aria-label="重新分诊"
                    style={{ fontSize: "0.75rem" }}
                  >
                    <RotateCw size={13} className={triggering ? "spin-icon" : undefined} aria-hidden="true" />
                    <span>{triggering ? "正在分诊…" : "重新分诊"}</span>
                  </button>
                  {item?.html_url && (
                    <a
                      href={item.html_url}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="quiet-button quiet-button--compact"
                      onClick={handleGoToReply}
                      title="点击自动复制建议首响应草稿并跳转到 GitHub Issue"
                      style={{ fontSize: "0.75rem", textDecoration: "none", display: "inline-flex", alignItems: "center" }}
                    >
                      <ExternalLink size={13} aria-hidden="true" />
                      <span>前往回复</span>
                    </a>
                  )}
                </div>
              </div>

              <div style={{ marginTop: "0.4rem", color: "var(--text-primary)" }}>
                <strong>🎯 诉求摘要: </strong>
                <span>{triage.summary}</span>
              </div>

              {triage.maintainer_action && (
                <div style={{ marginTop: "0.35rem", padding: "0.35rem 0.6rem", background: "var(--bg-panel-warm-light)", borderLeft: "3px solid var(--success)", borderRadius: "4px", fontSize: "0.82rem", color: "var(--text-primary)" }}>
                  ☕ <strong>致维护者行动建议: </strong>
                  <span>{triage.maintainer_action}</span>
                </div>
              )}

              {triage.suspected_module && (
                <div style={{ marginTop: "0.35rem", fontSize: "0.82rem", color: "var(--text-secondary)" }}>
                  🧩 <strong>疑似涉及模块: </strong>
                  <span>{triage.suspected_module}</span>
                </div>
              )}

              {triage.labels && triage.labels.length > 0 && (
                <div style={{ marginTop: "0.4rem", display: "flex", alignItems: "center", gap: "0.35rem", flexWrap: "wrap" }}>
                  <strong style={{ fontSize: "0.8rem", color: "var(--text-primary)" }}>🏷️ 建议标签: </strong>
                  {triage.labels.map((lbl) => (
                    <span
                      key={lbl}
                      style={{
                        fontSize: "0.75rem",
                        padding: "0.1rem 0.5rem",
                        borderRadius: "9999px",
                        background: "var(--info-bg)",
                        color: "var(--info-fg)",
                        border: "1px solid var(--border-subtle)",
                        fontWeight: 600,
                      }}
                    >
                      {lbl}
                    </span>
                  ))}
                </div>
              )}

              {triage.missing_details && triage.missing_details.length > 0 && (
                <div style={{ marginTop: "0.4rem" }}>
                  <ReviewRiskList label="⚠️ 缺失排查要素 (待提问者补充):" tone="warning" items={triage.missing_details} />
                </div>
              )}

              {triage.suggested_reply && (
                <div style={{ marginTop: "0.6rem" }}>
                  <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", marginBottom: "0.25rem", gap: "0.5rem" }}>
                    <strong style={{ fontSize: "0.8rem", color: "var(--text-primary)" }}>
                      💬 建议维护者首响应草稿 (可一键复制直接回复):
                    </strong>
                    <button
                      type="button"
                      className="quiet-button quiet-button--compact"
                      onClick={() => {
                        if (!isEditingDraft && draftReply === null) {
                          setDraftReply(triage.suggested_reply);
                        }
                        setIsEditingDraft(!isEditingDraft);
                      }}
                      aria-label={isEditingDraft ? "✓ 完成编辑" : "✏️ 编辑草稿"}
                      style={{ fontSize: "0.72rem", padding: "0.1rem 0.4rem" }}
                    >
                      {isEditingDraft ? <Check size={13} aria-hidden="true" /> : <Pencil size={13} aria-hidden="true" />}
                      <span>{isEditingDraft ? "完成" : "编辑草稿"}</span>
                    </button>
                  </div>
                  {isEditingDraft ? (
                    <textarea
                      value={activeReplyText}
                      onChange={(e) => setDraftReply(e.target.value)}
                      rows={5}
                      aria-label="编辑建议首响应草稿"
                      style={{
                        width: "100%",
                        boxSizing: "border-box",
                        margin: 0,
                        padding: "0.5rem 0.65rem",
                        borderRadius: "4px",
                        background: "var(--bg-surface)",
                        border: "1px solid var(--border-subtle)",
                        fontSize: "0.8rem",
                        fontFamily: "inherit",
                        color: "var(--text-primary)",
                        resize: "vertical",
                      }}
                    />
                  ) : (
                    <pre
                      style={{
                        margin: 0,
                        padding: "0.5rem 0.65rem",
                        borderRadius: "4px",
                        background: "var(--bg-surface)",
                        border: "1px solid var(--border-subtle)",
                        overflowX: "auto",
                        fontSize: "0.8rem",
                        whiteSpace: "pre-wrap",
                        fontFamily: "inherit",
                        color: "var(--text-primary)",
                      }}
                    >
                      {activeReplyText}
                    </pre>
                  )}
                  {item?.repository_id && item?.number && (
                    <ChatOpsActionBar
                      repoId={item.repository_id}
                      issueNumber={item.number}
                      suggestedReply={activeReplyText}
                      isPR={item.kind === "pull_request"}
                    />
                  )}
                </div>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
});
