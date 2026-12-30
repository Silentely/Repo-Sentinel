import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import type { AuthenticationResponse } from "../features/auth/api";

// 抽屉交互与真实路由解耦：链接渲染为普通锚点，路径固定为 "/"。
vi.mock("@tanstack/react-router", () => ({
  Link: ({
    to,
    children,
    activeOptions,
  }: {
    to: string;
    children?: ReactNode;
    activeOptions?: { exact?: boolean; includeSearch?: boolean };
  }) => (
    <a
      href={to}
      data-include-search={activeOptions?.includeSearch === undefined ? "" : String(activeOptions.includeSearch)}
      onClick={(event) => {
        // jsdom 不实现页面跳转，静默默认行为避免控制台噪音。
        event.preventDefault();
      }}
    >
      {children}
    </a>
  ),
  Outlet: () => null,
  useNavigate: () => vi.fn(async () => undefined),
  useRouterState: ({
    select,
  }: {
    select: (state: { location: { pathname: string } }) => string;
  }) => select({ location: { pathname: "/" } }),
}));

// 查询保持 pending：测试聚焦抽屉行为，避免异步回填干扰断言。
// vi.mock 工厂会被提升，queryFn 必须内联，不能引用模块级变量。
vi.mock("../features/auth/api", () => ({
  logout: vi.fn(async () => undefined),
  readyStatusQueryOptions: {
    queryKey: ["test", "ready"],
    queryFn: () => new Promise<never>(() => undefined),
  },
}));

vi.mock("../features/monitor/api", () => ({
  dashboardQueryOptions: {
    queryKey: ["test", "dashboard"],
    queryFn: () => new Promise<never>(() => undefined),
  },
  settingsQueryOptions: {
    queryKey: ["test", "settings"],
    queryFn: () => new Promise<never>(() => undefined),
  },
}));

import { RootLayout, isNavItemActive, mobileTitleFor, pageTitleFor } from "./root-layout";
import { NAV_GROUPS } from "./navigation";

const session: AuthenticationResponse = {
  admin: { id: "admin-1", username: "admin" },
  session: { id: "session-1", expires_at: "2099-01-01T00:00:00Z" },
};

function renderLayout() {
  const queryClient = new QueryClient();
  return render(
    <QueryClientProvider client={queryClient}>
      <RootLayout session={session} />
    </QueryClientProvider>,
  );
}

describe("应用外壳布局", () => {
  it("侧边栏不再展示版本号", () => {
    renderLayout();
    // 版本号曾固定在侧边栏左下角；移除后侧栏内不应再出现版本元素。
    expect(document.querySelector(".app-sidebar__version")).toBeNull();
    expect(document.querySelector(".app-sidebar")?.textContent).not.toContain("v");
  });
  it("渲染结构化顶栏面包屑与健康状态遥测卡片", async () => {
    const user = userEvent.setup();
    renderLayout();

    const breadcrumb = document.querySelector(".app-topbar__breadcrumb");
    expect(breadcrumb?.textContent).toContain("概览");
    expect(breadcrumb?.textContent).toContain("仪表盘");

    const healthPill = screen.getByRole("status", { name: /服务状态：/ });
    await user.click(healthPill);

    const tooltip = await screen.findByRole("tooltip");
    expect(tooltip.textContent).toContain("系统运行与实时流");
    expect(tooltip.textContent).toContain("实时事件流");
    expect(tooltip.textContent).toContain("admin");
  });

  it("按 ? 键打开快捷键速查弹窗，Esc 可关闭", async () => {
    const user = userEvent.setup();
    renderLayout();

    await user.keyboard("?");
    expect(await screen.findByRole("dialog", { name: "键盘快捷键速查" })).toBeInTheDocument();

    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "键盘快捷键速查" })).toBeNull();
  });
});

describe("移动端抽屉导航", () => {
  it("默认收起，点击菜单按钮展开抽屉并锁定背景滚动", async () => {
    const user = userEvent.setup();
    renderLayout();

    const menu = screen.getByRole("button", { name: "打开导航菜单" });
    const sidebar = document.getElementById("app-sidebar");
    expect(menu).toHaveAttribute("aria-expanded", "false");
    expect(menu).toHaveAttribute("aria-controls", "app-sidebar");
    expect(sidebar?.className).not.toContain("is-open");

    await user.click(menu);

    expect(menu).toHaveAttribute("aria-expanded", "true");
    expect(sidebar?.className).toContain("is-open");
    expect(document.body.style.overflow).toBe("hidden");
    // 打开后焦点进入抽屉内关闭按钮（菜单按钮与关闭按钮同名「收起导航菜单」，按元素限定）。
    const closeButton = sidebar?.querySelector<HTMLButtonElement>(".app-sidebar__close");
    expect(closeButton).toHaveFocus();
  });

  it("顶栏提供 GitHub 仓库入口", () => {
    renderLayout();
    const link = screen.getByRole("link", { name: "GitHub 仓库" });
    expect(link).toHaveAttribute("href", "https://github.com/Silentely/Repo-Sentinel");
    expect(link).toHaveAttribute("target", "_blank");
  });

  it("抽屉内按四大语义分组展示全部 16 个导航入口", () => {
    renderLayout();
    const labels = Array.from(document.querySelectorAll(".app-nav__label")).map((el) =>
      el.textContent?.trim(),
    );
    expect(labels).toEqual(["概览", "工作区", "自动化与运维", "系统"]);

    for (const name of [
      "仪表盘",
      "仓库管理",
      "上游同步",
      "Issues",
      "Pull Requests",
      "Actions",
      "安全告警",
      "任务中心",
      "AI 审查与配置",
      "Star Release",
      "渠道配置",
      "投递记录",
      "Webhook 检查",
      "GitHub App",
      "设置",
      "关于",
    ]) {
      expect(screen.getByRole("link", { name })).toBeInTheDocument();
    }
  });

  it("点击导航链接后收起抽屉、解锁滚动，焦点回到菜单按钮", async () => {
    const user = userEvent.setup();
    renderLayout();
    const menu = screen.getByRole("button", { name: "打开导航菜单" });
    await user.click(menu);

    await user.click(screen.getByRole("link", { name: "仓库管理" }));

    const sidebar = document.getElementById("app-sidebar");
    expect(sidebar?.className).not.toContain("is-open");
    expect(document.body.style.overflow).toBe("");
    expect(menu).toHaveFocus();
    expect(menu).toHaveAttribute("aria-expanded", "false");
  });

  it("Escape 关闭抽屉", async () => {
    const user = userEvent.setup();
    renderLayout();
    await user.click(screen.getByRole("button", { name: "打开导航菜单" }));
    expect(document.getElementById("app-sidebar")?.className).toContain("is-open");

    await user.keyboard("{Escape}");

    expect(document.getElementById("app-sidebar")?.className).not.toContain("is-open");
    expect(document.body.style.overflow).toBe("");
  });

  it("点击遮罩关闭抽屉", async () => {
    const user = userEvent.setup();
    const { container } = renderLayout();
    await user.click(screen.getByRole("button", { name: "打开导航菜单" }));

    const scrim = container.querySelector(".app-scrim");
    expect(scrim).not.toBeNull();
    await user.click(scrim as HTMLElement);

    expect(document.getElementById("app-sidebar")?.className).not.toContain("is-open");
  });

  it("点击抽屉内关闭按钮收起抽屉", async () => {
    const user = userEvent.setup();
    renderLayout();
    await user.click(screen.getByRole("button", { name: "打开导航菜单" }));

    // 点抽屉内关闭按钮收起（菜单按钮与关闭按钮同名「收起导航菜单」，按元素限定）。
    const sidebar = document.getElementById("app-sidebar");
    await user.click(sidebar?.querySelector<HTMLButtonElement>(".app-sidebar__close") as HTMLButtonElement);

    expect(document.getElementById("app-sidebar")?.className).not.toContain("is-open");
    expect(screen.getByRole("button", { name: "打开导航菜单" })).toHaveFocus();
  });
});

describe("移动端顶栏标题 mobileTitleFor", () => {
  it("路由前缀映射到中文标题，且与侧栏导航文案一致", () => {
    const cases: [string, string][] = [
      ["/", "仪表盘"],
      ["/repos", "仓库管理"],
      ["/fork-sync", "上游同步"],
      ["/issues", "Issues"],
      ["/pull-requests", "Pull Requests"],
      ["/actions", "Actions"],
      ["/security", "安全告警"],
      ["/notifications", "渠道配置"],
      ["/notifications/outbox", "投递记录"],
      ["/webhooks", "Webhook 检查"],
      ["/tasks", "任务中心"],
      ["/ai", "AI 审查与配置"],
      ["/github", "GitHub App"],
      ["/starred-releases", "Star Release"],
      ["/about", "关于"],
      ["/settings", "设置"],
    ];
    for (const [path, expected] of cases) {
      expect(mobileTitleFor(path)).toBe(expected);
    }
  });

  it("子路由继承父级标题：渠道配置子页不被误判为投递记录以外", () => {
    // outbox 必须优先于 /notifications 前缀判定（顺序敏感回归）。
    expect(mobileTitleFor("/notifications/outbox")).toBe("投递记录");
    expect(mobileTitleFor("/notifications/outbox?status=dead")).toBe("投递记录");
    expect(mobileTitleFor("/notifications")).toBe("渠道配置");
    expect(mobileTitleFor("/repos/archive")).toBe("仓库管理");
  });

  it("未知路径回退「仪表盘」", () => {
    expect(mobileTitleFor("/no-such-page")).toBe("仪表盘");
  });
});

describe("浏览器标签页标题 pageTitleFor", () => {
  it("复用移动端标题并追加品牌后缀", () => {
    expect(pageTitleFor("/")).toBe("仪表盘 · RepoSentinel");
    expect(pageTitleFor("/notifications/outbox")).toBe("投递记录 · RepoSentinel");
    expect(pageTitleFor("/settings")).toBe("设置 · RepoSentinel");
  });

  it("渲染壳层后按当前路由更新 document.title", () => {
    renderLayout();
    expect(document.title).toBe("仪表盘 · RepoSentinel");
  });

  it("侧栏链接忽略查询参数匹配并统一路径归一化", () => {
    renderLayout();
    const links = Array.from(document.querySelectorAll(".app-nav a"));
    expect(links.length).toBeGreaterThan(0);
    for (const link of links) {
      expect(link).toHaveAttribute("data-include-search", "false");
    }

    const notifications = NAV_GROUPS.flatMap((g) => g.items).find((item) => item.to === "/notifications");
    const repos = NAV_GROUPS.flatMap((g) => g.items).find((item) => item.to === "/repos");
    expect(notifications).toBeDefined();
    expect(repos).toBeDefined();
    expect(isNavItemActive(notifications!, "/notifications")).toBe(true);
    expect(isNavItemActive(notifications!, "/notifications/")).toBe(true);
    expect(isNavItemActive(notifications!, "/notifications/outbox")).toBe(false);
    expect(isNavItemActive(repos!, "/repos")).toBe(true);
    expect(isNavItemActive(repos!, "/repos/")).toBe(true);
    expect(isNavItemActive(repos!, "/repos/archive")).toBe(true);
  });
});
