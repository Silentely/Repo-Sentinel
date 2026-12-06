import { queryOptions } from "@tanstack/react-query";

import { apiRequest } from "../../lib/api/client";
import {
  type Installation,
  type IssueTriageResult,
  type Repository,
  batchSetWorkItemIgnored,
  deleteWorkItem,
  fetchWorkItemAITriage,
  installationsQueryOptions,
  repositoriesQueryOptions,
  setWorkItemIgnored,
  settingsQueryOptions,
  triggerWorkItemAITriage,
} from "../monitor/api";
import { type WorkItem } from "../monitor/work-item-helpers";

export type { Installation, IssueTriageResult, Repository, WorkItem };

export {
  batchSetWorkItemIgnored,
  deleteWorkItem,
  fetchWorkItemAITriage,
  installationsQueryOptions,
  repositoriesQueryOptions,
  setWorkItemIgnored,
  settingsQueryOptions,
  triggerWorkItemAITriage,
};

export interface WorkItemListResponse {
  items: WorkItem[];
  total: number;
  page?: number;
  per_page?: number;
}

export interface IssueQueryParams {
  repositoryId?: string;
  author?: string;
  isBot?: string;
  searchText?: string;
}

export function issuesListQueryOptions(params: IssueQueryParams) {
  return queryOptions({
    queryKey: [
      "work-items",
      "issues-module",
      params.repositoryId ?? "",
      params.author ?? "",
      params.isBot ?? "",
      params.searchText ?? "",
    ] as const,
    queryFn: ({ signal }) => {
      const qs = new URLSearchParams();
      qs.set("kind", "issue");
      qs.set("ignored", "all");
      qs.set("per_page", "100");
      qs.set("page", "1");
      if (params.repositoryId) qs.set("repository_id", params.repositoryId);
      if (params.author) qs.set("author", params.author);
      if (params.isBot) qs.set("is_bot", params.isBot);
      if (params.searchText?.trim()) qs.set("search", params.searchText.trim());
      return apiRequest<WorkItemListResponse>(`/api/v1/work-items?${qs.toString()}`, { signal });
    },
    staleTime: 15_000,
  });
}
