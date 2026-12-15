import { Archive, ArchiveRestore, ExternalLink, Trash2 } from "lucide-react";

import { DetailDrawer, SemanticStatus, type DrawerNavigationProps } from "../../components/module";
import { RelativeTime } from "../../components/relative-time";
import { IssueTriageCard } from "../monitor/components/issue-triage-card";
import { BotBadge } from "../monitor/list-shared";
import { isBotAuthor } from "../monitor/work-item-helpers";
import type { WorkItem } from "./api";
import {
  ISSUE_PRIORITY_MAP,
  ISSUE_STATUS_MAP,
  type IssueAccountInfo,
  formatStaleDays,
  resolveIssuePriority,
  resolveIssueSemanticStatus,
  resolveStaleTone,
} from "./display";

export interface IssueDetailDrawerProps {
  item: WorkItem | null;
  account: IssueAccountInfo | null;
  staleDays: number | null;
  busyIgnore: boolean;
  busyDelete: boolean;
  navigation?: DrawerNavigationProps;
  onClose: () => void;
  onToggleIgnore: (item: WorkItem) => void;
  onDelete: (item: WorkItem) => void;
}

export function IssueDetailDrawer({
  item,
  account,
  staleDays,
  busyIgnore,
  busyDelete,
  navigation,
  onClose,
  onToggleIgnore,
  onDelete,
}: IssueDetailDrawerProps) {
  if (!item) {
    return (
      <DetailDrawer
        open={false}
        ariaLabel="Issue 详情"
        title="Issue 详情"
        onClose={onClose}
      >
        {null}
      </DetailDrawer>
    );
  }

  const statusKey = resolveIssueSemanticStatus(item);
  const priority = resolveIssuePriority(item.labels);
  const staleTone = resolveStaleTone(staleDays);
  const titleText = (item.title || "").trim() || "（无标题）";

  return (
    <DetailDrawer
      open={Boolean(item)}
      ariaLabel={`Issue #${item.number} 详情`}
      eyebrow={item.repository_full_name || "Issue 详情"}
      title={`#${item.number} ${titleText}`}
      subtitle={
        account ? `${account.label} · ${account.kindLabel}` : undefined
      }
      navigation={navigation}
      onClose={onClose}
      bodyKey={item.id}
    >
      <div className="issues-drawer__summary">
        <div className="issues-drawer__badges">
          <SemanticStatus value={statusKey} statusMap={ISSUE_STATUS_MAP} />
          {priority !== "none" ? (
            <span
              className="issues-priority-badge"
              data-tone={ISSUE_PRIORITY_MAP[priority].tone}
            >
              {ISSUE_PRIORITY_MAP[priority].label}
            </span>
          ) : (
            <span className="issues-priority-badge" data-tone="neutral">
              优先级未标定
            </span>
          )}
          {staleDays !== null ? (
            <span className="issues-stale-badge" data-tone={staleTone}>
              停滞 {formatStaleDays(staleDays)}
            </span>
          ) : null}
        </div>

        <dl className="issues-drawer__dl">
          <div>
            <dt>仓库</dt>
            <dd className="rs-mono">{item.repository_full_name || "—"}</dd>
          </div>
          <div>
            <dt>所属账户</dt>
            <dd>{account ? `${account.label}（${account.kindLabel}）` : "—"}</dd>
          </div>
          <div>
            <dt>作者</dt>
            <dd className="issues-drawer__author">
              <span>{item.author || "未知"}</span>
              {isBotAuthor(item.author, item.author_is_bot) ? <BotBadge /> : null}
            </dd>
          </div>
          <div>
            <dt>最近更新</dt>
            <dd>
              {item.source_updated_at ? (
                <RelativeTime date={item.source_updated_at} />
              ) : (
                "—"
              )}
            </dd>
          </div>
          <div>
            <dt>指派人</dt>
            <dd>
              {item.assignees && item.assignees.length > 0
                ? item.assignees.join(", ")
                : "未指派"}
            </dd>
          </div>
          <div>
            <dt>里程碑</dt>
            <dd>{item.milestone || "无"}</dd>
          </div>
        </dl>

        {item.labels && item.labels.length > 0 ? (
          <div className="issues-drawer__section">
            <h3>标签</h3>
            <div className="issues-drawer__labels">
              {item.labels.map((label) => (
                <span key={label} className="issues-label-pill">
                  {label}
                </span>
              ))}
            </div>
          </div>
        ) : null}
      </div>

      <div className="issues-drawer__section">
        <h3>AI 分诊与处理建议</h3>
        <IssueTriageCard workItemId={item.id} item={item} />
      </div>

      <div className="issues-drawer__actions">
        <button
          type="button"
          className="quiet-button"
          disabled={busyIgnore}
          onClick={() => onToggleIgnore(item)}
        >
          {item.ignored ? (
            <ArchiveRestore size={15} aria-hidden="true" />
          ) : (
            <Archive size={15} aria-hidden="true" />
          )}
          <span>
            {busyIgnore
              ? "处理中…"
              : item.ignored
                ? "移回收件箱"
                : "归档（本地忽略）"}
          </span>
        </button>

        {item.html_url ? (
          <a
            href={item.html_url}
            target="_blank"
            rel="noopener noreferrer"
            className="quiet-button"
          >
            <ExternalLink size={15} aria-hidden="true" />
            <span>在 GitHub 查看</span>
          </a>
        ) : null}

        <button
          type="button"
          className="quiet-button issues-danger-btn"
          disabled={busyDelete}
          onClick={() => onDelete(item)}
        >
          <Trash2 size={15} aria-hidden="true" />
          <span>{busyDelete ? "删除中…" : "本地删除"}</span>
        </button>
      </div>
    </DetailDrawer>
  );
}
