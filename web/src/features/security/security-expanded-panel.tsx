import { ExternalLink, Eye } from "lucide-react";

import { SemanticStatus } from "../../components/module";
import { RelativeTime } from "../../components/relative-time";
import type { SecurityAlert } from "./api";
import {
  SECURITY_KIND_MAP,
  SECURITY_SEVERITY_MAP,
  SECURITY_STATE_MAP,
  normalizeSeverity,
  resolveAlertAccount,
  resolveAlertSemanticState,
  resolveAlertTimestamp,
  resolveAlertTitle,
} from "./display";

export interface SecurityExpandedPanelProps {
  alert: SecurityAlert;
  onOpenDetail: (alert: SecurityAlert) => void;
}

export function SecurityExpandedPanel({ alert, onOpenDetail }: SecurityExpandedPanelProps) {
  const severityKey = normalizeSeverity(alert.severity);
  const stateKey = resolveAlertSemanticState(alert);
  const account = resolveAlertAccount(alert);
  const updatedAt = resolveAlertTimestamp(alert);
  const dismissedReason = (alert.dismissed_reason ?? "").trim();

  return (
    <div className="sec-expanded-panel">
      <div className="sec-expanded-grid">
        <div className="sec-expanded-kv">
          <span className="sec-expanded-kv__label">规则 / 受影响包</span>
          <span className="sec-expanded-kv__value">{resolveAlertTitle(alert)}</span>
        </div>
        <div className="sec-expanded-kv">
          <span className="sec-expanded-kv__label">受影响仓库</span>
          <span className="sec-expanded-kv__value rs-mono">{alert.repository_full_name || "无数据"}</span>
        </div>
        <div className="sec-expanded-kv">
          <span className="sec-expanded-kv__label">所属账户 / 组织</span>
          <span className="sec-expanded-kv__value">{account || "无数据"}</span>
        </div>
        <div className="sec-expanded-kv">
          <span className="sec-expanded-kv__label">告警类型</span>
          <span className="sec-expanded-kv__value">
            <SemanticStatus value={alert.alert_kind} statusMap={SECURITY_KIND_MAP} />
          </span>
        </div>
        <div className="sec-expanded-kv">
          <span className="sec-expanded-kv__label">严重级别</span>
          <span className="sec-expanded-kv__value">
            <SemanticStatus value={severityKey} statusMap={SECURITY_SEVERITY_MAP} />
          </span>
        </div>
        <div className="sec-expanded-kv">
          <span className="sec-expanded-kv__label">修复 / 处理状态</span>
          <span className="sec-expanded-kv__value">
            <SemanticStatus value={stateKey} statusMap={SECURITY_STATE_MAP} />
          </span>
        </div>
        <div className="sec-expanded-kv">
          <span className="sec-expanded-kv__label">忽略 / 关闭原因</span>
          <span className="sec-expanded-kv__value">{dismissedReason || "无数据"}</span>
        </div>
        <div className="sec-expanded-kv">
          <span className="sec-expanded-kv__label">最近更新时间</span>
          <span className="sec-expanded-kv__value">
            {updatedAt ? <RelativeTime date={updatedAt} /> : "无数据"}
          </span>
        </div>
      </div>

      <div className="sec-expanded-actions">
        <button type="button" className="quiet-button" onClick={() => onOpenDetail(alert)}>
          <Eye size={14} aria-hidden="true" />
          <span>查看完整详情</span>
        </button>
        {alert.html_url ? (
          <a
            href={alert.html_url}
            target="_blank"
            rel="noopener noreferrer"
            className="quiet-button"
          >
            <ExternalLink size={14} aria-hidden="true" />
            <span>在 GitHub 中查看</span>
          </a>
        ) : null}
      </div>
    </div>
  );
}
