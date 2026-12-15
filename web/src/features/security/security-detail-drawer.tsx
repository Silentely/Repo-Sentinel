import { Archive, ArchiveRestore, ExternalLink } from "lucide-react";

import { DetailDrawer, SemanticStatus, type DrawerNavigationProps } from "../../components/module";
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

export interface SecurityDetailDrawerProps {
  alert: SecurityAlert | null;
  busy: boolean;
  navigation?: DrawerNavigationProps;
  onClose: () => void;
  onToggleIgnore: (alert: SecurityAlert) => void;
}

export function SecurityDetailDrawer({
  alert,
  busy,
  navigation,
  onClose,
  onToggleIgnore,
}: SecurityDetailDrawerProps) {
  if (!alert) {
    return null;
  }

  const severityKey = normalizeSeverity(alert.severity);
  const stateKey = resolveAlertSemanticState(alert);
  const account = resolveAlertAccount(alert);
  const title = resolveAlertTitle(alert);
  const updatedAt = resolveAlertTimestamp(alert);
  const dismissedReason = (alert.dismissed_reason ?? "").trim();

  return (
    <DetailDrawer
      open={Boolean(alert)}
      ariaLabel={`安全告警 #${alert.alert_number ?? 0} 详情`}
      eyebrow="安全告警详情"
      title={`#${alert.alert_number ?? 0} ${title}`}
      subtitle={alert.repository_full_name || "无数据"}
      navigation={navigation}
      onClose={onClose}
      bodyKey={alert.id}
    >
      <section className="sec-drawer-section">
        <div className="sec-drawer-badges">
          <SemanticStatus value={severityKey} statusMap={SECURITY_SEVERITY_MAP} />
          <SemanticStatus value={alert.alert_kind} statusMap={SECURITY_KIND_MAP} />
          <SemanticStatus value={stateKey} statusMap={SECURITY_STATE_MAP} />
        </div>
        <div className="sec-expanded-actions">
          <button
            type="button"
            className="quiet-button"
            disabled={busy}
            onClick={() => onToggleIgnore(alert)}
          >
            {alert.ignored ? (
              <>
                <ArchiveRestore size={14} aria-hidden="true" />
                <span>恢复本地告警</span>
              </>
            ) : (
              <>
                <Archive size={14} aria-hidden="true" />
                <span>本地忽略</span>
              </>
            )}
          </button>
          {alert.html_url ? (
            <a
              href={alert.html_url}
              target="_blank"
              rel="noopener noreferrer"
              className="primary-button"
            >
              <ExternalLink size={14} aria-hidden="true" />
              <span>在 GitHub 中查看</span>
            </a>
          ) : null}
        </div>
      </section>

      <section className="sec-drawer-section">
        <h3 className="sec-drawer-section__title">受影响范围与规则</h3>
        <div className="sec-drawer-kv-grid">
          <div className="sec-expanded-kv">
            <span className="sec-expanded-kv__label">受影响仓库</span>
            <span className="sec-expanded-kv__value rs-mono">{alert.repository_full_name || "无数据"}</span>
          </div>
          <div className="sec-expanded-kv">
            <span className="sec-expanded-kv__label">所属账户 / 组织</span>
            <span className="sec-expanded-kv__value">{account || "无数据"}</span>
          </div>
          <div className="sec-expanded-kv">
            <span className="sec-expanded-kv__label">规则 / 受影响依赖或文件</span>
            <span className="sec-expanded-kv__value">{title}</span>
          </div>
          <div className="sec-expanded-kv">
            <span className="sec-expanded-kv__label">告警编号</span>
            <span className="sec-expanded-kv__value rs-mono">#{alert.alert_number ?? 0}</span>
          </div>
        </div>
      </section>

      <section className="sec-drawer-section">
        <h3 className="sec-drawer-section__title">状态与修复追踪</h3>
        <div className="sec-drawer-kv-grid">
          <div className="sec-expanded-kv">
            <span className="sec-expanded-kv__label">GitHub 侧状态</span>
            <span className="sec-expanded-kv__value">
              <SemanticStatus value={alert.state || "open"} statusMap={SECURITY_STATE_MAP} />
            </span>
          </div>
          <div className="sec-expanded-kv">
            <span className="sec-expanded-kv__label">本地忽略状态</span>
            <span className="sec-expanded-kv__value">{alert.ignored ? "已本地忽略（不回写 GitHub）" : "正常追踪中"}</span>
          </div>
          <div className="sec-expanded-kv">
            <span className="sec-expanded-kv__label">忽略 / 关闭原因</span>
            <span className="sec-expanded-kv__value">{dismissedReason || "无数据"}</span>
          </div>
          <div className="sec-expanded-kv">
            <span className="sec-expanded-kv__label">源端更新时间</span>
            <span className="sec-expanded-kv__value">
              {updatedAt ? <RelativeTime date={updatedAt} /> : "无数据"}
            </span>
          </div>
          <div className="sec-expanded-kv">
            <span className="sec-expanded-kv__label">首次同步时间</span>
            <span className="sec-expanded-kv__value">
              {alert.created_at ? <RelativeTime date={alert.created_at} /> : "无数据"}
            </span>
          </div>
          <div className="sec-expanded-kv">
            <span className="sec-expanded-kv__label">告警说明 / 补丁建议</span>
            <span className="sec-expanded-kv__value">无数据</span>
          </div>
        </div>
      </section>
    </DetailDrawer>
  );
}
