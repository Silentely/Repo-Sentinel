import { queryOptions } from "@tanstack/react-query";

import { apiRequest } from "../../lib/api/client";
import {
  deleteStarredTracker,
  listStarredTrackers,
  saveStarredReleasesConfig,
  setStarredTrackerState,
  starredReleasesConfigQueryOptions,
  syncStarredReleases,
  type MonitorEvent,
  type Page,
  type StarredReleasesConfig,
  type StarredReleasesConfigInput,
  type StarredTrackerItem,
  type StarredTrackerList,
} from "../monitor/api";

export {
  deleteStarredTracker,
  listStarredTrackers,
  saveStarredReleasesConfig,
  setStarredTrackerState,
  starredReleasesConfigQueryOptions,
  syncStarredReleases,
  type MonitorEvent,
  type Page,
  type StarredReleasesConfig,
  type StarredReleasesConfigInput,
  type StarredTrackerItem,
  type StarredTrackerList,
};

export const starredReleaseEventsQueryOptions = (perPage = 100) =>
  queryOptions({
    queryKey: ["starred-releases-events", perPage] as const,
    queryFn: () =>
      apiRequest<Page<MonitorEvent>>(
        `/api/v1/events?kind=release&per_page=${perPage}`,
      ),
    staleTime: 15_000,
  });
