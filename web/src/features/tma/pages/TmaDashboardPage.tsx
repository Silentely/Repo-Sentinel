import { useEffect, useState } from "react";
import { Link } from "@tanstack/react-router";
import {
  fetchTmaDashboard,
  type TmaDashboardData,
  toggleTmaQuietHours,
} from "../lib/tma-api";
import { tmaHaptics } from "../lib/tma-sdk";
import "../tma.css";

export function TmaDashboardPage() {
  const [dashboard, setDashboard] = useState<TmaDashboardData | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [toastMessage, setToastMessage] = useState<string | null>(null);

  const loadData = (signal?: AbortSignal) => {
    setLoading(true);
    setError(null);
    fetchTmaDashboard(signal)
      .then((data) => {
        setDashboard(data);
        setLoading(false);
      })
      .catch((err) => {
        if (signal?.aborted) return;
        setError(err instanceof Error ? err.message : "获取看板数据失败");
        setLoading(false);
      });
  };

  useEffect(() => {
    const abortCtrl = new AbortController();
    loadData(abortCtrl.signal);
    return () => {
      abortCtrl.abort();
    };
  }, []);

  const handleToggleQuietHours = async () => {
    if (!dashboard) return;
    const nextState = !dashboard.quiet_hours_enabled;
    tmaHaptics.impact("light");

    // Optimistic update
    setDashboard((prev) => (prev ? { ...prev, quiet_hours_enabled: nextState } : prev));

    const abortCtrl = new AbortController();
    try {
      await toggleTmaQuietHours(nextState, abortCtrl.signal);
    } catch {
      // Revert optimistic update
      setDashboard((prev) => (prev ? { ...prev, quiet_hours_enabled: !nextState } : prev));
      tmaHaptics.notification("error");
      setToastMessage("夜间静音设置失败，请重试");
    }
  };

  if (loading) {
    return (
      <div className="tma-center-state">
        <div className="tma-spinner" />
        <p>加载中…</p>
      </div>
    );
  }

  if (error || !dashboard) {
    return (
      <div className="tma-card tma-card--error">
        <p className="tma-alert tma-alert--error" style={{ justifyContent: "center", marginBottom: "1rem" }}>
          {error || "加载数据失败"}
        </p>
        <button type="button" onClick={() => loadData()} className="tma-btn tma-btn--primary">
          重新加载
        </button>
      </div>
    );
  }

  return (
    <div className="tma-stack">
      {/* Header */}
      <header className="tma-header">
        <div>
          <h1 className="tma-title">RepoSentinel</h1>
          <p className="tma-subtitle">移动端告警与监控看板</p>
        </div>
      </header>

      {/* Toast Feedback */}
      {toastMessage && (
        <div className="tma-alert tma-alert--error">
          <span>{toastMessage}</span>
          <button type="button" onClick={() => setToastMessage(null)} className="tma-alert__close" aria-label="关闭提示">
            ×
          </button>
        </div>
      )}

      {/* KPI Cards */}
      <section className="tma-kpi-grid">
        <div className="tma-card tma-card--compact tma-kpi-card">
          <p className="tma-kpi-label">纳管仓库</p>
          <p className="tma-kpi-value">{dashboard.monitored_repos_count}</p>
        </div>

        <div className="tma-card tma-card--compact tma-kpi-card">
          <p className="tma-kpi-label">待办告警</p>
          <p className="tma-kpi-value tma-kpi-value--warning">{dashboard.pending_work_items_count}</p>
        </div>

        <div className="tma-card tma-card--compact tma-kpi-card">
          <p className="tma-kpi-label">Webhook 投递</p>
          <p className="tma-kpi-value tma-kpi-value--success">
            {dashboard.webhook_deliveries_total > 0
              ? `${Math.round(dashboard.webhook_delivery_rate * 100)}%`
              : "0%"}
          </p>
          <p className="tma-kpi-caption">
            {dashboard.webhook_deliveries_success}/{dashboard.webhook_deliveries_total}
          </p>
        </div>
      </section>

      {/* Quiet Hours Switch */}
      <section className="tma-card tma-quiet-row">
        <div>
          <div className="tma-quiet-title">
            <span aria-hidden="true">🌙</span>
            <span>夜间静音 (Quiet Hours)</span>
          </div>
          {dashboard.quiet_hours_start && dashboard.quiet_hours_end && (
            <p className="tma-quiet-window">
              {dashboard.quiet_hours_start} - {dashboard.quiet_hours_end} ({dashboard.quiet_hours_tz || "UTC"})
            </p>
          )}
        </div>

        <button
          type="button"
          role="switch"
          aria-label="夜间静音"
          aria-checked={dashboard.quiet_hours_enabled ? "true" : "false"}
          onClick={handleToggleQuietHours}
          className={`tma-switch${dashboard.quiet_hours_enabled ? " is-on" : ""}`}
        >
          <span className="tma-switch__thumb" />
        </button>
      </section>

      {/* Active Work Items / Events List */}
      <section>
        <h2 className="tma-section-heading">
          待处理事项与活跃告警 ({dashboard.work_items.length})
        </h2>

        {dashboard.work_items.length === 0 ? (
          <div className="tma-card tma-empty-box">
            <p className="tma-empty-emoji" aria-hidden="true">🎉</p>
            <p>暂无待处理告警与待办项</p>
          </div>
        ) : (
          <div className="tma-list">
            {dashboard.work_items.map((item) => (
              <Link
                key={item.id}
                to="/tma/events/$id"
                params={{ id: item.id }}
                className="tma-card tma-card--compact tma-item-link"
              >
                <div className="tma-item-row">
                  <div className="tma-item-main">
                    <div className="tma-meta-line">
                      <span className="tma-item-number">#{item.number}</span>
                      <span className="tma-pill">{item.kind}</span>
                      <span className={`tma-pill${item.state === "open" ? " tma-pill--success" : ""}`}>
                        {item.state}
                      </span>
                    </div>
                    <p className="tma-item-title">{item.title}</p>
                  </div>
                  <span className="tma-chevron" aria-hidden="true">›</span>
                </div>
              </Link>
            ))}
          </div>
        )}
      </section>
    </div>
  );
}

export default TmaDashboardPage;
