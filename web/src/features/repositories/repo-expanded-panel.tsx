import { Link } from "@tanstack/react-router";
import { ArrowUpRight } from "lucide-react";

import { RelativeTime } from "../../components/relative-time";
import { syncStatusLabel } from "../../lib/format";
import type { Installation, Repository } from "./api";
import type { CapabilityBadgeState } from "./display";

export interface RepoExpandedPanelProps {
  repo: Repository;
  installation?: Installation;
  capabilities: CapabilityBadgeState[];
}

export function RepoExpandedPanel({
  repo,
  installation,
  capabilities,
}: RepoExpandedPanelProps) {
  const capByKey = new Map(capabilities.map((cap) => [cap.key, cap]));

  const drilldowns = [
    {
      key: "issues" as const,
      label: "Issues",
      to: "/issues" as const,
      search: { repo: repo.id },
    },
    {
      key: "pull_requests" as const,
      label: "Pull Requests",
      to: "/pull-requests" as const,
      search: { repo: repo.id },
    },
    {
      key: "actions" as const,
      label: "Actions",
      to: "/actions" as const,
      search: { repo: repo.id },
    },
    {
      key: "security" as const,
      label: "安全告警",
      to: "/security" as const,
      search: { repo: repo.id },
    },
    {
      key: "fork_sync" as const,
      label: "Fork Sync",
      to: "/fork-sync" as const,
      search: undefined,
    },
  ];

  return (
    <div className="repos-expanded-panel">
      <div className="repos-expanded-meta">
        <span>同步状态：{syncStatusLabel(repo.sync_status)}</span>
        {repo.default_branch ? <span>默认分支：{repo.default_branch}</span> : null}
        <span>
          最近同步：
          {repo.last_synced_at ? <RelativeTime date={repo.last_synced_at} /> : "尚未同步"}
        </span>
        {installation ? (
          <span>
            所属账户：{installation.account_login}（
            {installation.account_type === "Organization" ? "组织" : "个人"}）
          </span>
        ) : repo.type === "external_public" ? (
          <span>来源：外部公开仓（匿名轮询）</span>
        ) : null}
        {repo.last_sync_error_code ? (
          <span className="repos-error-hint">错误码：{repo.last_sync_error_code}</span>
        ) : null}
      </div>

      <div className="repos-drilldown-grid" aria-label="关联模块下钻">
        {drilldowns.map((item) => {
          const cap = capByKey.get(item.key);
          const stateLabel =
            cap?.state === "enabled"
              ? "已启用"
              : cap?.state === "blocked"
                ? "受限"
                : "未启用";
          return (
            <Link
              key={item.key}
              to={item.to}
              search={item.search}
              className="repos-drilldown-link"
              title={cap?.reason}
            >
              <span>{item.label}</span>
              <span className="rs-muted" style={{ display: "inline-flex", alignItems: "center", gap: "0.25rem", fontSize: "var(--text-xs)" }}>
                {stateLabel}
                <ArrowUpRight size={13} aria-hidden="true" />
              </span>
            </Link>
          );
        })}
      </div>
    </div>
  );
}
