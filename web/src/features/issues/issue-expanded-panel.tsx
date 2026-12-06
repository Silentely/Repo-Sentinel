import { Milestone, Tag, User, Users } from "lucide-react";

import { RelativeTime } from "../../components/relative-time";
import { IssueTriageCard } from "../monitor/components/issue-triage-card";
import { BotBadge } from "../monitor/list-shared";
import { isBotAuthor } from "../monitor/work-item-helpers";
import type { WorkItem } from "./api";
import { type IssueAccountInfo, formatStaleDays } from "./display";

export interface IssueExpandedPanelProps {
  item: WorkItem;
  account: IssueAccountInfo;
  staleDays: number | null;
}

export function IssueExpandedPanel({ item, account, staleDays }: IssueExpandedPanelProps) {
  return (
    <div className="issues-expanded">
      <div className="issues-expanded__meta">
        <span className="issues-meta-chip">
          <User size={12} aria-hidden="true" />
          <span>作者：{item.author || "未知"}</span>
          {isBotAuthor(item.author, item.author_is_bot) ? <BotBadge /> : null}
        </span>
        <span className="issues-meta-chip">
          <span>
            账户：{account.label}（{account.kindLabel}）
          </span>
        </span>
        {staleDays !== null ? (
          <span className="issues-meta-chip">
            <span>停滞：{formatStaleDays(staleDays)}</span>
          </span>
        ) : null}
        {item.assignees && item.assignees.length > 0 ? (
          <span className="issues-meta-chip">
            <Users size={12} aria-hidden="true" />
            <span>指派：{item.assignees.join(", ")}</span>
          </span>
        ) : null}
        {item.milestone ? (
          <span className="issues-meta-chip">
            <Milestone size={12} aria-hidden="true" />
            <span>里程碑：{item.milestone}</span>
          </span>
        ) : null}
        {item.source_updated_at ? (
          <span className="issues-meta-chip">
            <span>
              更新于 <RelativeTime date={item.source_updated_at} />
            </span>
          </span>
        ) : null}
      </div>

      {item.labels && item.labels.length > 0 ? (
        <div className="issues-expanded__labels">
          <Tag size={12} aria-hidden="true" />
          {item.labels.map((label) => (
            <span key={label} className="issues-label-pill">
              {label}
            </span>
          ))}
        </div>
      ) : null}

      <div className="issues-expanded__triage">
        <IssueTriageCard workItemId={item.id} item={item} />
      </div>
    </div>
  );
}
