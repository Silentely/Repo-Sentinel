import { useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import {
  executeTmaAction,
  fetchTmaEvent,
  fetchTmaEventDiff,
  fetchTmaEventLogs,
  isTmaConflictError,
  type TmaEventDetailData,
} from "../lib/tma-api";
import { bindTmaBackButton, getTmaStartParam, tmaHaptics } from "../lib/tma-sdk";
import "../tma.css";

type TabType = "logs" | "diff" | "checks";

export function TmaEventDetailPage() {
  const navigate = useNavigate();
  const routeParams = useParams({ strict: false }) as Record<string, string | undefined>;
  const id = routeParams.id || getTmaStartParam() || "";

  // 绑定 Telegram 原生 BackButton，组件卸载时清理监听并隐藏 (C2)
  useEffect(() => {
    return bindTmaBackButton(() => {
      navigate({ to: "/tma/dashboard" });
    });
  }, [navigate]);

  const [detail, setDetail] = useState<TmaEventDetailData | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [activeTab, setActiveTab] = useState<TabType>("logs");
  const [logsData, setLogsData] = useState<{
    logs: string;
    truncated: boolean;
    job_name?: string;
  } | null>(null);
  const [diffData, setDiffData] = useState<{ diff: string } | null>(null);
  const [tabLoading, setTabLoading] = useState(false);

  // Action states
  const [lockedActions, setLockedActions] = useState<Record<string, boolean>>({});
  const [runningAction, setRunningAction] = useState<string | null>(null);
  const [commentText, setCommentText] = useState("");
  const [feedback, setFeedback] = useState<{
    type: "success" | "warning" | "error";
    message: string;
  } | null>(null);

  // Fetch Event Details
  useEffect(() => {
    if (!id) {
      setError("未指定事件 ID");
      setLoading(false);
      return;
    }

    const abortCtrl = new AbortController();
    setLoading(true);
    setError(null);

    fetchTmaEvent(id, abortCtrl.signal)
      .then((data) => {
        setDetail(data);
        setLoading(false);
        // Smart default tab
        if (data.event.kind === "pull_request" && !data.workflow_run) {
          setActiveTab("diff");
        } else {
          setActiveTab("logs");
        }
      })
      .catch((err) => {
        if (abortCtrl.signal.aborted) return;
        setError(err instanceof Error ? err.message : "获取事件详情失败");
        setLoading(false);
      });

    return () => {
      abortCtrl.abort();
    };
  }, [id]);

  // Fetch Tab Content (Logs / Diff)
  useEffect(() => {
    if (!id || !detail) return;

    const abortCtrl = new AbortController();

    if (activeTab === "logs" && !logsData) {
      setTabLoading(true);
      fetchTmaEventLogs(id, abortCtrl.signal)
        .then((res) => {
          setLogsData(res);
          setTabLoading(false);
        })
        .catch(() => {
          if (!abortCtrl.signal.aborted) {
            setLogsData({ logs: "", truncated: false });
            setTabLoading(false);
          }
        });
    } else if (activeTab === "diff" && !diffData) {
      setTabLoading(true);
      fetchTmaEventDiff(id, abortCtrl.signal)
        .then((res) => {
          setDiffData(res);
          setTabLoading(false);
        })
        .catch(() => {
          if (!abortCtrl.signal.aborted) {
            setDiffData({ diff: "" });
            setTabLoading(false);
          }
        });
    }

    return () => {
      abortCtrl.abort();
    };
  }, [id, activeTab, detail, logsData, diffData]);

  // Handle Action Trigger
  const handleAction = async (action: string, payload?: { comment_body?: string }) => {
    if (!id || lockedActions[action] || runningAction) return;

    setRunningAction(action);
    setFeedback(null);

    const abortCtrl = new AbortController();
    try {
      const outcome = await executeTmaAction(
        {
          event_id: id,
          action,
          ...payload,
        },
        abortCtrl.signal,
      );

      tmaHaptics.notification("success");
      setFeedback({
        type: "success",
        message: outcome.message || "操作已成功处理",
      });
      if (action === "pr_comment") {
        setCommentText("");
      }
    } catch (err: unknown) {
      if (
        isTmaConflictError(err) ||
        (typeof err === "object" && err !== null && (err as { status?: number }).status === 409)
      ) {
        tmaHaptics.notification("warning");
        // Lock action button to prevent duplicate clicks (Assertion 7 & D1)
        setLockedActions((prev) => ({ ...prev, [action]: true }));
        setFeedback({
          type: "warning",
          message: "该动作已在后台处理中，请勿重复操作",
        });
      } else {
        tmaHaptics.notification("error");
        setFeedback({
          type: "error",
          message: err instanceof Error ? err.message : "操作执行失败，请稍后重试",
        });
      }
    } finally {
      setRunningAction(null);
    }
  };

  if (loading) {
    return (
      <div className="tma-center-state">
        <div className="tma-spinner" />
        <p>加载事件详情中…</p>
      </div>
    );
  }

  if (error || !detail) {
    return (
      <div className="tma-card tma-card--error">
        <p className="tma-alert tma-alert--error" style={{ justifyContent: "center", marginBottom: "1rem" }}>
          {error || "事件未找到"}
        </p>
        <Link to="/tma/dashboard" className="tma-btn tma-btn--primary">
          返回看板
        </Link>
      </div>
    );
  }

  const isWorkflow = Boolean(
    detail.workflow_run ||
      detail.event.workflow_run_id ||
      detail.event.kind === "workflow_run",
  );
  const isPR = Boolean(
    detail.work_item ||
      detail.event.subject_number ||
      detail.event.kind === "pull_request",
  );
  // Show all if not strictly determined
  const showWorkflowAction = isWorkflow || !isPR;
  const showPRAction = isPR || !isWorkflow;

  return (
    <div className="tma-stack">
      {/* Top Navigation */}
      <div className="tma-topbar">
        <Link to="/tma/dashboard" className="tma-link">
          <span aria-hidden="true">‹</span>
          <span>返回看板</span>
        </Link>
        <span className="tma-repo-label">{detail.repository.full_name}</span>
      </div>

      {/* Event Header Card */}
      <section className="tma-card">
        <div className="tma-item-row" style={{ marginBottom: "0.4rem" }}>
          <div className="tma-meta-line" style={{ marginBottom: 0 }}>
            <span
              className={`tma-pill ${
                detail.event.severity === "error"
                  ? "tma-pill--danger"
                  : detail.event.severity === "warning"
                    ? "tma-pill--warning"
                    : "tma-pill--info"
              }`}
            >
              {detail.event.severity}
            </span>
            <span className="tma-pill">{detail.event.kind}</span>
            <span className="tma-subtitle" style={{ marginTop: 0 }}>
              {detail.event.action}
            </span>
          </div>
          {detail.event.html_url && (
            <a href={detail.event.html_url} target="_blank" rel="noreferrer" className="tma-link">
              GitHub ↗
            </a>
          )}
        </div>

        <h1 className="tma-event-title">{detail.event.title}</h1>

        <div className="tma-event-footer">
          <span>触发者: {detail.event.actor}</span>
          <span>{new Date(detail.event.occurred_at).toLocaleTimeString()}</span>
        </div>
      </section>

      {/* Feedback Toast Banner */}
      {feedback && (
        <div className={`tma-alert tma-alert--${feedback.type}`}>
          <span>{feedback.message}</span>
          <button type="button" onClick={() => setFeedback(null)} className="tma-alert__close" aria-label="关闭提示">
            ×
          </button>
        </div>
      )}

      {/* Action Buttons Area */}
      <section className="tma-card tma-stack" style={{ gap: "0.65rem" }}>
        <div>
          <h2 className="tma-section-heading" style={{ marginBottom: 0, padding: 0 }}>
            快速处置操作
          </h2>
        </div>

        <div className="tma-actions-wrap">
          {showWorkflowAction && (
            <button
              type="button"
              disabled={runningAction === "workflow_rerun" || Boolean(lockedActions["workflow_rerun"])}
              onClick={() => handleAction("workflow_rerun")}
              className="tma-btn tma-btn--flex tma-btn--primary"
            >
              {runningAction === "workflow_rerun" ? "⏳ 处理中…" : "🔄 重新运行"}
            </button>
          )}

          {showPRAction && (
            <>
              <button
                type="button"
                disabled={runningAction === "pr_quick_approve" || Boolean(lockedActions["pr_quick_approve"])}
                onClick={() => handleAction("pr_quick_approve")}
                className="tma-btn tma-btn--flex tma-btn--success"
              >
                {runningAction === "pr_quick_approve" ? "⏳ 处理中…" : "✅ 提交批准审查"}
              </button>

              <button
                type="button"
                disabled={runningAction === "pr_snooze" || Boolean(lockedActions["pr_snooze"])}
                onClick={() => handleAction("pr_snooze")}
                className="tma-btn tma-btn--flex tma-btn--secondary"
              >
                {runningAction === "pr_snooze" ? "⏳ 处理中…" : "💤 稍后提醒 (2h)"}
              </button>
            </>
          )}
        </div>

        {/* PR Comment Area */}
        {showPRAction && (
          <div className="tma-comment-box">
            <input
              type="text"
              placeholder="输入评论内容…"
              value={commentText}
              onChange={(e) => setCommentText(e.target.value)}
              disabled={runningAction === "pr_comment" || Boolean(lockedActions["pr_comment"])}
              className="tma-input"
            />
            <button
              type="button"
              disabled={!commentText.trim() || runningAction === "pr_comment" || Boolean(lockedActions["pr_comment"])}
              onClick={() => handleAction("pr_comment", { comment_body: commentText })}
              className="tma-btn tma-btn--primary"
            >
              {runningAction === "pr_comment" ? "发送中…" : "发表评论"}
            </button>
          </div>
        )}
      </section>

      {/* Tabs View */}
      <section className="tma-card tma-tabs-card">
        <div className="tma-tablist" role="tablist">
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === "logs"}
            onClick={() => setActiveTab("logs")}
            className={`tma-tab${activeTab === "logs" ? " is-active" : ""}`}
          >
            CI 日志
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === "diff"}
            onClick={() => setActiveTab("diff")}
            className={`tma-tab${activeTab === "diff" ? " is-active" : ""}`}
          >
            文件改动 (Diff)
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === "checks"}
            onClick={() => setActiveTab("checks")}
            className={`tma-tab${activeTab === "checks" ? " is-active" : ""}`}
          >
            检查项
          </button>
        </div>

        <div className="tma-tab-body">
          {tabLoading ? (
            <div className="tma-center-state" style={{ padding: "2rem 1rem" }}>
              加载内容中…
            </div>
          ) : activeTab === "logs" ? (
            <div className="tma-stack" style={{ gap: "0.5rem" }}>
              <div className="tma-event-footer" style={{ marginTop: 0 }}>
                <span>{logsData?.job_name ? `失败步骤: ${logsData.job_name}` : "CI 执行输出"}</span>
                {logsData?.truncated && (
                  <span style={{ color: "var(--warning)", fontWeight: 500 }}>[日志已截断至尾部 200 行]</span>
                )}
              </div>
              {logsData?.logs ? (
                <pre className="tma-pre">{logsData.logs}</pre>
              ) : (
                <p className="tma-empty-box">暂无日志或该事件非 CI 运行</p>
              )}
            </div>
          ) : activeTab === "diff" ? (
            <div className="tma-stack" style={{ gap: "0.5rem" }}>
              {diffData?.diff ? (
                <pre className="tma-pre tma-pre--nowrap">
                  {diffData.diff.split("\n").map((line, idx) => {
                    let cls = "tma-diff-line";
                    if (line.startsWith("+")) cls += " tma-diff-line--add";
                    else if (line.startsWith("-")) cls += " tma-diff-line--del";
                    else if (line.startsWith("@")) cls += " tma-diff-line--hunk";
                    return (
                      <div key={idx} className={cls}>
                        {line || " "}
                      </div>
                    );
                  })}
                </pre>
              ) : (
                <p className="tma-empty-box">暂无文件改动或该事件非 Pull Request</p>
              )}
            </div>
          ) : (
            <div className="tma-stack" style={{ gap: "0.5rem", fontSize: "0.75rem" }}>
              <div className="tma-meta-grid">
                <div>仓库: {detail.repository.full_name}</div>
                <div>类型: {detail.event.kind}</div>
                <div>事件 ID: {detail.event.id}</div>
                <div>时间: {new Date(detail.event.occurred_at).toLocaleString()}</div>
              </div>

              {detail.workflow_run && (
                <div className="tma-subpanel">
                  <p className="tma-subpanel__title">工作流运行详情</p>
                  <p>名称: {detail.workflow_run.workflow_name}</p>
                  <p>分支: {detail.workflow_run.head_branch}</p>
                  <p>Commit: {detail.workflow_run.head_sha.slice(0, 7)}</p>
                  <p>
                    状态: {detail.workflow_run.status} (结论: {detail.workflow_run.conclusion || "unknown"})
                  </p>
                  <p>重试次数: 第 {detail.workflow_run.run_attempt} 次</p>
                </div>
              )}

              {detail.work_item && (
                <div className="tma-subpanel">
                  <p className="tma-subpanel__title">关联待办工单</p>
                  <p>
                    #{detail.work_item.number}: {detail.work_item.title}
                  </p>
                  <p>状态: {detail.work_item.state}</p>
                </div>
              )}
            </div>
          )}
        </div>
      </section>
    </div>
  );
}

export default TmaEventDetailPage;
