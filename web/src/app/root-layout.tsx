import { LogOut, Menu, Search, X } from "lucide-react";
import { LayoutGroup, motion } from "motion/react";
import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, Outlet, useNavigate, useRouterState } from "@tanstack/react-router";

import { GithubIcon } from "../components/github-icon";
import { AnimatedNumber, LiquidGlassSurface } from "../components/motion";
import { ShortcutsDialog } from "../components/shortcuts-dialog";
import { StatusTooltip } from "../components/status-tooltip";
import { ThemeToggle } from "../components/theme-toggle";
import {
  logout,
  readyStatusQueryOptions,
  type AuthenticationResponse,
} from "../features/auth/api";
import { dashboardQueryOptions, settingsQueryOptions } from "../features/monitor/api";
import { SPRINGS } from "../lib/motion";
import { reconnectSSE, useLiveEventStream, useSSEConnectionState } from "../lib/sse-client";
import { useModalLayer } from "../lib/use-modal-layer";
import { CommandPalette, useGlobalHotkeys } from "../components/command-palette";
import {
  getVisibleNavGroups,
  resolveBreadcrumbFor,
  type NavBadgeKey,
  type NavFeatureFlags,
  type NavItemConfig,
} from "./navigation";

export function isNavItemActive(item: NavItemConfig, pathname: string): boolean {
  const normalized = pathname.length > 1 ? pathname.replace(/\/+$/, "") : pathname;
  if (item.exact || item.to === "/") {
    return normalized === item.to;
  }
  return normalized === item.to || normalized.startsWith(`${item.to}/`);
}

export interface RootLayoutProps {
  session: AuthenticationResponse;
}

/** 移动端顶栏标题：侧边栏收起后需要向用户明示当前位置。
 * 与路由树（router.tsx）一一对应，导出供单测锁定，防止路由调整后标题失配。 */
export function mobileTitleFor(pathname: string): string {
  if (pathname.startsWith("/notifications/outbox")) return "投递记录";
  if (pathname.startsWith("/webhooks")) return "Webhook 检查";
  if (pathname.startsWith("/tasks")) return "任务中心";
  if (pathname.startsWith("/notifications")) return "渠道配置";
  if (pathname.startsWith("/fork-sync")) return "上游同步";
  if (pathname.startsWith("/repos")) return "仓库管理";
  if (pathname.startsWith("/issues")) return "Issues";
  if (pathname.startsWith("/pull-requests")) return "Pull Requests";
  if (pathname.startsWith("/actions")) return "Actions";
  if (pathname.startsWith("/security")) return "安全告警";
  if (pathname.startsWith("/github")) return "GitHub App";
  if (pathname.startsWith("/starred-releases")) return "Star Release";
  if (pathname.startsWith("/ai")) return "AI 审查与配置";
  if (pathname.startsWith("/about")) return "关于";
  if (pathname.startsWith("/settings")) return "设置";
  return "仪表盘";
}

/** 浏览器标签页标题：复用移动端标题映射加品牌后缀，避免两套页面名文案漂移。 */
export function pageTitleFor(pathname: string): string {
  return `${mobileTitleFor(pathname)} · RepoSentinel`;
}

const SSE_STATE_LABELS = {
  idle: "待连接",
  connecting: "连接中",
  connected: "已连接",
  reconnecting: "重连中",
  disconnected: "已断开",
} as const;

export function RootLayout({ session }: RootLayoutProps) {
  useLiveEventStream();
  const sseState = useSSEConnectionState();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [loggingOut, setLoggingOut] = useState(false);
  const ready = useQuery(readyStatusQueryOptions);
  const dashboard = useQuery(dashboardQueryOptions);
  const settings = useQuery(settingsQueryOptions);

  // 移动端抽屉导航：≤640px 时侧边栏变为离屏抽屉，由顶栏菜单按钮唤起。
  const [navOpen, setNavOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);

  useGlobalHotkeys({
    onTogglePalette: () => setPaletteOpen((prev) => !prev),
    onNavigate: (path) => navigate({ to: path }),
    onOpenShortcuts: () => setShortcutsOpen(true),
  });
  // 模态层通用行为（滚动锁/Escape/焦点循环/焦点归还）由 useModalLayer 统一承担；
  // 焦点归还显式指向菜单按钮（Safari 桌面版点击按钮不聚焦，activeElement 捕获不可靠）。
  const closeNav = useCallback(() => setNavOpen(false), []);
  const menuButtonRef = useRef<HTMLButtonElement>(null);
  const sidebarRef = useModalLayer<HTMLElement>({
    open: navOpen,
    onClose: closeNav,
    initialFocusSelector: ".app-sidebar__close",
    restoreRef: menuButtonRef,
  });
  const mainRef = useRef<HTMLDivElement>(null);
  const location = useRouterState({ select: (state) => state.location });
  const pathname = location.pathname;
  const hash = location.hash;
  const breadcrumb = useMemo(() => resolveBreadcrumbFor(pathname), [pathname]);

  // 浏览器标签页标题随路由更新：多标签场景下能直接看出当前页面。
  useEffect(() => {
    document.title = pageTitleFor(pathname);
  }, [pathname]);

  // 路由切换时重置滚动位置，避免上一页的下滚距离泄露到新页面导致视觉跳跃
  useEffect(() => {
    if (hash) {
      const el = document.getElementById(hash);
      if (el) {
        el.scrollIntoView();
        return;
      }
    }
    if (mainRef.current) {
      mainRef.current.scrollTop = 0;
    }
    window.scrollTo(0, 0);
  }, [pathname, hash]);

  // 离开当前路由（含浏览器前进/后退）后收起抽屉，避免遮挡新页面。
  const previousPathname = useRef(pathname);
  useEffect(() => {
    if (previousPathname.current !== pathname) {
      previousPathname.current = pathname;
      setNavOpen(false);
    }
  }, [pathname]);

  // 视口变宽超出移动端断点（如横屏、窗口拉伸）时强制收起，解除滚动锁。
  useEffect(() => {
    const media = window.matchMedia("(max-width: 640px)");
    const onChange = (event: MediaQueryListEvent) => {
      if (!event.matches) {
        setNavOpen(false);
      }
    };
    media.addEventListener("change", onChange);
    return () => media.removeEventListener("change", onChange);
  }, []);

  /** 点击导航链接即时收起抽屉；事件委托处理，避免给每个链接重复绑定。 */
  function handleNavClick(event: React.MouseEvent<HTMLElement>) {
    if ((event.target as HTMLElement).closest("a")) {
      setNavOpen(false);
    }
  }

  const healthState = ready.isPending
    ? "warning"
    : ready.isError || ready.data?.status !== "ready"
      ? "error"
      : "ready";
  const healthLabel = healthState === "ready" ? "服务正常" : healthState === "warning" ? "检查中" : "需要关注";

  // 功能模块开关：关闭后侧边栏与命令面板同步隐藏对应入口（与 FeatureGuard / 采集门禁一致）。
  const featureFlags = useMemo<NavFeatureFlags>(
    () => ({
      "feature.issues": settings.data?.["feature.issues"] !== false,
      "feature.pull_requests": settings.data?.["feature.pull_requests"] !== false,
      "feature.actions": settings.data?.["feature.actions"] !== false,
      "feature.security_alerts": settings.data?.["feature.security_alerts"] !== false,
      "feature.starred_releases": settings.data?.["feature.starred_releases"] !== false,
    }),
    [settings.data],
  );

  const visibleNavGroups = useMemo(() => getVisibleNavGroups(featureFlags), [featureFlags]);

  // 侧边栏徽章数据
  const stats = dashboard.data;
  const badgeCounts: Record<NavBadgeKey, number> = {
    open_issues: featureFlags["feature.issues"] ? (stats?.open_issues ?? 0) : 0,
    open_pulls: featureFlags["feature.pull_requests"] ? (stats?.open_pulls ?? 0) : 0,
    failed_actions: featureFlags["feature.actions"] ? (stats?.failed_actions ?? 0) : 0,
    open_security: featureFlags["feature.security_alerts"] ? (stats?.open_security ?? 0) : 0,
    outbox_dead: stats?.outbox_dead ?? 0,
  };

  async function handleLogout() {
    setLoggingOut(true);
    try {
      await logout();
    } catch {
      // Session 无论服务端是否已撤销，都在本地清空，避免把旧凭据留在缓存中。
    } finally {
      queryClient.clear();
      setLoggingOut(false);
      await navigate({ to: "/login", replace: true });
    }
  }

  return (
    <div className="app-shell">
      <CommandPalette
        open={paletteOpen}
        onClose={() => setPaletteOpen(false)}
        featureFlags={featureFlags}
        onOpenShortcuts={() => setShortcutsOpen(true)}
      />
      <ShortcutsDialog open={shortcutsOpen} onClose={() => setShortcutsOpen(false)} />
      <aside
        id="app-sidebar"
        ref={sidebarRef}
        className={`app-sidebar${navOpen ? " is-open" : ""}`}
        // 移动端打开时声明模态语义，读屏用户可感知抽屉为对话框；桌面端为常驻侧边栏不加。
        role={navOpen ? "dialog" : undefined}
        aria-modal={navOpen ? true : undefined}
        aria-label={navOpen ? "导航抽屉" : undefined}
        tabIndex={navOpen ? -1 : undefined}
        onClick={handleNavClick}
      >
        <div className="app-sidebar__header">
          <div className="app-brand">
            <span className="app-brand__mark">RS</span>
            <span>RepoSentinel</span>
          </div>
          {navOpen && (
            <button
              type="button"
              className="app-sidebar__close"
              aria-label="收起导航菜单"
              onClick={closeNav}
            >
              <X aria-hidden="true" size={18} />
            </button>
          )}
        </div>
        <nav className="app-nav" aria-label="主要页面">
          <LayoutGroup id="app-sidebar-nav">
            {visibleNavGroups.map((group) => (
              <Fragment key={group.id}>
                <span className="app-nav__label" data-nav-group={group.id}>
                  {group.label}
                </span>
                {group.items.map((item) => {
                  const Icon = item.icon;
                  const badgeValue = item.badgeKey ? badgeCounts[item.badgeKey] : 0;
                  const active = isNavItemActive(item, pathname);
                  return (
                    <Link
                      key={item.id}
                      to={item.to}
                      activeProps={{ "aria-current": "page" }}
                      activeOptions={{ exact: Boolean(item.exact), includeSearch: false }}
                    >
                      {active ? (
                        <motion.span
                          layoutId="rs-sidebar-active-rail"
                          className="app-nav__active-rail"
                          aria-hidden="true"
                          transition={SPRINGS.snappy}
                        />
                      ) : null}
                      <Icon aria-hidden="true" size={17} />
                      <span>{item.label}</span>
                      {badgeValue > 0 && item.badgeTone ? (
                        <span className={`nav-badge nav-badge--${item.badgeTone}`}>
                          <AnimatedNumber value={badgeValue} />
                        </span>
                      ) : null}
                    </Link>
                  );
                })}
              </Fragment>
            ))}
          </LayoutGroup>
        </nav>
      </aside>

      {navOpen && <div className="app-scrim" aria-hidden="true" onClick={closeNav} />}

      <div className="app-main" ref={mainRef}>
        <LiquidGlassSurface as="header" intensity="subtle" className="app-topbar">
          <div className="app-topbar__lead">
            <button
              ref={menuButtonRef}
              type="button"
              className="app-topbar__menu"
              aria-expanded={navOpen}
              aria-controls="app-sidebar"
              // 与打开/收起语义一致：label 随状态切换，点击在两种状态间切换。
              aria-label={navOpen ? "收起导航菜单" : "打开导航菜单"}
              onClick={() => setNavOpen((prev) => !prev)}
            >
              <Menu aria-hidden="true" size={20} strokeWidth={1.8} />
            </button>
            <p className="app-topbar__title">
              <span className="app-topbar__title--desktop">
                <span className="app-topbar__breadcrumb">
                  <span className="app-topbar__crumb-group">{breadcrumb.groupLabel}</span>
                  <span className="app-topbar__crumb-sep" aria-hidden="true">/</span>
                  <span className="app-topbar__crumb-page">{breadcrumb.pageLabel}</span>
                </span>
              </span>
              <span className="app-topbar__title--mobile">{mobileTitleFor(pathname)}</span>
            </p>
          </div>
          <div className="app-topbar__actions">
            <button
              className="quiet-button quiet-button--compact topbar-palette-btn"
              type="button"
              onClick={() => setPaletteOpen(true)}
              title="全局指令面板 (Cmd+K / Ctrl+K)"
              aria-label="打开全局指令面板"
            >
              <Search aria-hidden="true" size={16} />
              <kbd className="topbar-kbd">⌘K</kbd>
            </button>
            {/* 仓库入口：顶栏 GitHub 图标直达源码/Issue。 */}
            <a
              className="quiet-button quiet-button--compact"
              href="https://github.com/Silentely/Repo-Sentinel"
              target="_blank"
              rel="noopener noreferrer"
              aria-label="GitHub 仓库"
              title="GitHub 仓库"
            >
              <GithubIcon aria-hidden="true" size={16} strokeWidth={1.8} />
            </a>
            <StatusTooltip
              align="right"
              title="系统运行与实时流"
              badge={{
                text: healthLabel,
                variant: healthState === "ready" ? "success" : healthState === "warning" ? "warning" : "danger",
              }}
              rows={[
                { label: "服务就绪", value: healthLabel },
                {
                  label: "实时事件流",
                  value:
                    sseState === "disconnected" ? (
                      <span className="rs-inline-actions">
                        <span>{SSE_STATE_LABELS[sseState]}</span>
                        <button
                          type="button"
                          className="quiet-button quiet-button--compact"
                          onClick={(event) => {
                            event.stopPropagation();
                            reconnectSSE();
                          }}
                        >
                          重新连接
                        </button>
                      </span>
                    ) : (
                      SSE_STATE_LABELS[sseState]
                    ),
                },
                { label: "当前管理员", value: session.admin.username },
              ]}
              alert={
                sseState === "disconnected"
                  ? { type: "warning", message: "实时事件流已断开，可点击重连或刷新页面。" }
                  : undefined
              }
              hint="点击可固定卡片，按 Esc 关闭"
            >
              <span
                className={`health-pill health-pill--${healthState}`}
                role="status"
                aria-label={`服务状态：${healthLabel}`}
                tabIndex={0}
              >
                <span className="health-pill__label">{healthLabel}</span>
              </span>
            </StatusTooltip>
            <ThemeToggle />
            <span className="topbar-admin" title={`管理员 ${session.admin.username}`}>
              {session.admin.username}
            </span>
            <button
              className="quiet-button"
              type="button"
              aria-label={loggingOut ? "正在退出" : "退出登录"}
              onClick={handleLogout}
              disabled={loggingOut}
            >
              <LogOut aria-hidden="true" size={16} />
              <span className="quiet-button__label">{loggingOut ? "退出中…" : "退出"}</span>
            </button>
          </div>
        </LiquidGlassSurface>
        <main className="app-content">
          <Outlet />
          <footer className="app-footer" aria-label="页脚信息">
            <p className="app-footer__text">
              <span>RepoSentinel</span>
              <span className="app-footer__dot">·</span>
              <span>自托管 GitHub 仓库值守平台</span>
            </p>
          </footer>
        </main>
      </div>
    </div>
  );
}

export function RouteLoading() {
  return (
    <main className="auth-shell" aria-busy="true">
      <section className="auth-card">
        <p className="eyebrow">RepoSentinel</p>
        <h1>正在确认 Session…</h1>
      </section>
    </main>
  );
}
