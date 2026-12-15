import { lazy, Suspense, useEffect, useRef } from "react";
import {
  createRootRouteWithContext,
  createRoute,
  createRouter,
  lazyRouteComponent,
  Navigate,
  Outlet,
  useNavigate,
} from "@tanstack/react-router";
import type { QueryClient } from "@tanstack/react-query";
import { useQuery, useQueryClient } from "@tanstack/react-query";

import { createAdmin, login, setupStatusQueryOptions } from "../features/auth/api";
import { useSession } from "../features/auth/use-session";
import { EmptyState } from "../components/empty-state";
import { ApiError } from "../lib/api/errors";
import { queryClient } from "../lib/query-client";
import { RootLayout, RouteLoading } from "./root-layout";
import { RouteErrorFallback, RouteNotFoundFallback, RoutePendingFallback } from "./route-fallbacks";

// 全部页面按路由拆分 chunk（含认证链路，其表单校验库体量不小）。
const LoginPage = lazy(() => import("../features/auth/login-page").then((m) => ({ default: m.LoginPage })));
const SetupPage = lazy(() => import("../features/auth/setup-page").then((m) => ({ default: m.SetupPage })));
const ForkSyncPage = lazyRouteComponent(() => import("../features/fork-sync/fork-sync-page"), "ForkSyncPage");
const DashboardPage = lazyRouteComponent(() => import("../features/dashboard/dashboard-page"), "DashboardPage");
const NotifyPage = lazyRouteComponent(() => import("../features/notifications/notifications-page"), "NotificationsPage");
const OutboxPage = lazyRouteComponent(() => import("../features/notifications/outbox-page"), "OutboxPage");
const IssuesPage = lazyRouteComponent(() => import("../features/monitor/list-pages"), "IssuesPage");
const PullRequestsPage = lazyRouteComponent(() => import("../features/monitor/list-pages"), "PullRequestsPage");
const ReposPage = lazyRouteComponent(() => import("../features/monitor/list-pages"), "ReposPage");
const ActionsPage = lazyRouteComponent(() => import("../features/monitor/list-pages"), "ActionsPage");
const SecurityPage = lazyRouteComponent(() => import("../features/monitor/list-pages"), "SecurityPage");
const GitHubPage = lazyRouteComponent(() => import("../features/github-app/github-app-page"), "GitHubAppPage");
const AboutPage = lazyRouteComponent(() => import("../features/monitor/about-page"), "AboutPage");
const SettingsPage = lazyRouteComponent(() => import("../features/settings/settings-page"), "SettingsPage");
const StarredReleasesPage = lazyRouteComponent(() => import("../features/starred-releases/starred-releases-page"), "StarredReleasesPage");
const TasksPage = lazyRouteComponent(() => import("../features/tasks/tasks-page"), "TasksPage");
const WebhookDeliveriesPage = lazyRouteComponent(() => import("../features/webhooks/webhooks-page"), "WebhookDeliveriesPage");
const AIPage = lazyRouteComponent(() => import("../features/ai/ai-page"), "AIPage");

// TMA (Telegram Web Mini App) 独立移动端路由
const TmaLayout = lazyRouteComponent(() => import("../features/tma/pages/TmaLayout"), "TmaLayout");
const TmaDashboardPage = lazyRouteComponent(() => import("../features/tma/pages/TmaDashboardPage"), "TmaDashboardPage");
const TmaEventDetailPage = lazyRouteComponent(() => import("../features/tma/pages/TmaEventDetailPage"), "TmaEventDetailPage");

export interface RouterContext {
  queryClient: QueryClient;
}

const rootRoute = createRootRouteWithContext<RouterContext>()({
  component: () => <Outlet />,
});

const loginRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/login",
  component: LoginRoute,
});

const setupRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/setup",
  component: SetupRoute,
});

// TMA 专属根路由：直接脱离 desktop 的 authenticatedRoute 与 RootLayout
export const tmaLayoutRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/tma",
  component: TmaLayout,
});

export const tmaIndexRoute = createRoute({
  getParentRoute: () => tmaLayoutRoute,
  path: "/",
  component: () => <Navigate to="/tma/dashboard" replace />,
});

export const tmaDashboardRoute = createRoute({
  getParentRoute: () => tmaLayoutRoute,
  path: "/dashboard",
  component: TmaDashboardPage,
});

export const tmaEventDetailRoute = createRoute({
  getParentRoute: () => tmaLayoutRoute,
  path: "/events/$id",
  component: TmaEventDetailPage,
});

const authenticatedRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "_authenticated",
  component: AuthenticatedRoute,
});

const indexRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/",
  component: DashboardPage,
});

const notifyRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/notifications",
  component: NotifyPage,
});

const outboxRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/notifications/outbox",
  component: OutboxPage,
});

const issuesRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/issues",
  component: IssuesPage,
});

const pullRequestsRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/pull-requests",
  component: PullRequestsPage,
});

const reposRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/repos",
  component: ReposPage,
});

const actionsRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/actions",
  component: ActionsPage,
});

const securityRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/security",
  component: SecurityPage,
});

const githubRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/github",
  validateSearch: (search: Record<string, unknown>): { tab?: string } => ({
    tab: typeof search.tab === "string" ? search.tab : undefined,
  }),
  component: GitHubPage,
});

const aboutRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/about",
  component: AboutPage,
});

const settingsRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/settings",
  component: SettingsPage,
});

const forkSyncRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/fork-sync",
  component: ForkSyncPage,
});

const starredReleasesRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/starred-releases",
  component: StarredReleasesPage,
});

const tasksRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/tasks",
  component: TasksPage,
});

const webhookDeliveriesRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/webhooks",
  component: WebhookDeliveriesPage,
});

const aiRoute = createRoute({
  getParentRoute: () => authenticatedRoute,
  path: "/ai",
  component: AIPage,
});

const routeTree = rootRoute.addChildren([
  loginRoute,
  setupRoute,
  tmaLayoutRoute.addChildren([
    tmaIndexRoute,
    tmaDashboardRoute,
    tmaEventDetailRoute,
  ]),
  authenticatedRoute.addChildren([
    indexRoute,
    notifyRoute,
    outboxRoute,
    issuesRoute,
    pullRequestsRoute,
    reposRoute,
    forkSyncRoute,
    actionsRoute,
    securityRoute,
    githubRoute,
    aboutRoute,
    settingsRoute,
    starredReleasesRoute,
    tasksRoute,
    webhookDeliveriesRoute,
    aiRoute,
  ]),
]);

export const router = createRouter({
  routeTree,
  context: { queryClient },
  defaultPreload: "intent",
  scrollRestoration: true,
  defaultErrorComponent: RouteErrorFallback,
  defaultNotFoundComponent: RouteNotFoundFallback,
  defaultPendingComponent: RoutePendingFallback,
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}

function LoginRoute() {
  const navigate = useNavigate();
  const setup = useQuery(setupStatusQueryOptions);

  useEffect(() => {
    if (setup.data?.required) {
      void navigate({ to: "/setup", replace: true });
    }
  }, [navigate, setup.data?.required]);

  return (
    <Suspense fallback={<RouteLoading />}>
      <LoginPage loginAction={login} onAuthenticated={() => void navigate({ to: "/", replace: true })} />
    </Suspense>
  );
}

function SetupRoute() {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const setup = useQuery(setupStatusQueryOptions);
  // 创建成功后失效 setup-status 会立刻回填「无需初始化」，若再按该结果重定向，
  // 会与 onCreated 的跳转竞态、把刚创建管理员的用户顶回登录页。用一次性标记跳过。
  const justCreated = useRef(false);

  useEffect(() => {
    if (setup.data && !setup.data.required && !justCreated.current) {
      void navigate({ to: "/login", replace: true });
    }
  }, [navigate, setup.data]);

  return (
    <Suspense fallback={<RouteLoading />}>
      <SetupPage
        setupAction={createAdmin}
        onCreated={() => {
          justCreated.current = true;
          // 失效 setup-status 缓存：15s staleTime 内浏览器后退会命中旧缓存
          // 「required=true」被重定向回 /setup，再次提交得到后端 not_found。
          void queryClient.invalidateQueries({ queryKey: ["auth", "setup-status"] });
          void navigate({ to: "/", replace: true });
        }}
      />
    </Suspense>
  );
}

function AuthenticatedRoute() {
  const session = useSession();
  if (session.isPending) {
    return <RouteLoading />;
  }
  if (session.isError) {
    // 仅 401 视为登出；网络抖动/实例重启应允许原地重试，避免误踢登录。
    if (session.error instanceof ApiError && session.error.status === 401) {
      return <Navigate to="/login" replace />;
    }
    return (
      <EmptyState
        title="无法连接服务"
        description="网络异常或实例正在重启，登录状态仍然保留，请稍后重试。"
        actionArrow={false}
        action={
          <button type="button" className="primary-button primary-button--inline" onClick={() => void session.refetch()}>
            重新连接
          </button>
        }
      />
    );
  }
  if (!session.data) {
    return <Navigate to="/login" replace />;
  }
  return <RootLayout session={session.data} />;
}
