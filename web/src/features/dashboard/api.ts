import { queryOptions } from "@tanstack/react-query";

import { getOverview, forkQueryKey, type ForkOverview } from "../fork-sync/api";
import {
  DASHBOARD_FEED_LIMIT,
  dashboardQueryOptions,
  eventsQueryOptions,
  githubConfigQueryOptions,
  jevConfigQueryOptions,
  outboxQueryOptions,
  repositoriesQueryOptions,
  retryOutbox,
  settingsQueryOptions,
  starTrendQueryOptions,
  systemHealthQueryOptions,
  type DashboardStats,
  type JevConfigDTO,
  type SyncFreshnessSummary,
  type SystemHealthDiagnostics,
} from "../monitor/api";
import {
  tasksOverviewQueryOptions,
  tasksQueryKey,
  type TaskOverview,
  type TaskRunSummary,
} from "../tasks/api";

export const forkSyncOverviewQueryOptions = queryOptions<ForkOverview>({
  queryKey: [...forkQueryKey, "overview"],
  queryFn: ({ signal }) => getOverview(signal),
  staleTime: 15_000,
  retry: false,
});

export {
  DASHBOARD_FEED_LIMIT,
  dashboardQueryOptions,
  eventsQueryOptions,
  forkQueryKey,
  githubConfigQueryOptions,
  jevConfigQueryOptions,
  outboxQueryOptions,
  repositoriesQueryOptions,
  retryOutbox,
  settingsQueryOptions,
  starTrendQueryOptions,
  systemHealthQueryOptions,
  tasksOverviewQueryOptions,
  tasksQueryKey,
  type DashboardStats,
  type ForkOverview,
  type JevConfigDTO,
  type SyncFreshnessSummary,
  type SystemHealthDiagnostics,
  type TaskOverview,
  type TaskRunSummary,
};
