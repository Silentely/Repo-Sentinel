import { Archive, ArchiveRestore, ExternalLink, Trash2 } from "lucide-react";

import { DetailDrawer, SemanticStatus, type DrawerNavigationProps } from "../../components/module";
import { RelativeTime } from "../../components/relative-time";
import { AIReviewCard } from "../monitor/components/ai-review-card";
import { ChatOpsActionBar } from "../monitor/components/chatops-action-bar";
import { BotBadge } from "../monitor/list-shared";
import { type WorkItem, isBotAuthor } from "../monitor/work-item-helpers";
import {
  PR_CHECK_MAP,
  PR_MERGE_READINESS_MAP,
  PR_REVIEW_MAP,
  PR_STATE_MAP,
  formatChecksSummary,
  resolveMergeReadiness,
  resolvePRCheckKey,
  resolvePRReviewKey,
  resolvePRStateKey,
} from "./display";

export interface PRDetailDrawerProps {
  item: WorkItem | null;
  ignored: boolean;
  ignoreBusy: boolean;
  deleteBusy: boolean;
  navigation?: DrawerNavigationProps;
  onClose: () => void;
  onToggleIgnore: (item: WorkItem) => void;
  onRequestDelete: (item: WorkItem) => void;
  onChatOpsSuccess?: () => void;
}

export function PRDetailDrawer({
  item,
  ignored,
  ignoreBusy,
  deleteBusy,
  navigation,
  onClose,
  onToggleIgnore,
  onRequestDelete,
  onChatOpsSuccess,
}: PRDetailDrawerProps) {
  if (!item) {
    return (
      <DetailDrawer
        open={false}
        ariaLabel="PR 详情"
        title="PR 详情"
        onClose={onClose}
      >
        {null}
      </DetailDrawer>
    );
  }

  const stateKey = resolvePRStateKey(item);
  const reviewKey = resolvePRReviewKey(item);
  const checkKey = resolvePRCheckKey(item);
  const readiness = resolveMergeReadiness(item);
  const titleText = (item.title || "").trim() || "（无标题）";

  return (
    <DetailDrawer
      open={true}
      ariaLabel={`PR #${item.number} 详情`}
      eyebrow={item.repository_full_name || "Pull Request"}
      title={`#${item.number} ${titleText}`}
      subtitle={
        <>
          作者：{item.author || "未知"}
          {isBotAuthor(item.author, item.author_is_bot) ? <BotBadge /> : null}
          {item.source_updated_at ? (
            <>
              {" · 更新于 "}
              <RelativeTime date={item.source_updated_at} />
            </>
          ) : null}
        </>
      }
      bodyKey={item.id}
      navigation={navigation}
      onClose={onClose}
    >
      <section className="pr-drawer-section">
        <h3 className="pr-drawer-section__title">状态与 Merge Readiness</h3>
        <div className="pr-drawer-kv-grid">
          <div className="pr-expanded-kv">
            <span className="pr-expanded-kv__label">PR 状态</span>
            <span className="pr-expanded-kv__value">
              <SemanticStatus value={stateKey} statusMap={PR_STATE_MAP} />
            </span>
          </div>
          <div className="pr-expanded-kv">
            <span className="pr-expanded-kv__label">Merge Readiness</span>
            <span className="pr-expanded-kv__value">
              <SemanticStatus value={readiness.key} statusMap={PR_MERGE_READINESS_MAP} />
            </span>
          </div>
          <div className="pr-expanded-kv">
            <span className="pr-expanded-kv__label">评估说明 / 风险原因</span>
            <span className="pr-expanded-kv__value">{readiness.reason}</span>
          </div>
          <div className="pr-expanded-kv">
            <span className="pr-expanded-kv__label">归档状态</span>
            <span className="pr-expanded-kv__value">{ignored ? "已归档" : "收件箱活跃"}</span>
          </div>
        </div>
      </section>

      <section className="pr-drawer-section">
        <h3 className="pr-drawer-section__title">审核与 Checks 明细</h3>
        <div className="pr-drawer-kv-grid">
          <div className="pr-expanded-kv">
            <span className="pr-expanded-kv__label">Review 状态</span>
            <span className="pr-expanded-kv__value">
              <SemanticStatus value={reviewKey} statusMap={PR_REVIEW_MAP} />
            </span>
          </div>
          <div className="pr-expanded-kv">
            <span className="pr-expanded-kv__label">审核人</span>
            <span className="pr-expanded-kv__value">
              {item.reviewers && item.reviewers.length > 0 ? item.reviewers.join(", ") : "无数据"}
            </span>
          </div>
          <div className="pr-expanded-kv">
            <span className="pr-expanded-kv__label">Checks 状态</span>
            <span className="pr-expanded-kv__value">
              <SemanticStatus value={checkKey} statusMap={PR_CHECK_MAP} />
            </span>
          </div>
          <div className="pr-expanded-kv">
            <span className="pr-expanded-kv__label">Checks 统计</span>
            <span className="pr-expanded-kv__value">
              {formatChecksSummary(item)}
              {item.check_conclusion ? ` · ${item.check_conclusion}` : ""}
            </span>
          </div>
        </div>
        {item.labels && item.labels.length > 0 ? (
          <div className="pr-labels-inline" aria-label="标签">
            {item.labels.map((label) => (
              <span key={label} className="pr-label-chip">
                {label}
              </span>
            ))}
          </div>
        ) : null}
      </section>

      <section className="pr-drawer-section">
        <h3 className="pr-drawer-section__title">AI 代码审查与合规裁决</h3>
        <AIReviewCard workItemId={item.id} item={item} />
      </section>

      {item.repository_id && item.state === "open" && !item.merged ? (
        <section className="pr-drawer-section">
          <h3 className="pr-drawer-section__title">ChatOps 快捷操作</h3>
          <ChatOpsActionBar
            repoId={item.repository_id}
            issueNumber={item.number}
            isPR={true}
            onSuccess={onChatOpsSuccess}
          />
        </section>
      ) : null}

      <section className="pr-drawer-section">
        <h3 className="pr-drawer-section__title">管理操作</h3>
        <div className="rs-toolbar" style={{ padding: 0, border: 0, background: "transparent" }}>
          {item.html_url ? (
            <a
              href={item.html_url}
              target="_blank"
              rel="noreferrer"
              className="secondary-button"
            >
              <ExternalLink size={14} aria-hidden="true" /> 在 GitHub 打开
            </a>
          ) : null}
          <button
            type="button"
            className="quiet-button"
            disabled={ignoreBusy}
            onClick={() => onToggleIgnore(item)}
          >
            {ignored ? (
              <>
                <ArchiveRestore size={14} aria-hidden="true" /> 移回收件箱
              </>
            ) : (
              <>
                <Archive size={14} aria-hidden="true" /> 归档
              </>
            )}
          </button>
          <button
            type="button"
            className="quiet-button"
            disabled={deleteBusy}
            onClick={() => onRequestDelete(item)}
          >
            <Trash2 size={14} aria-hidden="true" /> 删除本地记录
          </button>
        </div>
      </section>
    </DetailDrawer>
  );
}
