import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { resetModalLayerStateForTest } from "../lib/use-modal-layer";
import { ConfirmDialog } from "./confirm-dialog";

describe("ConfirmDialog", () => {
  afterEach(() => {
    resetModalLayerStateForTest();
  });

  it("danger 模式下默认将焦点落在安全的取消按钮，并通过 Portal 挂载到 document.body", () => {
    const { container } = render(
      <ConfirmDialog
        open={true}
        title="删除仓库"
        message="确认要删除吗？"
        confirmLabel="确认删除"
        danger
        onConfirm={vi.fn()}
        onCancel={vi.fn()}
      />,
    );

    // Portal 挂载在 body 而非容器子树内
    expect(container.firstChild).toBeNull();
    const dialog = screen.getByRole("dialog", { name: "删除仓库" });
    expect(dialog).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "取消" })).toHaveFocus();
  });

  it("异步 onConfirm 执行期间锁定所有关闭路径，失败时内嵌显示错误并保持打开", async () => {
    let rejectFn!: (err: Error) => void;
    const onConfirm = vi.fn(
      () =>
        new Promise<void>((_resolve, reject) => {
          rejectFn = reject;
        }),
    );
    const onCancel = vi.fn();

    render(
      <ConfirmDialog
        open={true}
        title="彻底删除"
        message="不可恢复"
        confirmLabel="删除"
        busyLabel="删除中…"
        danger
        onConfirm={onConfirm}
        onCancel={onCancel}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "删除" }));

    // 处于 submitting 态：按钮禁用并展示 busyLabel，Esc / 遮罩 / × 均被锁死
    expect(screen.getByRole("button", { name: "删除中…" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "取消" })).toBeDisabled();
    fireEvent.keyDown(document, { key: "Escape" });
    fireEvent.click(document.querySelector(".dialog-overlay") as HTMLElement);
    expect(onCancel).not.toHaveBeenCalled();

    // 异步拒绝：停留在弹窗内展示错误提示，允许用户重试或取消
    rejectFn(new Error("权限不足，拒绝删除"));
    expect(await screen.findByText("权限不足，拒绝删除")).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "删除" })).toBeEnabled();
    });
  });

  it("requireConfirmText 启用时仅精确匹配后才允许点击确认", () => {
    const onConfirm = vi.fn();
    render(
      <ConfirmDialog
        open={true}
        title="危险操作"
        message="需二次确认名称"
        confirmLabel="确认执行"
        requireConfirmText="octocat/hello"
        danger
        onConfirm={onConfirm}
        onCancel={vi.fn()}
      />,
    );

    const confirmBtn = screen.getByRole("button", { name: "确认执行" });
    expect(confirmBtn).toBeDisabled();

    const input = screen.getByPlaceholderText("octocat/hello");
    fireEvent.change(input, { target: { value: "octocat/hell" } });
    expect(confirmBtn).toBeDisabled();

    fireEvent.change(input, { target: { value: "octocat/hello" } });
    expect(confirmBtn).toBeEnabled();
    fireEvent.click(confirmBtn);
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });
});
