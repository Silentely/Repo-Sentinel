import { AlertTriangle, ExternalLink, Sparkles, Tag } from "lucide-react";

import { RelativeTime } from "../../components/relative-time";
import type { StarredTrackerItem } from "./api";
import {
  formatVersionChange,
  releaseURL,
  type ParsedReleaseEvent,
} from "./display";

export interface StarredExpandedPanelProps {
  item: StarredTrackerItem;
  history: ParsedReleaseEvent[];
  aiSummaryEnabled: boolean;
}

export function StarredExpandedPanel({
  item,
  history,
  aiSummaryEnabled,
}: StarredExpandedPanelProps) {
  const latestEvent = history[0];
  const versionChange = formatVersionChange(history, item.last_release_tag);
  const aiSummaryText = latestEvent?.aiSummary
    ? latestEvent.aiSummary
    : aiSummaryEnabled
      ? "无数据"
      : "未开启 AI 摘要";

  const hasImpact = Boolean(
    latestEvent &&
      (latestEvent.hasBreakingChanges ||
        latestEvent.impactedRepos.length > 0 ||
        latestEvent.upgradeGuidance),
  );

  return (
    <div className="sr-expanded" data-testid={`starred-expanded-${item.id}`}>
      <div className="sr-expanded__grid">
        <div className="sr-expanded__box">
          <span className="sr-expanded__label">版本变化</span>
          <span className="sr-expanded__value rs-mono">{versionChange.label}</span>
          <span className="rs-muted">
            最近发布：
            {item.last_release_published_at ? (
              <RelativeTime date={item.last_release_published_at} />
            ) : (
              "无数据"
            )}
          </span>
        </div>

        <div className="sr-expanded__box">
          <span className="sr-expanded__label">
            <Sparkles size={12} aria-hidden="true" /> AI 摘要
          </span>
          <span className="sr-expanded__value">{aiSummaryText}</span>
        </div>

        <div className="sr-expanded__box">
          <span className="sr-expanded__label">依赖影响</span>
          {hasImpact && latestEvent ? (
            <div className="sr-expanded__value">
              <div className="sr-impact-badges">
                {latestEvent.hasBreakingChanges ? (
                  <span className="sr-badge sr-badge--danger">
                    <AlertTriangle size={11} aria-hidden="true" /> 含破坏性变更
                  </span>
                ) : null}
                {latestEvent.impactedRepos.length > 0 ? (
                  <span className="sr-badge sr-badge--warning">
                    影响 {latestEvent.impactedRepos.length} 个仓库
                  </span>
                ) : null}
              </div>
              {latestEvent.impactedRepos.length > 0 ? (
                <p className="rs-muted" style={{ margin: "0.35rem 0 0" }}>
                  受影响仓库：{latestEvent.impactedRepos.join("、")}
                </p>
              ) : null}
              {latestEvent.upgradeGuidance ? (
                <p className="rs-muted" style={{ margin: "0.35rem 0 0" }}>
                  升级建议：{latestEvent.upgradeGuidance}
                </p>
              ) : null}
            </div>
          ) : (
            <span className="sr-expanded__value rs-muted">无数据</span>
          )}
        </div>

        <div className="sr-expanded__box">
          <span className="sr-expanded__label">追踪元信息</span>
          <span className="sr-expanded__value">
            最近检查：
            {item.last_poll_at ? <RelativeTime date={item.last_poll_at} /> : "未检查"}
          </span>
          <span className="rs-muted">
            首次发现：<RelativeTime date={item.first_seen_at} />
          </span>
        </div>
      </div>

      <div>
        <div
          style={{
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
            marginBottom: "0.45rem",
          }}
        >
          <span className="sr-expanded__label">版本历史（最近记录）</span>
          <a
            className="quiet-button quiet-button--compact"
            href={releaseURL(item.full_name, item.last_release_tag)}
            target="_blank"
            rel="noopener noreferrer"
          >
            <ExternalLink size={12} aria-hidden="true" /> GitHub Releases
          </a>
        </div>

        {history.length === 0 ? (
          <p className="rs-muted" style={{ margin: 0, fontSize: "0.85rem" }}>
            暂无已记录的 Release 历史（无数据）。
          </p>
        ) : (
          <ul className="sr-history-list" aria-label={`${item.full_name} 版本历史`}>
            {history.slice(0, 8).map((ev) => (
              <li key={ev.id} className="sr-history-item">
                <div className="sr-history-item__main">
                  <Tag size={13} aria-hidden="true" />
                  <strong className="rs-mono">{ev.tagName || ev.title}</strong>
                  {ev.prerelease ? (
                    <span className="sr-badge sr-badge--info">预发布</span>
                  ) : null}
                  {ev.hasBreakingChanges ? (
                    <span className="sr-badge sr-badge--danger">破坏性变更</span>
                  ) : null}
                  {ev.aiSummary ? (
                    <span className="rs-muted" style={{ fontSize: "0.8rem" }}>
                      {ev.aiSummary}
                    </span>
                  ) : null}
                </div>
                <div style={{ display: "inline-flex", alignItems: "center", gap: "0.5rem" }}>
                  <span className="rs-muted" style={{ fontSize: "0.8rem" }}>
                    <RelativeTime date={ev.occurredAt} />
                  </span>
                  <a
                    className="quiet-button quiet-button--compact"
                    href={ev.htmlUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    aria-label={`查看 ${ev.tagName || ev.title}`}
                  >
                    <ExternalLink size={12} aria-hidden="true" />
                  </a>
                </div>
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}
