import {
  Activity,
  Archive,
  Bell,
  FolderGit2,
  GitFork,
  GitPullRequest,
  Info,
  ListChecks,
  ListTodo,
  LogOut,
  Menu,
  Radio,
  Rocket,
  Search,
  Send,
  Settings,
  Shield,
  Sparkles,
  Workflow,
  X,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, Outlet, useNavigate, useRouterState } from "@tanstack/react-router";

import { GithubIcon } from "../components/github-icon";
import { ThemeToggle } from "../components/theme-toggle";
import {
  logout,
  readyStatusQueryOptions,
  type AuthenticationResponse,
} from "../features/auth/api";
import { dashboardQueryOptions, settingsQueryOptions } from "../features/monitor/api";
import { useLiveEventStream } from "../lib/sse-client";
import { useModalLayer } from "../lib/use-modal-layer";
import { CommandPalette, useGlobalHotkeys } from "../components/command-palette";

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

export function RootLayout({ session }: RootLayoutProps) {
  useLiveEventStream();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [loggingOut, setLoggingOut] = useState(false);
  const ready = useQuery(readyStatusQueryOptions);
  const dashboard = useQuery(dashboardQueryOptions);
  const settings = useQuery(settingsQueryOptions);

  // 移动端抽屉导航：≤640px 时侧边栏变为离屏抽屉，由顶栏菜单按钮唤起。
  const [navOpen, setNavOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);

  useGlobalHotkeys({
    onTogglePalette: () => setPaletteOpen((prev) => !prev),
    onNavigate: (path) => navigate({ to: path }),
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

  // 功能模块开关：关闭后侧边栏隐藏对应入口（与 FeatureGuard / 采集门禁一致）。
  const featureIssues = settings.data?.["feature.issues"] !== false;
  const featurePRs = settings.data?.["feature.pull_requests"] !== false;
  const featureActions = settings.data?.["feature.actions"] !== false;
  const featureAlerts = settings.data?.["feature.security_alerts"] !== false;
  const featureStarredReleases = settings.data?.["feature.starred_releases"] !== false;

  // 侧边栏徽章数据
  const stats = dashboard.data;
  const openIssues = featureIssues ? (stats?.open_issues ?? 0) : 0;
  const openPRs = featurePRs ? (stats?.open_pulls ?? 0) : 0;
  const failedActions = featureActions ? (stats?.failed_actions ?? 0) : 0;
  const openSecurity = featureAlerts ? (stats?.open_security ?? 0) : 0;
  const outboxDead = stats?.outbox_dead ?? 0;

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
      <CommandPalette open={paletteOpen} onClose={() => setPaletteOpen(false)} />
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
          <span className="app-nav__label">概览</span>
          <Link to="/" activeProps={{ "aria-current": "page" }} activeOptions={{ exact: true }}>
            <Activity aria-hidden="true" size={17} />
            <span>仪表盘</span>
          </Link>
          <Link to="/repos" activeProps={{ "aria-current": "page" }}>
            <Archive aria-hidden="true" size={17} />
            <span>仓库管理</span>
          </Link>
          <Link to="/fork-sync" activeProps={{ "aria-current": "page" }}>
            <GitFork aria-hidden="true" size={17} />
            <span>上游同步</span>
          </Link>
          <span className="app-nav__label">工作区</span>
          {featureIssues ? (
            <Link to="/issues" activeProps={{ "aria-current": "page" }}>
              <ListTodo aria-hidden="true" size={17} />
              <span>Issues</span>
              {openIssues > 0 && <span className="nav-badge nav-badge--info">{openIssues}</span>}
            </Link>
          ) : null}
          {featurePRs ? (
            <Link to="/pull-requests" activeProps={{ "aria-current": "page" }}>
              <GitPullRequest aria-hidden="true" size={17} />
              <span>Pull Requests</span>
              {openPRs > 0 && <span className="nav-badge nav-badge--success">{openPRs}</span>}
            </Link>
          ) : null}
          {featureActions ? (
            <Link to="/actions" activeProps={{ "aria-current": "page" }}>
              <Workflow aria-hidden="true" size={17} />
              <span>Actions</span>
              {failedActions > 0 && <span className="nav-badge nav-badge--warning">{failedActions}</span>}
            </Link>
          ) : null}
          {featureAlerts ? (
            <Link to="/security" activeProps={{ "aria-current": "page" }}>
              <Shield aria-hidden="true" size={17} />
              <span>安全告警</span>
              {openSecurity > 0 && <span className="nav-badge nav-badge--danger">{openSecurity}</span>}
            </Link>
          ) : null}
          <span className="app-nav__label">通知</span>
          <Link to="/notifications" activeProps={{ "aria-current": "page" }} activeOptions={{ exact: true }}>
            <Bell aria-hidden="true" size={17} />
            <span>渠道配置</span>
          </Link>
          <Link to="/notifications/outbox" activeProps={{ "aria-current": "page" }}>
            <Send aria-hidden="true" size={17} />
            <span>投递记录</span>
            {outboxDead > 0 && <span className="nav-badge nav-badge--warning">{outboxDead}</span>}
          </Link>
          <Link to="/webhooks" activeProps={{ "aria-current": "page" }}>
            <Radio aria-hidden="true" size={17} />
            <span>Webhook 检查</span>
          </Link>
          <Link to="/tasks" activeProps={{ "aria-current": "page" }}>
            <ListChecks aria-hidden="true" size={17} />
            <span>任务中心</span>
          </Link>
          {featureStarredReleases ? (
            <>
              <span className="app-nav__label">追踪</span>
              <Link to="/starred-releases" activeProps={{ "aria-current": "page" }}>
                <Rocket aria-hidden="true" size={17} />
                <span>Star Release</span>
              </Link>
            </>
          ) : null}
          <span className="app-nav__label">系统</span>
          <Link to="/ai" activeProps={{ "aria-current": "page" }}>
            <Sparkles aria-hidden="true" size={17} />
            <span>AI 审查与配置</span>
          </Link>
          <Link to="/github" activeProps={{ "aria-current": "page" }}>
            <FolderGit2 aria-hidden="true" size={17} />
            <span>GitHub App</span>
          </Link>
          <Link to="/settings" activeProps={{ "aria-current": "page" }}>
            <Settings aria-hidden="true" size={17} />
            <span>设置</span>
          </Link>
          <Link to="/about" activeProps={{ "aria-current": "page" }}>
            <Info aria-hidden="true" size={17} />
            <span>关于</span>
          </Link>
        </nav>
      </aside>

      {navOpen && <div className="app-scrim" aria-hidden="true" onClick={closeNav} />}

      <div className="app-main" ref={mainRef}>
        <header className="app-topbar">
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
              <span className="app-topbar__title--desktop">管理控制台</span>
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
            <span className={`health-pill health-pill--${healthState}`} role="status" aria-label={`服务状态：${healthLabel}`}>
              <span className="health-pill__label">{healthLabel}</span>
            </span>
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
        </header>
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
