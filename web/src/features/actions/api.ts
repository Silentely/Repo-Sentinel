import { queryOptions } from "@tanstack/react-query";

import { apiRequest } from "../../lib/api/client";
import {
  type Installation,
  type Repository,
  actionsInsightsQueryOptions,
  installationsQueryOptions,
  repositoriesQueryOptions,
  setWorkflowRunIgnored,
} from "../monitor/api";
import { type WorkflowRun } from "../monitor/work-item-helpers";

export type { Installation, Repository, WorkflowRun };

export {
  actionsInsightsQueryOptions,
  installationsQueryOptions,
  repositoriesQueryOptions,
  setWorkflowRunIgnored,
};

export interface WorkflowRunListResponse {
  items: WorkflowRun[];
  total: number;
  page?: number;
  per_page?: number;
}

export interface ActionsQueryParams {
  repositoryId?: string;
}

export function workflowRunsListQueryOptions(params: ActionsQueryParams = {}) {
  return queryOptions({
    queryKey: ["workflow-runs", "actions-module", params.repositoryId ?? ""] as const,
    queryFn: ({ signal }) => {
      const qs = new URLSearchParams();
      qs.set("ignored", "all");
      qs.set("per_page", "100");
      qs.set("page", "1");
      if (params.repositoryId) qs.set("repository_id", params.repositoryId);
      return apiRequest<WorkflowRunListResponse>(`/api/v1/workflow-runs?${qs.toString()}`, {
        signal,
      });
    },
    staleTime: 15_000,
  });
}
