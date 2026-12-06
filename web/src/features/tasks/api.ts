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
  | "interrupted";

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

export interface TaskListResponse {
  items: TaskRunSummary[];
  total: number;
  page: number;
  page_size: number;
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
      const items = query.state.data?.items ?? [];
      const hasActive = items.some((item) => item.status === "running" || item.status === "queued");
      return hasActive ? 5000 : false;
    },
  });
}

export function tasksOverviewQueryOptions(params: Omit<TaskListParams, "status" | "page" | "pageSize"> = {}) {
  return queryOptions({
    queryKey: [...tasksQueryKey, "overview", params.module ?? "", params.from ?? "", params.to ?? ""],
    queryFn: ({ signal }) => fetchTasks({ ...params, page: 1, pageSize: 100 }, signal),
    refetchInterval: (query) => {
      const items = query.state.data?.items ?? [];
      const hasActive = items.some((item) => item.status === "running" || item.status === "queued");
      return hasActive ? 5000 : false;
    },
  });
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
