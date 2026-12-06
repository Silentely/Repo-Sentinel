import { queryOptions } from "@tanstack/react-query";

import { apiRequest } from "../../lib/api/client";
import { runAction } from "../fork-sync/api";

export type TaskModule =
  | "fork_sync"
  | "reconcile"
  | "external_poll"
  | "starred_poll"
  | "release_poll"
  | "notification_delivery";

export type TaskStatus =
  | "never_run"
  | "queued"
  | "running"
  | "succeeded"
  | "partial_failed"
  | "failed"
  | "cancelled"
  | "interrupted"
  | "skipped";

export interface TaskCapabilities {
  cancel: boolean;
  retry: boolean;
}

export interface TaskDrilldown {
  module: string;
  path: string;
  tab?: string;
  run_id?: string;
}

export interface TaskRunSummary {
  module: TaskModule | string;
  run_id?: string;
  status: TaskStatus | string;
  trigger?: string;
  started_at?: string;
  finished_at?: string;
  duration_ms?: number;
  total: number;
  processed: number;
  succeeded?: number;
  failed?: number;
  error_code?: string;
  error_message?: string;
  capabilities: TaskCapabilities;
  drilldown: TaskDrilldown;
}

export interface TaskOverview {
  total: number;
  running: number;
  failed: number;
  succeeded: number;
  never_run: number;
  latest_succeeded_at?: string;
}

export interface TaskListResponse {
  items: TaskRunSummary[];
  total: number;
  page: number;
  page_size: number;
  overview?: TaskOverview;
}

export interface TaskListParams {
  module?: string;
  status?: string;
  from?: string;
  to?: string;
  page?: number;
  pageSize?: number;
}

export const tasksQueryKey = ["tasks"] as const;

export function buildTasksQueryString(params: TaskListParams = {}): string {
  const sp = new URLSearchParams();
  if (params.module) sp.set("module", params.module);
  if (params.status) sp.set("status", params.status);
  if (params.from) sp.set("from", params.from);
  if (params.to) sp.set("to", params.to);
  if (params.page && params.page > 1) sp.set("page", String(params.page));
  if (params.pageSize) sp.set("page_size", String(params.pageSize));
  const qs = sp.toString();
  return qs ? `?${qs}` : "";
}

export function fetchTasks(params: TaskListParams = {}, signal?: AbortSignal) {
  return apiRequest<TaskListResponse>(`/api/v1/tasks${buildTasksQueryString(params)}`, { signal });
}

export function tasksListQueryOptions(params: TaskListParams = {}) {
  return queryOptions({
    queryKey: [
      ...tasksQueryKey,
      "list",
      params.module ?? "",
      params.status ?? "",
      params.from ?? "",
      params.to ?? "",
      params.page ?? 1,
      params.pageSize ?? 25,
    ],
    queryFn: ({ signal }) => fetchTasks(params, signal),
    refetchInterval: (query) => {
      const overview = query.state.data?.overview;
      return query.state.status === "error" ? false : overview?.running ? 5000 : 30000;
    },
  });
}

export function tasksOverviewQueryOptions() {
  return tasksListQueryOptions({ pageSize: 3 });
}

export async function cancelTaskRun(task: TaskRunSummary): Promise<void> {
  if (!task.capabilities.cancel || task.module !== "fork_sync" || !task.run_id) {
    throw new Error("当前任务不支持取消操作");
  }
  await runAction(task.run_id, "cancel");
}

export async function retryTaskRun(task: TaskRunSummary): Promise<void> {
  if (!task.capabilities.retry || task.module !== "fork_sync" || !task.run_id) {
    throw new Error("当前任务不支持重试操作");
  }
  await runAction(task.run_id, "retry");
}
