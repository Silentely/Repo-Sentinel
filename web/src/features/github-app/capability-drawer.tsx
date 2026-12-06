import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { RotateCcw } from "lucide-react";

import {
  ApiErrorAlert,
  ConfigurationDrawer,
  LoadingState,
  PermissionNotice,
  SemanticStatus,
} from "../../components/module";
import {
  type Installation,
  type InstallationCapabilitiesResponse,
  type UpdateInstallationCapabilityInput,
  getInstallationCapabilities,
  saveInstallationScope,
  updateInstallationCapability,
} from "./api";
import {
  CAPABILITY_MODULES,
  INSTALLATION_STATUS_MAP,
  accountTypeLabel,
  installationStatusHint,
  resolveInstallationStatus,
} from "./display";

export interface CapabilityDrawerProps {
  installation: Installation | null;
  onClose: () => void;
}

export function CapabilityDrawer({ installation, onClose }: CapabilityDrawerProps) {
  const queryClient = useQueryClient();
  const installationID = installation?.installation_id ?? 0;
  const capabilityQueryKey = ["installation-capabilities", installationID] as const;

  const capabilitiesQuery = useQuery({
    queryKey: capabilityQueryKey,
    queryFn: ({ signal }) => getInstallationCapabilities(installationID, signal),
    enabled: Boolean(installation && installationID > 0),
    staleTime: 15_000,
  });

  const scopeMutation = useMutation({
    mutationFn: ({ monitor, forkSync }: { monitor: boolean; forkSync: boolean }) =>
      saveInstallationScope(installationID, monitor, forkSync),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["installations"] }),
        queryClient.invalidateQueries({ queryKey: capabilityQueryKey }),
      ]);
    },
  });

  const capabilityMutation = useMutation({
    mutationFn: (input: UpdateInstallationCapabilityInput) =>
      updateInstallationCapability(installationID, input),
    onSuccess: async (updated) => {
      const queryKey = ["installation-capabilities", updated.installation_id] as const;
      await queryClient.cancelQueries({ queryKey, exact: true });
      queryClient.setQueryData<InstallationCapabilitiesResponse>(queryKey, (current) =>
        current && {
          ...current,
          items: current.items.map((item) => item.module === updated.module ? updated : item),
        },
      );
    },
  });

  const statusKey = installation ? resolveInstallationStatus(installation) : "active";
  const statusHint = installation ? installationStatusHint(statusKey) : null;
  const canEditScope = Boolean(installation?.authorized && statusKey === "active");
  const busy = scopeMutation.isPending || capabilityMutation.isPending;

  const effectiveMonitor = capabilitiesQuery.data?.monitor_enabled ?? installation?.monitor_enabled ?? false;
  const effectiveForkSync = capabilitiesQuery.data?.fork_sync_enabled ?? installation?.fork_sync_enabled ?? false;
  const capMap = new Map((capabilitiesQuery.data?.items ?? []).map((item) => [item.module, item]));

  return (
    <ConfigurationDrawer
      open={Boolean(installation)}
      ariaLabel="账户作用域与模块能力矩阵"
      eyebrow="GitHub App 能力矩阵"
      title={installation?.account_login || "未知账户"}
      subtitle={
        installation
          ? `${accountTypeLabel(installation.account_type)} · Installation #${installation.installation_id}`
          : undefined
      }
      onClose={onClose}
      bodyKey={installation ? String(installation.installation_id) : "closed"}
    >
      {installation ? (
        <>
          <div className="gh-drawer-section">
            <div className="gh-drawer-cap-head">
              <h3>上层作用域门控</h3>
              <SemanticStatus value={statusKey} statusMap={INSTALLATION_STATUS_MAP} />
            </div>
            {statusHint ? <PermissionNotice tone="warning">{statusHint}</PermissionNotice> : null}
            <p className="rs-muted" style={{ fontSize: "0.82rem" }}>
              下级模块能力不得绕过上层作用域、GitHub 撤权或挂起限制。关闭「普通仓库值守」将同步阻断 Issues / PR / Actions / Security / AI Review。
            </p>
            <div className="gh-scope-toggles">
              <label className="gh-scope-toggle">
                <input
                  type="checkbox"
                  checked={effectiveMonitor}
                  disabled={!canEditScope || busy}
                  onChange={(e) =>
                    scopeMutation.mutate({ monitor: e.currentTarget.checked, forkSync: effectiveForkSync })
                  }
                />
                <span>普通仓库值守（Monitor）</span>
              </label>
              <label className="gh-scope-toggle">
                <input
                  type="checkbox"
                  checked={effectiveForkSync}
                  disabled={!canEditScope || busy}
                  onChange={(e) =>
                    scopeMutation.mutate({ monitor: effectiveMonitor, forkSync: e.currentTarget.checked })
                  }
                />
                <span>上游同步（Fork Sync）</span>
              </label>
            </div>
            {scopeMutation.isError ? (
              <ApiErrorAlert error={scopeMutation.error} title="保存上层作用域失败" />
            ) : null}
          </div>

          <div className="gh-drawer-section">
            <h3>模块能力矩阵</h3>
            {capabilitiesQuery.isPending ? <LoadingState rows={4} /> : null}
            {capabilitiesQuery.isError ? (
              <ApiErrorAlert error={capabilitiesQuery.error} title="无法加载模块能力矩阵" />
            ) : null}
            {capabilityMutation.isError ? (
              <ApiErrorAlert error={capabilityMutation.error} title="更新模块能力失败" />
            ) : null}
            {capabilitiesQuery.data ? (
              <div className="gh-drawer-cap-list">
                {CAPABILITY_MODULES.map((meta) => {
                  const item = capMap.get(meta.key);
                  const upperOpen = meta.gate === "fork_sync" ? effectiveForkSync : effectiveMonitor;
                  const enabled = item?.allowed ?? false;
                  const autoEnabled = item?.auto_enabled ?? false;
                  const writeEnabled = item?.write_allowed ?? false;
                  const canEditModule = canEditScope && upperOpen && item?.authorized === true && !busy;
                  const blockedReason =
                    !canEditScope
                      ? statusHint || "Installation 未授权"
                      : !upperOpen
                        ? meta.gate === "fork_sync"
                          ? "上层 Fork Sync 作用域已关闭"
                          : "上层仓库值守作用域已关闭"
                        : item?.authorized === false ? "Installation 未授权" : undefined;

                  const chipStatus = blockedReason ? "permission_denied" : enabled ? "active" : "disabled";

                  return (
                    <div key={meta.key} className="gh-drawer-cap-item" data-module={meta.key}>
                      <div className="gh-drawer-cap-head">
                        <div>
                          <strong>{meta.label}</strong>
                          <p className="rs-muted" style={{ fontSize: "0.76rem", marginTop: "0.1rem" }}>
                            {meta.description}
                          </p>
                        </div>
                        <SemanticStatus value={chipStatus} statusMap={INSTALLATION_STATUS_MAP} />
                      </div>
                      {blockedReason ? (
                        <p className="rs-muted" style={{ fontSize: "0.75rem" }}>
                          门控原因：{blockedReason}
                        </p>
                      ) : item?.gate_reason === "account_module_disabled" ? (
                        <p className="rs-muted" style={{ fontSize: "0.75rem" }}>已在账户级停用</p>
                      ) : null}
                      <div className="gh-drawer-cap-controls">
                        <label className="gh-scope-toggle">
                          <input
                            type="checkbox"
                            checked={enabled}
                            disabled={!canEditModule}
                            onChange={(e) =>
                              capabilityMutation.mutate({
                                module: meta.key,
                                enabled: e.currentTarget.checked,
                              })
                            }
                          />
                          <span>启用模块</span>
                        </label>
                        <label className="gh-scope-toggle">
                          <input
                            type="checkbox"
                            checked={autoEnabled}
                            disabled={!canEditModule || !enabled}
                            onChange={(e) =>
                              capabilityMutation.mutate({
                                module: meta.key,
                                auto_enabled: e.currentTarget.checked,
                              })
                            }
                          />
                          <span>自动任务</span>
                        </label>
                        <label className="gh-scope-toggle">
                          <input
                            type="checkbox"
                            checked={writeEnabled}
                            disabled={!canEditModule || !enabled}
                            onChange={(e) =>
                              capabilityMutation.mutate({
                                module: meta.key,
                                write_enabled: e.currentTarget.checked,
                              })
                            }
                          />
                          <span>允许写操作</span>
                        </label>
                        <button
                          type="button"
                          className="quiet-button"
                          disabled={!canEditScope || busy}
                          onClick={() => capabilityMutation.mutate({ module: meta.key, reset: true })}
                          title="恢复为继承默认策略"
                          style={{ marginLeft: "auto", fontSize: "0.75rem", padding: "0.2rem 0.55rem" }}
                        >
                          <RotateCcw size={12} aria-hidden="true" />
                          <span>重置默认</span>
                        </button>
                      </div>
                    </div>
                  );
                })}
              </div>
            ) : null}
          </div>
        </>
      ) : null}
    </ConfigurationDrawer>
  );
}
