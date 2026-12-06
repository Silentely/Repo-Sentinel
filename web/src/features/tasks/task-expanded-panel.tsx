import { Link } from "@tanstack/react-router";
import { ArrowUpRight, PanelRightOpen } from "lucide-react";

import { ErrorDetail } from "../../components/module";
import { RelativeTime } from "../../components/relative-time";
import type { TaskRunSummary } from "./api";
import {
  formatDurationMs,
  hasTaskError,
  resolveDrilldownTarget,
  taskModuleLabel,
  taskTriggerLabel,
} from "./display";

export interface TaskExpandedPanelProps {
  task: TaskRunSummary;
  onOpenDetail: () => void;
}

export function TaskExpandedPanel({ task, onOpenDetail }: TaskExpandedPanelProps) {
  const drilldown = resolveDrilldownTarget(task.drilldown);
  const showError = hasTaskError(task);

  return (
    <div className="tasks-expanded">
      <div className="tasks-expanded__grid">
        <div className="tasks-expanded__item">
          <span className="tasks-expanded__label">模块</span>
          <span className="tasks-expanded__value">{taskModuleLabel(task.module)}</span>
        </div>
        <div className="tasks-expanded__item">
          <span className="tasks-expanded__label">运行 ID</span>
          <span className="tasks-expanded__value tasks-mono">{task.run_id || "—"}</span>
        </div>
        <div className="tasks-expanded__item">
          <span className="tasks-expanded__label">触发方式</span>
          <span className="tasks-expanded__value">{taskTriggerLabel(task.trigger)}</span>
        </div>
        <div className="tasks-expanded__item">
          <span className="tasks-expanded__label">执行耗时</span>
          <span className="tasks-expanded__value">{formatDurationMs(task.duration_ms)}</span>
        </div>
        <div className="tasks-expanded__item">
          <span className="tasks-expanded__label">开始时间</span>
          <span className="tasks-expanded__value">
            {task.started_at ? <RelativeTime date={task.started_at} /> : "—"}
          </span>
        </div>
        <div className="tasks-expanded__item">
          <span className="tasks-expanded__label">结束时间</span>
          <span className="tasks-expanded__value">
            {task.finished_at ? <RelativeTime date={task.finished_at} /> : "—"}
          </span>
        </div>
        <div className="tasks-expanded__item">
          <span className="tasks-expanded__label">处理计数</span>
          <span className="tasks-expanded__value tasks-mono">
            {task.processed} / {task.total}
            {typeof task.succeeded === "number" || typeof task.failed === "number"
              ? `（成功 ${task.succeeded ?? 0}，失败 ${task.failed ?? 0}）`
              : ""}
          </span>
        </div>
        <div className="tasks-expanded__item">
          <span className="tasks-expanded__label">支持控制</span>
          <span className="tasks-expanded__value">
            {task.capabilities.cancel || task.capabilities.retry ? "取消 / 重试" : "仅只读观测"}
          </span>
        </div>
      </div>

      {showError ? (
        <ErrorDetail
          errorCode={task.error_code}
          message={task.error_message || `存在 ${task.failed ?? 0} 项失败，请进入对应模块查看明细。`}
        />
      ) : null}

      <div className="tasks-expanded__actions">
        <button type="button" className="rs-btn" onClick={onOpenDetail}>
          <PanelRightOpen size={14} aria-hidden="true" />
          <span>查看详情抽屉</span>
        </button>
        <Link to={drilldown.to} search={drilldown.search} className="rs-btn">
          <span>{drilldown.label}</span>
          <ArrowUpRight size={14} aria-hidden="true" />
        </Link>
      </div>
    </div>
  );
}
