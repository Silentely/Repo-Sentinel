import { queryOptions } from "@tanstack/react-query";
import { apiRequest } from "../../lib/api/client";
import {
  type GitHubRuntimeConfig,
  type GitHubRuntimeConfigInput,
  type Installation,
  type InstallationCapabilitiesResponse,
  type InstallationCapabilityItem,
  type SyncInstallationReposResult,
  type VersionInfo,
  addExternalRepository,
  exchangeGitHubManifest,
  fetchGitHubManifest,
  getInstallationCapabilities,
  githubConfigQueryOptions,
  installationsQueryOptions,
  saveGitHubConfig,
  saveInstallationScope,
  syncInstallationRepositories,
  versionQueryOptions,
} from "../monitor/api";

export {
  type GitHubRuntimeConfig,
  type GitHubRuntimeConfigInput,
  type Installation,
  type InstallationCapabilitiesResponse,
  type InstallationCapabilityItem,
  type SyncInstallationReposResult,
  type VersionInfo,
  addExternalRepository,
  exchangeGitHubManifest,
  fetchGitHubManifest,
  getInstallationCapabilities,
  githubConfigQueryOptions,
  installationsQueryOptions,
  saveGitHubConfig,
  saveInstallationScope,
  syncInstallationRepositories,
  versionQueryOptions,
};

export interface UpdateInstallationCapabilityInput {
  module: string;
  repository_id?: string;
  reset?: boolean;
  enabled?: boolean;
  auto_enabled?: boolean;
  manual_read_enabled?: boolean;
  write_enabled?: boolean;
}

export function updateInstallationCapability(
  installationID: number,
  body: UpdateInstallationCapabilityInput,
): Promise<InstallationCapabilityItem> {
  return apiRequest<InstallationCapabilityItem>(
    `/api/v1/github/installations/${installationID}/capabilities`,
    {
      method: "PUT",
      body: JSON.stringify(body),
    },
  );
}

export const MONITOR_CLEANUP_MODES = [
  { value: "stop", label: "停止值守，保留历史" },
  { value: "baseline", label: "停止值守，删除未完成基线的值守数据" },
  { value: "all", label: "停止值守，删除全部普通值守数据" },
] as const;

export type MonitorCleanupMode = (typeof MONITOR_CLEANUP_MODES)[number]["value"];

export interface MonitorCleanupRepository {
  id: string;
  full_name: string;
  sync_status: string;
  installation_id?: string;
}

export interface MonitorCleanupOrganization {
  installation_id: number;
  account_login: string;
  revoked: boolean;
  suspended: string;
}

export interface MonitorCleanupTargets {
  organizations: MonitorCleanupOrganization[];
  unconfirmed: MonitorCleanupRepository[];
}

export interface MonitorCleanupPreview {
  mode: MonitorCleanupMode;
  installation_id: number;
  confirmation: string;
  repositories: MonitorCleanupRepository[];
  counts: Record<string, number>;
}

export const monitorCleanupTargetsQueryOptions = queryOptions({
  queryKey: ["monitor-cleanup-targets"] as const,
  queryFn: () => apiRequest<MonitorCleanupTargets>("/api/v1/github/monitor-cleanup"),
});

export function requestMonitorCleanup(
  id: string,
  body: { mode: MonitorCleanupMode; confirmation?: string; confirm_installation?: string },
): Promise<MonitorCleanupPreview | undefined> {
  return apiRequest<MonitorCleanupPreview | undefined>(`/api/v1/github/monitor-cleanup/${id}`, {
    method: "POST",
    body: JSON.stringify(body),
  });
}
