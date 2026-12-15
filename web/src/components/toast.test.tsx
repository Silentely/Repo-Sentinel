import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ToastViewport, toast } from "./toast";

describe("ToastViewport", () => {
  beforeEach(() => {
    toast.clear();
  });

  afterEach(() => {
    vi.useRealTimers();
    toast.clear();
  });

  it("支持展示成功/错误通知、悬停暂停与自动消失", () => {
    vi.useFakeTimers();
    render(<ToastViewport />);

    act(() => {
      toast.success("已归档 Issue #12", { durationMs: 3000 });
    });

    const status = screen.getByRole("status");
    expect(status).toHaveTextContent("已归档 Issue #12");

    // 悬停暂停计时
    fireEvent.mouseEnter(status);
    act(() => {
      vi.advanceTimersByTime(5000);
    });
    expect(screen.getByRole("status")).toBeInTheDocument();

    // 移出恢复计时并在到期后自动关闭
    fireEvent.mouseLeave(status);
    act(() => {
      vi.advanceTimersByTime(3100);
    });
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
  });

  it("支持点击撤销动作并自动关闭原通知", async () => {
    const undo = vi.fn(async () => undefined);
    render(<ToastViewport />);

    act(() => {
      toast.success("已忽略 3 条告警", {
        action: { label: "撤销", onClick: undo },
      });
    });

    const undoBtn = screen.getByRole("button", { name: "撤销" });
    await act(async () => {
      fireEvent.click(undoBtn);
    });

    expect(undo).toHaveBeenCalledTimes(1);
    expect(screen.queryByText("已忽略 3 条告警")).not.toBeInTheDocument();
  });

  it("支持手动关闭与最大数量限制", async () => {
    render(<ToastViewport />);

    act(() => {
      toast.info("通知 1");
      toast.info("通知 2");
      toast.info("通知 3");
      toast.info("通知 4");
      toast.info("通知 5");
    });

    // 最多显示 4 条，最旧的通知 1 被挤出
    expect(screen.queryByText("通知 1")).not.toBeInTheDocument();
    expect(screen.getByText("通知 5")).toBeInTheDocument();

    const closeButtons = screen.getAllByRole("button", { name: "关闭通知" });
    await act(async () => {
      fireEvent.click(closeButtons[0]!);
    });
    expect(screen.queryByText("通知 2")).not.toBeInTheDocument();
  });
});
