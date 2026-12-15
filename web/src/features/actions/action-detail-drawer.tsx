import { Archive, ArchiveRestore, ExternalLink } from "lucide-react";

import { DetailDrawer, SemanticStatus, type DrawerNavigationProps } from "../../components/module";
import { RelativeTime } from "../../components/relative-time";
import type { WorkflowRun } from "./api";
import {
  ACTION_STATUS_MAP,
  type ActionAccountInfo,
  formatDurationSeconds,
  resolveActionSemanticStatus,
  resolveFailureAttribution,
  resolveRetryLabel,
  resolveRunDurationSeconds,
} from "./display";

export interface ActionDetailDrawerProps {
  run: WorkflowRun | null;
  account: ActionAccountInfo | null;
  busyIgnore: boolean;
  navigation?: DrawerNavigationProps;
  onClose: () => void;
  onToggleIgnore: (run: WorkflowRun) => void;
}

export function ActionDetailDrawer({
  run,
  account,
  busyIgnore,
  navigation,
  onClose,
  onToggleIgnore,
}: ActionDetailDrawerProps) {
  if (!run) return null;

  const statusKey = resolveActionSemanticStatus(run);
  const statusSpec = ACTION_STATUS_MAP[statusKey];
  const duration = resolveRunDurationSeconds(run);
  const attribution = resolveFailureAttribution(run);
  const workflowName = (run.workflow_name || "").trim() || "未命名工作流";

  return (
    <DetailDrawer
      open
      ariaLabel={`${workflowName} #${run.run_number ?? 0} 详情`}
      eyebrow="Actions 运行详情"
      title={`${workflowName} #${run.run_number ?? 0}`}
      subtitle={run.repository_full_name || "未知仓库"}
      bodyKey={run.id}
      navigation={navigation}
      onClose={onClose}
      footer={
        <>
          <button
            type="button"
            className="secondary-button"
            disabled={busyIgnore}
            onClick={() => onToggleIgnore(run)}
          >
            {run.ignored ? (
              <>
                <ArchiveRestore size={14} aria-hidden="true" />
                恢复显示
              </>
            ) : (
              <>
                <Archive size={14} aria-hidden="true" />
                忽略此运行
              </>
            )}
          </button>
          {run.html_url ? (
            <a
              href={run.html_url}
              target="_blank"
              rel="noreferrer"
              className="primary-button"
            >
              <ExternalLink size={14} aria-hidden="true" />
              前往 GitHub 查看日志
            </a>
          ) : null}
        </>
      }
    >
      <div className="actions-drawer__section">
        <h4 className="actions-drawer__section-title">运行概览</h4>
        <dl className="actions-drawer__meta">
          <div className="actions-drawer__row">
            <dt>当前状态</dt>
            <dd>
              <SemanticStatus tone={statusSpec.tone} label={statusSpec.label} />
              {run.conclusion && run.conclusion !== statusKey ? (
                <span className="actions-drawer__sub"> ({run.conclusion})</span>
              ) : null}
            </dd>
          </div>
          <div className="actions-drawer__row">
            <dt>所属账户</dt>
            <dd>
              {account ? `${account.label} (${account.kindLabel})` : "未知账户"}
            </dd>
          </div>
          <div className="actions-drawer__row">
            <dt>分支</dt>
            <dd>
              <code>{run.head_branch || "—"}</code>
            </dd>
          </div>
          <div className="actions-drawer__row">
            <dt>触发事件</dt>
            <dd>{run.event || "未记录"}</dd>
          </div>
          <div className="actions-drawer__row">
            <dt>触发者</dt>
            <dd>{run.actor ? `@${run.actor}` : "未记录"}</dd>
          </div>
          <div className="actions-drawer__row">
            <dt>重试记录</dt>
            <dd>{resolveRetryLabel(run)}</dd>
          </div>
          <div className="actions-drawer__row">
            <dt>执行耗时</dt>
            <dd>{formatDurationSeconds(duration)}</dd>
          </div>
          <div className="actions-drawer__row">
            <dt>开始时间</dt>
            <dd>
              {run.run_started_at ? (
                <RelativeTime date={run.run_started_at} />
              ) : (
                "无数据"
              )}
            </dd>
          </div>
          <div className="actions-drawer__row">
            <dt>完成时间</dt>
            <dd>
              {run.run_completed_at ? (
                <RelativeTime date={run.run_completed_at} />
              ) : (
                "未完成 / 无数据"
              )}
            </dd>
          </div>
        </dl>
      </div>

      <div className="actions-drawer__section">
        <h4 className="actions-drawer__section-title">失败归因</h4>
        {attribution ? (
          <div className="actions-drawer__attribution-card">
            <div className="actions-drawer__attribution-head">
              <SemanticStatus tone={attribution.tone} label={attribution.label} />
              <span className="actions-drawer__sub">
                {attribution.canRetry ? "支持在 GitHub 重试" : "需人工介入处理"}
              </span>
            </div>
            <p className="actions-drawer__attribution-body">{attribution.description}</p>
          </div>
        ) : (
          <p className="actions-drawer__empty">
            {statusKey === "success"
              ? "本次运行已成功完成，无失败归因。"
              : "暂无失败归因数据。"}
          </p>
        )}
      </div>
    </DetailDrawer>
  );
}
