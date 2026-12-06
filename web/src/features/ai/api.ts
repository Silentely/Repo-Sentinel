import { queryOptions } from "@tanstack/react-query";

import { apiRequest } from "../../lib/api/client";
import type { WorkItem } from "../monitor/work-item-helpers";

export {
  aiConfigQueryOptions,
  fetchJevConfig,
  fetchWorkItemAIReview,
  jevConfigQueryOptions,
  saveAIConfig,
  testAIConnectivity,
  testJevConfig,
  triggerWorkItemAIReview,
  updateJevConfig,
  type AIConfig,
  type AIConfigInput,
  type AIConnectivityTestResult,
  type CodeReviewResult,
  type JevConfigDTO,
  type JevPlaneConfig,
  type JevStatusDTO,
  type JevTestResult,
  type ReviewSuggestion,
  type TriggerAIReviewReceipt,
  type UpdateJevConfigPayload,
} from "../monitor/api";

export interface PRWorkItemsResponse {
  items?: WorkItem[];
  total?: number;
  page?: number;
  per_page?: number;
}

export function recentPRWorkItemsQueryOptions(page = 1, perPage = 20) {
  return queryOptions({
    queryKey: ["ai", "review-history-prs", page, perPage] as const,
    queryFn: () => {
      const params = new URLSearchParams({
        kind: "pull_request",
        page: String(page),
        per_page: String(perPage),
      });
      return apiRequest<PRWorkItemsResponse>(`/api/v1/work-items?${params.toString()}`);
    },
  });
}

export function workItemAIReviewQueryOptions(workItemId: string) {
  return queryOptions({
    queryKey: ["work-item-ai-review", workItemId] as const,
    queryFn: async () => {
      const { fetchWorkItemAIReview } = await import("../monitor/api");
      return fetchWorkItemAIReview(workItemId);
    },
    retry: false,
  });
}
