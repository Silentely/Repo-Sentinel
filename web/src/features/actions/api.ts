import { useInfiniteList } from "../monitor/components/list-primitives";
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

export function useWorkflowRunsList(repositoryId: string) {
  return useInfiniteList<WorkflowRun>({
    queryKey: ["workflow-runs", "actions-module", repositoryId],
    endpoint: "/api/v1/workflow-runs",
    perPage: 100,
    staleTime: 15_000,
    buildParams: (qs) => {
      qs.set("ignored", "all");
      if (repositoryId) qs.set("repository_id", repositoryId);
    },
  });
}
