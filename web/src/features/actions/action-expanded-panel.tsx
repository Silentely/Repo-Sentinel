import { ExternalLink, PanelRightOpen } from "lucide-react";

import { SemanticStatus } from "../../components/module";
import { RelativeTime } from "../../components/relative-time";
import type { WorkflowRun } from "./api";
import {
  type ActionAccountInfo,
  formatDurationSeconds,
  resolveFailureAttribution,
  resolveRetryLabel,
  resolveRunDurationSeconds,
} from "./display";

export interface ActionExpandedPanelProps {
  run: WorkflowRun;
  account: ActionAccountInfo;
  onOpenDetail: (run: WorkflowRun) => void;
}

export function ActionExpandedPanel({
  run,
  account,
  onOpenDetail,
}: ActionExpandedPanelProps) {
  const duration = resolveRunDurationSeconds(run);
  const attribution = resolveFailureAttribution(run);

  return (
    <div className="actions-expanded">
      <div className="actions-expanded__grid">
        <div className="actions-expanded__item">
          <span className="actions-expanded__label">所属仓库 / 账户</span>
          <span className="actions-expanded__value">
            {run.repository_full_name || "未知仓库"} · {account.label} ({account.kindLabel})
          </span>
        </div>
        <div className="actions-expanded__item">
          <span className="actions-expanded__label">分支与触发事件</span>
          <span className="actions-expanded__value">
            <code>{run.head_branch || "—"}</code>
            {run.event ? ` · ${run.event}` : " · 未记录事件"}
          </span>
        </div>
        <div className="actions-expanded__item">
          <span className="actions-expanded__label">触发者与重试</span>
          <span className="actions-expanded__value">
            {run.actor ? `@${run.actor}` : "未记录"} · {resolveRetryLabel(run)}
          </span>
        </div>
        <div className="actions-expanded__item">
          <span className="actions-expanded__label">执行耗时与时间</span>
          <span className="actions-expanded__value">
            {formatDurationSeconds(duration)}
            {run.run_started_at ? (
              <>
                {" · 开始于 "}
                <RelativeTime date={run.run_started_at} />
              </>
            ) : (
              " · 无开始时间"
            )}
          </span>
        </div>
      </div>

      {attribution ? (
        <div className="actions-expanded__attribution">
          <SemanticStatus tone={attribution.tone} label={`失败归因：${attribution.label}`} />
          <span className="actions-expanded__attribution-desc">{attribution.description}</span>
          <span className="actions-expanded__retry-hint">
            {attribution.canRetry ? "建议：可在 GitHub 重试" : "建议：先修复配置或审批"}
          </span>
        </div>
      ) : null}

      <div className="actions-expanded__footer">
        <button
          type="button"
          className="btn-secondary btn-sm"
          onClick={() => onOpenDetail(run)}
        >
          <PanelRightOpen size={13} aria-hidden="true" />
          查看完整详情
        </button>
        {run.html_url ? (
          <a
            href={run.html_url}
            target="_blank"
            rel="noreferrer"
            className="btn-secondary btn-sm"
          >
            <ExternalLink size={13} aria-hidden="true" />
            在 GitHub 打开
          </a>
        ) : null}
      </div>
    </div>
  );
}
