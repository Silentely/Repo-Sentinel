import { useInfiniteList } from "../monitor/components/list-primitives";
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

export function useSecurityAlertsList(repositoryId: string) {
  return useInfiniteList<SecurityAlert>({
    queryKey: ["security-alerts", "security-module", repositoryId],
    endpoint: "/api/v1/security-alerts",
    perPage: 100,
    staleTime: 15_000,
    buildParams: (qs) => {
      qs.set("ignored", "all");
      if (repositoryId) qs.set("repository_id", repositoryId);
    },
  });
}
