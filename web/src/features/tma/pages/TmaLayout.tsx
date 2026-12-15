import { useEffect } from "react";
import { Outlet } from "@tanstack/react-router";
import { initTmaSdk, isTelegramWebAppAvailable } from "../lib/tma-sdk";
import "../tma.css";

export function TmaLayout() {
  const isAvailable = isTelegramWebAppAvailable();

  useEffect(() => {
    if (isAvailable) {
      const cleanup = initTmaSdk();
      return cleanup;
    }
  }, [isAvailable]);

  if (!isAvailable) {
    return (
      <div className="tma-fallback">
        <div className="tma-fallback__badge" aria-hidden="true">
          ✈️
        </div>
        <h1 className="tma-fallback__title">请在 Telegram 客户端中打开</h1>
        <p className="tma-fallback__desc">
          Repo-Sentinel Mini App 专为 Telegram 移动端与桌面端设计。请通过 Telegram 机器人的推送通知或快捷菜单打开本应用。
        </p>
        <div className="tma-fallback__tips">
          <p className="tma-fallback__tips-title">💡 提示：</p>
          <ul>
            <li>收到 GitHub 告警推送时点击「查看详情与处置」</li>
            <li>或在 Telegram 对话中点击 Bot 菜单按钮「打开看板」</li>
          </ul>
        </div>
      </div>
    );
  }

  return (
    <div className="tma-shell">
      <main className="tma-main">
        <Outlet />
      </main>
    </div>
  );
}

export default TmaLayout;
