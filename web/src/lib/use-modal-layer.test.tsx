import { act, fireEvent, render, renderHook, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  hasOpenModalLayer,
  resetModalLayerStateForTest,
  useModalLayer,
  useModalLayerPresence,
} from "./use-modal-layer";

function StackedLayer({
  open,
  label,
  locked,
  onClose,
  children,
}: {
  open: boolean;
  label: string;
  locked?: boolean;
  onClose: () => void;
  children?: React.ReactNode;
}) {
  const ref = useModalLayer<HTMLDivElement>({ open, onClose, locked });
  if (!open) return null;
  return (
    <div ref={ref} role="dialog" aria-label={label} tabIndex={-1}>
      <button type="button">{label} 按钮</button>
      {children}
    </div>
  );
}

describe("useModalLayer", () => {
  afterEach(() => {
    resetModalLayerStateForTest();
  });

  it("多层叠加时按 Escape 仅关闭栈顶层，且全部关闭后才恢复背景滚动", () => {
    const onCloseBottom = vi.fn();
    const onCloseTop = vi.fn();

    function Demo() {
      const [bottomOpen, setBottomOpen] = useState(true);
      const [topOpen, setTopOpen] = useState(true);
      return (
        <>
          <StackedLayer
            open={bottomOpen}
            label="底层抽屉"
            onClose={() => {
              onCloseBottom();
              setBottomOpen(false);
            }}
          >
            <StackedLayer
              open={topOpen}
              label="顶层确认框"
              onClose={() => {
                onCloseTop();
                setTopOpen(false);
              }}
            />
          </StackedLayer>
        </>
      );
    }

    render(<Demo />);

    expect(hasOpenModalLayer()).toBe(true);
    expect(document.body.style.overflow).toBe("hidden");
    expect(screen.getByRole("dialog", { name: "底层抽屉" })).toBeInTheDocument();
    expect(screen.getByRole("dialog", { name: "顶层确认框" })).toBeInTheDocument();

    // 第一次按 Escape：只关顶层确认框，底层保持打开且 body 仍锁定滚动
    fireEvent.keyDown(document, { key: "Escape" });
    expect(onCloseTop).toHaveBeenCalledTimes(1);
    expect(onCloseBottom).not.toHaveBeenCalled();
    expect(screen.queryByRole("dialog", { name: "顶层确认框" })).not.toBeInTheDocument();
    expect(screen.getByRole("dialog", { name: "底层抽屉" })).toBeInTheDocument();
    expect(document.body.style.overflow).toBe("hidden");
    expect(hasOpenModalLayer()).toBe(true);

    // 第二次按 Escape：关闭底层抽屉，解除 body 滚动锁
    fireEvent.keyDown(document, { key: "Escape" });
    expect(onCloseBottom).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("dialog", { name: "底层抽屉" })).not.toBeInTheDocument();
    expect(document.body.style.overflow).toBe("");
    expect(hasOpenModalLayer()).toBe(false);
  });

  it("locked 为 true 时阻断 Escape 关闭", () => {
    const onClose = vi.fn();
    render(<StackedLayer open={true} label="锁定弹层" locked={true} onClose={onClose} />);

    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
  });
});

describe("useModalLayerPresence", () => {
  it("退出动画完成前保持模态层激活，完成后再释放", () => {
    const { result, rerender } = renderHook(
      ({ open }: { open: boolean }) => useModalLayerPresence(open),
      { initialProps: { open: false } },
    );
    expect(result.current.active).toBe(false);

    rerender({ open: true });
    expect(result.current.active).toBe(true);

    rerender({ open: false });
    expect(result.current.active).toBe(true);

    act(() => {
      result.current.onExitComplete();
    });
    expect(result.current.active).toBe(false);

    rerender({ open: true });
    expect(result.current.active).toBe(true);
  });
});
