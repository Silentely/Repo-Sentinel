import { SemanticStatus } from "../../components/module";
import { AIReviewCard } from "../monitor/components/ai-review-card";
import { ChatOpsActionBar } from "../monitor/components/chatops-action-bar";
import type { WorkItem } from "../monitor/work-item-helpers";
import {
  PR_CHECK_MAP,
  PR_MERGE_READINESS_MAP,
  PR_REVIEW_MAP,
  formatChecksSummary,
  resolveMergeReadiness,
  resolvePRCheckKey,
  resolvePRReviewKey,
} from "./display";

export interface PRExpandedPanelProps {
  item: WorkItem;
  onChatOpsSuccess?: () => void;
}

export function PRExpandedPanel({ item, onChatOpsSuccess }: PRExpandedPanelProps) {
  const reviewKey = resolvePRReviewKey(item);
  const checkKey = resolvePRCheckKey(item);
  const readiness = resolveMergeReadiness(item);

  return (
    <div className="pr-expanded-panel">
      <div className="pr-expanded-grid">
        <div className="pr-expanded-kv">
          <span className="pr-expanded-kv__label">Merge Readiness</span>
          <span className="pr-expanded-kv__value">
            <SemanticStatus value={readiness.key} statusMap={PR_MERGE_READINESS_MAP} /> · {readiness.reason}
          </span>
        </div>
        <div className="pr-expanded-kv">
          <span className="pr-expanded-kv__label">审核状态与审核人</span>
          <span className="pr-expanded-kv__value">
            <SemanticStatus value={reviewKey} statusMap={PR_REVIEW_MAP} />
            {item.reviewers && item.reviewers.length > 0 ? ` · ${item.reviewers.join(", ")}` : " · 暂无指定审核人"}
          </span>
        </div>
        <div className="pr-expanded-kv">
          <span className="pr-expanded-kv__label">CI Checks 汇总</span>
          <span className="pr-expanded-kv__value">
            <SemanticStatus value={checkKey} statusMap={PR_CHECK_MAP} /> · {formatChecksSummary(item)}
            {item.check_conclusion ? ` (${item.check_conclusion})` : ""}
          </span>
        </div>
        <div className="pr-expanded-kv">
          <span className="pr-expanded-kv__label">指派与里程碑</span>
          <span className="pr-expanded-kv__value">
            {item.assignees && item.assignees.length > 0 ? item.assignees.join(", ") : "未指派"}
            {item.milestone ? ` · 🎯 ${item.milestone}` : ""}
          </span>
        </div>
      </div>

      <AIReviewCard workItemId={item.id} item={item} />

      {item.repository_id && item.state === "open" && !item.merged ? (
        <ChatOpsActionBar
          repoId={item.repository_id}
          issueNumber={item.number}
          isPR={true}
          onSuccess={onChatOpsSuccess}
        />
      ) : null}
    </div>
  );
}
