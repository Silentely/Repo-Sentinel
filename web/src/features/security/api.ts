import { queryOptions } from "@tanstack/react-query";

import { apiRequest } from "../../lib/api/client";
import {
  type Installation,
  type Repository,
  installationsQueryOptions,
  repositoriesQueryOptions,
  setSecurityAlertIgnored,
} from "../monitor/api";
import { type SecurityAlert as BaseSecurityAlert } from "../monitor/work-item-helpers";

export type { Installation, Repository };
export { installationsQueryOptions, repositoriesQueryOptions, setSecurityAlertIgnored };

export interface SecurityAlert extends BaseSecurityAlert {
  dismissed_reason?: string;
  source_updated_at?: string;
  created_at?: string;
  updated_at?: string;
}

export interface SecurityAlertListResponse {
  items: SecurityAlert[];
  total: number;
  page?: number;
  per_page?: number;
}

export function securityAlertsListQueryOptions() {
  return queryOptions({
    queryKey: ["security-alerts", "security-module"] as const,
    queryFn: ({ signal }) => {
      const qs = new URLSearchParams();
      qs.set("ignored", "all");
      qs.set("per_page", "100");
      qs.set("page", "1");
      return apiRequest<SecurityAlertListResponse>(`/api/v1/security-alerts?${qs.toString()}`, { signal });
    },
    staleTime: 15_000,
  });
}
