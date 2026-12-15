import { CheckCircle2, Play, Sparkles, XCircle } from "lucide-react";
import { Fragment, useState, type ReactNode } from "react";
import { useMutation } from "@tanstack/react-query";

import { DetailDrawer, ErrorAlert, SemanticStatus } from "../../../components/module";
import { toApiError } from "../../../lib/api/errors";
import { dryRunRules, type DryRunParams } from "../api";

const PRESET_PAYLOADS: Record<string, { action: string; repo: string; branch: string; payload: string }> = {
  pull_request: {
    action: "opened",
    repo: "octocat/Hello-World",
    branch: "main",
    payload: JSON.stringify(
      {
        action: "opened",
        repository: { full_name: "octocat/Hello-World", html_url: "https://github.com/octocat/Hello-World" },
        pull_request: {
          number: 101,
          title: "feat: add super fast notification simulator",
          html_url: "https://github.com/octocat/Hello-World/pull/101",
          user: { login: "octocat" },
          head: { ref: "feature/sim" },
          base: { ref: "main" },
        },
        sender: { login: "octocat" },
      },
      null,
      2,
    ),
  },
  issues: {
    action: "opened",
    repo: "octocat/Hello-World",
    branch: "",
    payload: JSON.stringify(
      {
        action: "opened",
        repository: { full_name: "octocat/Hello-World", html_url: "https://github.com/octocat/Hello-World" },
        issue: {
          number: 42,
          title: "Bug: intermittent webhook timeout on large payload",
          body: "Steps to reproduce: push a commit with 50 files...",
          html_url: "https://github.com/octocat/Hello-World/issues/42",
          user: { login: "monalisa" },
        },
        sender: { login: "monalisa" },
      },
      null,
      2,
    ),
  },
  workflow_run: {
    action: "completed",
    repo: "octocat/Hello-World",
    branch: "main",
    payload: JSON.stringify(
      {
        action: "completed",
        repository: { full_name: "octocat/Hello-World", html_url: "https://github.com/octocat/Hello-World" },
        workflow_run: {
          id: 987654321,
          name: "CI / Production Build",
          head_branch: "main",
          conclusion: "failure",
          html_url: "https://github.com/octocat/Hello-World/actions/runs/987654321",
        },
        sender: { login: "github-actions[bot]", type: "Bot" },
      },
      null,
      2,
    ),
  },
};

function safePreviewHref(raw: string | null): string | null {
  if (!raw) return null;
  try {
    const u = new URL(raw.trim());
    if (u.protocol === "https:" || u.protocol === "http:") {
      return u.toString();
    }
    return null;
  } catch {
    return null;
  }
}

/**
 * 安全富文本渲染器：将后端通知 HTML 预览解析为白名单 React 节点，
 * 避免使用 dangerouslySetInnerHTML 触发 XSS 风险。
 */
export function renderSafePreviewHtml(html: string): ReactNode {
  if (!html) return null;
  if (typeof DOMParser === "undefined") {
    return html;
  }

  const doc = new DOMParser().parseFromString(html, "text/html");
  let keySeq = 0;

  function convertNode(node: ChildNode): ReactNode {
    if (node.nodeType === Node.TEXT_NODE) {
      return node.textContent;
    }
    if (node.nodeType !== Node.ELEMENT_NODE) {
      return null;
    }

    const el = node as Element;
    const tag = el.tagName.toLowerCase();
    const children = Array.from(el.childNodes).map((child) => (
      <Fragment key={keySeq++}>{convertNode(child)}</Fragment>
    ));

    switch (tag) {
      case "b":
      case "strong":
        return <strong>{children}</strong>;
      case "i":
      case "em":
        return <em>{children}</em>;
      case "code":
        return <code>{children}</code>;
      case "pre":
        return <pre>{children}</pre>;
      case "br":
        return <br />;
      case "a": {
        const href = safePreviewHref(el.getAttribute("href"));
        if (!href) return <>{children}</>;
        return (
          <a href={href} target="_blank" rel="noopener noreferrer">
            {children}
          </a>
        );
      }
      case "script":
      case "style":
      case "iframe":
      case "object":
      case "embed":
        return null;
      default:
        return <>{children}</>;
    }
  }

  return Array.from(doc.body.childNodes).map((child) => (
    <Fragment key={keySeq++}>{convertNode(child)}</Fragment>
  ));
}

export function NotificationSimulatorDrawer({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  const [eventType, setEventType] = useState("pull_request");
  const defaultPreset = PRESET_PAYLOADS.pull_request!;
  const [action, setAction] = useState(defaultPreset.action);
  const [repo, setRepo] = useState(defaultPreset.repo);
  const [branch, setBranch] = useState(defaultPreset.branch);
  const [payloadRaw, setPayloadRaw] = useState(defaultPreset.payload);

  const dryRunMutation = useMutation({
    mutationFn: (params: DryRunParams) => dryRunRules(params),
  });

  const handleApplyPreset = (type: string) => {
    setEventType(type);
    const preset = PRESET_PAYLOADS[type];
    if (preset) {
      setAction(preset.action);
      setRepo(preset.repo);
      setBranch(preset.branch);
      setPayloadRaw(preset.payload);
    }
  };

  const handleRun = () => {
    dryRunMutation.mutate({
      event_type: eventType,
      action,
      repository: repo,
      branch,
      payload_raw: payloadRaw,
    });
  };

  const previewHref = safePreviewHref(dryRunMutation.data?.html_url ?? null);

  return (
    <DetailDrawer
      open={open}
      size="lg"
      ariaLabel="通知效果模拟器"
      eyebrow="NOTIFICATION SANDBOX"
      title="通知效果多渠道模拟器"
      subtitle="纯内存沙盒评估，不产生真实发送与数据库记录"
      closeLabel="关闭面板"
      onClose={onClose}
      footer={
        <>
          <button type="button" className="quiet-button" onClick={onClose}>
            关闭
          </button>
          <button
            type="button"
            className="primary-button primary-button--inline"
            disabled={dryRunMutation.isPending}
            onClick={handleRun}
          >
            <Play size={14} aria-hidden="true" />
            <span>{dryRunMutation.isPending ? "正在评估…" : "运行模拟评估 (Dry-Run)"}</span>
          </button>
        </>
      }
    >
      <div className="notif-sim-form">
        <div className="notif-sim-presets">
          <span className="notif-sim-presets__label">
            <Sparkles size={13} aria-hidden="true" /> 预设模板：
          </span>
          {Object.keys(PRESET_PAYLOADS).map((k) => (
            <button
              key={k}
              type="button"
              className={`quiet-button quiet-button--compact${eventType === k ? " active" : ""}`}
              onClick={() => handleApplyPreset(k)}
            >
              {k}
            </button>
          ))}
        </div>

        <div className="notif-sim-grid">
          <label className="field--plain">
            <span>事件类型 (Event Type)</span>
            <input
              className="rs-mono"
              value={eventType}
              onChange={(e) => setEventType(e.target.value)}
              placeholder="pull_request / issues / workflow_run"
            />
          </label>
          <label className="field--plain">
            <span>动作 (Action)</span>
            <input
              className="rs-mono"
              value={action}
              onChange={(e) => setAction(e.target.value)}
              placeholder="opened / closed / completed"
            />
          </label>
          <label className="field--plain">
            <span>目标仓库 (Repository)</span>
            <input
              className="rs-mono"
              value={repo}
              onChange={(e) => setRepo(e.target.value)}
              placeholder="org/repo"
            />
          </label>
          <label className="field--plain">
            <span>分支 (Branch, 可选)</span>
            <input
              className="rs-mono"
              value={branch}
              onChange={(e) => setBranch(e.target.value)}
              placeholder="main / develop"
            />
          </label>
        </div>

        <div className="notif-sim-payload">
          <div className="notif-sim-payload__head">
            <label htmlFor="notif-sim-payload-textarea">Webhook 载荷 JSON (Payload)</label>
            <span className="rs-muted">将直接用于字段映射与提取</span>
          </div>
          <textarea
            id="notif-sim-payload-textarea"
            className="notif-sim-textarea rs-mono"
            value={payloadRaw}
            onChange={(e) => setPayloadRaw(e.target.value)}
            placeholder="{ ... }"
          />
        </div>

        {dryRunMutation.isError ? (
          <ErrorAlert
            title="评估失败"
            message={
              dryRunMutation.error instanceof Error
                ? dryRunMutation.error.message
                : toApiError(dryRunMutation.error).message
            }
          />
        ) : null}

        {dryRunMutation.data ? (
          <div className="notif-sim-results" data-testid="simulator-results">
            <section className="notif-drawer-section">
              <h3 className="notif-sim-section-title">消息卡片效果预览 (Rendered Preview)</h3>
              <div className="notif-sim-preview-card">
                <div className="notif-sim-preview-card__title">{dryRunMutation.data.title}</div>
                <div className="notif-sim-preview-card__body">
                  {renderSafePreviewHtml(dryRunMutation.data.body_text)}
                </div>
                {previewHref ? (
                  <div className="notif-sim-preview-card__link">
                    <a href={previewHref} target="_blank" rel="noopener noreferrer">
                      {previewHref}
                    </a>
                  </div>
                ) : null}
              </div>
            </section>

            <section className="notif-drawer-section">
              <h3 className="notif-sim-section-title">渠道路由与命中状态 (Channel Evaluation Matrix)</h3>
              {dryRunMutation.data.channel_results.length === 0 ? (
                <p className="rs-muted">系统中未配置任何通知渠道。</p>
              ) : (
                <div className="notif-sim-channels">
                  {dryRunMutation.data.channel_results.map((ch) => (
                    <div key={ch.channel_id} className="notif-sim-channel-row">
                      <div className="notif-sim-channel-row__meta">
                        <strong>{ch.name || ch.channel_type}</strong>
                        <SemanticStatus label={ch.channel_type.toUpperCase()} tone="neutral" />
                      </div>
                      <div>
                        {ch.matched ? (
                          <span className="notif-sim-match is-hit">
                            <CheckCircle2 size={14} aria-hidden="true" /> 命中投递
                          </span>
                        ) : (
                          <span className="notif-sim-match is-skip">
                            <XCircle size={14} aria-hidden="true" /> 过滤 ({ch.reason || "未命中"})
                          </span>
                        )}
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </section>

            {dryRunMutation.data.matched_rules.length > 0 ? (
              <section className="notif-drawer-section">
                <h3 className="notif-sim-section-title">规则命中明细 (Matched Rules)</h3>
                <div className="notif-sim-rules">
                  {dryRunMutation.data.matched_rules.map((rule) => (
                    <code key={rule} className="notif-sim-rule-chip">
                      {rule}
                    </code>
                  ))}
                </div>
              </section>
            ) : null}
          </div>
        ) : null}
      </div>
    </DetailDrawer>
  );
}
