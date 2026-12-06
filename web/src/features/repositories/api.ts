import { apiRequest } from "../../lib/api/client";
import {
  type Installation,
  type Repository,
  type RepositorySettings,
  type SystemSettings,
  deleteRepository,
  installationsQueryOptions,
  reconcileRepository,
  repositoriesQueryOptions,
  settingsQueryOptions,
  updateRepositorySettings,
} from "../monitor/api";

export {
  type Installation,
  type Repository,
  type RepositorySettings,
  type SystemSettings,
  deleteRepository,
  installationsQueryOptions,
  reconcileRepository,
  repositoriesQueryOptions,
  settingsQueryOptions,
  updateRepositorySettings,
};

export interface InstallationCapabilityItem {
  module: string;
  enabled: boolean;
  auto_enabled: boolean;
  manual_read_enabled: boolean;
  write_enabled: boolean;
  source?: string;
  blocked_reason?: string;
}

export interface InstallationCapabilitiesResponse {
  installation_id: number;
  account_id: number;
  account_login: string;
  account_type: string;
  monitor_enabled: boolean;
  fork_sync_enabled: boolean;
  items: InstallationCapabilityItem[];
}

export function getInstallationCapabilities(
  installationID: number,
  signal?: AbortSignal,
): Promise<InstallationCapabilitiesResponse> {
  return apiRequest<InstallationCapabilitiesResponse>(
    `/api/v1/github/installations/${installationID}/capabilities`,
    { signal },
  );
}
