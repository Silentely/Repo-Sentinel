import { Link } from "@tanstack/react-router";
import { ArrowUpRight, RotateCcw, Square } from "lucide-react";

import { DetailDrawer, ErrorDetail, SemanticStatus, type DrawerNavigationProps } from "../../components/module";
import { RelativeTime } from "../../components/relative-time";
import type { TaskRunSummary } from "./api";
import {
  TASK_STATUS_MAP,
  canCancelTask,
  canRetryTask,
  formatDurationMs,
  hasTaskError,
  resolveDrilldownTarget,
  taskModuleLabel,
  taskTriggerLabel,
} from "./display";

export interface TaskDetailDrawerProps {
  task: TaskRunSummary | null;
  busyKey: string | null;
  navigation?: DrawerNavigationProps;
  onClose: () => void;
  onRequestCancel: (task: TaskRunSummary) => void;
  onRetry: (task: TaskRunSummary) => void;
}

export function TaskDetailDrawer({
  task,
  busyKey,
  navigation,
  onClose,
  onRequestCancel,
  onRetry,
}: TaskDetailDrawerProps) {
  if (!task) {
    return (
      <DetailDrawer open={false} ariaLabel="任务详情" title="任务详情" onClose={onClose}>
        {null}
      </DetailDrawer>
    );
  }

  const drilldown = resolveDrilldownTarget(task.drilldown);
  const showCancel = canCancelTask(task);
  const showRetry = canRetryTask(task);
  const showError = hasTaskError(task);
  const isBusy = busyKey !== null && busyKey === (task.run_id ?? task.module);

  return (
    <DetailDrawer
      open={Boolean(task)}
      ariaLabel={`${taskModuleLabel(task.module)} 任务详情`}
      eyebrow="任务运行详情"
      title={taskModuleLabel(task.module)}
      subtitle={task.run_id ? `运行 ID：${task.run_id}` : "模块聚合状态"}
      navigation={navigation}
      onClose={onClose}
      footer={
        <>
          {showCancel ? (
            <button
              type="button"
              className="quiet-button"
              disabled={isBusy}
              onClick={() => onRequestCancel(task)}
            >
              <Square size={14} aria-hidden="true" />
              <span>取消运行</span>
            </button>
          ) : null}
          {showRetry ? (
            <button
              type="button"
              className="quiet-button"
              disabled={isBusy}
              onClick={() => onRetry(task)}
            >
              <RotateCcw size={14} aria-hidden="true" />
              <span>重试失败项</span>
            </button>
          ) : null}
          <Link
            to={drilldown.to}
            search={drilldown.search}
            className="primary-button primary-button--inline"
            onClick={onClose}
          >
            <span>{drilldown.label}</span>
            <ArrowUpRight size={14} aria-hidden="true" />
          </Link>
        </>
      }
    >
      <div className="tasks-drawer-body">
        <div className="tasks-drawer-status">
          <SemanticStatus value={task.status} statusMap={TASK_STATUS_MAP} />
          <span className="tasks-drawer-trigger">{taskTriggerLabel(task.trigger)}</span>
        </div>

        <dl className="tasks-drawer-dl">
          <div className="tasks-drawer-dl__row">
            <dt>模块标识</dt>
            <dd className="tasks-mono">{task.module}</dd>
          </div>
          <div className="tasks-drawer-dl__row">
            <dt>运行 ID</dt>
            <dd className="tasks-mono">{task.run_id || "—"}</dd>
          </div>
          <div className="tasks-drawer-dl__row">
            <dt>开始时间</dt>
            <dd>{task.started_at ? <RelativeTime date={task.started_at} /> : "—"}</dd>
          </div>
          <div className="tasks-drawer-dl__row">
            <dt>结束时间</dt>
            <dd>{task.finished_at ? <RelativeTime date={task.finished_at} /> : "—"}</dd>
          </div>
          <div className="tasks-drawer-dl__row">
            <dt>执行耗时</dt>
            <dd>{formatDurationMs(task.duration_ms)}</dd>
          </div>
          <div className="tasks-drawer-dl__row">
            <dt>处理进度</dt>
            <dd className="tasks-mono">
              {task.processed} / {task.total}
            </dd>
          </div>
          <div className="tasks-drawer-dl__row">
            <dt>成功 / 失败</dt>
            <dd className="tasks-mono">
              {task.succeeded ?? 0} / {task.failed ?? 0}
            </dd>
          </div>
          <div className="tasks-drawer-dl__row">
            <dt>支持控制</dt>
            <dd>
              {task.capabilities.cancel || task.capabilities.retry
                ? "支持取消 / 重试（Fork Sync 后端原生支持）"
                : "仅只读观测"}
            </dd>
          </div>
        </dl>

        {showError ? (
          <section className="tasks-drawer-section">
            <h3 className="tasks-drawer-section__title">失败详情</h3>
            <ErrorDetail
              errorCode={task.error_code}
              message={task.error_message || `存在 ${task.failed ?? 0} 项失败，请下钻到模块页面排查。`}
            />
          </section>
        ) : null}
      </div>
    </DetailDrawer>
  );
}
