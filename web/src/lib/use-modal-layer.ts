import { useCallback, useEffect, useRef, useState, type RefObject } from "react";

/** 模态层内可聚焦元素选择器：焦点循环共用单一来源，新增模态层不再复制。 */
export const MODAL_FOCUSABLE_SELECTOR =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

interface ModalLayerEntry {
  id: symbol;
  panel: HTMLElement | null;
}

const modalStack: ModalLayerEntry[] = [];
let scrollLockCount = 0;
let savedBodyOverflow = "";
let savedBodyPaddingRight = "";

function acquireScrollLock() {
  if (typeof document === "undefined") return;
  if (scrollLockCount === 0) {
    savedBodyOverflow = document.body.style.overflow;
    savedBodyPaddingRight = document.body.style.paddingRight;
    const clientWidth = document.documentElement.clientWidth;
    const scrollbarWidth =
      typeof window !== "undefined" && clientWidth > 0
        ? window.innerWidth - clientWidth
        : 0;
    document.body.style.overflow = "hidden";
    if (scrollbarWidth > 0 && scrollbarWidth <= 40) {
      const currentPadding = Number.parseFloat(
        window.getComputedStyle(document.body).paddingRight || "0",
      );
      document.body.style.paddingRight = `${currentPadding + scrollbarWidth}px`;
    }
  }
  scrollLockCount += 1;
}

function releaseScrollLock() {
  if (typeof document === "undefined" || scrollLockCount === 0) return;
  scrollLockCount -= 1;
  if (scrollLockCount === 0) {
    document.body.style.overflow = savedBodyOverflow;
    document.body.style.paddingRight = savedBodyPaddingRight;
    savedBodyOverflow = "";
    savedBodyPaddingRight = "";
  }
}

function isTopmostLayer(id: symbol): boolean {
  const self = modalStack.find((entry) => entry.id === id);
  if (!self) return false;
  // 若有其他活跃模态层嵌套在当前层容器内部（同渲染树子效应先挂），当前层不视作栈顶。
  const hasDescendant = modalStack.some(
    (other) =>
      other.id !== id &&
      self.panel &&
      other.panel &&
      self.panel !== other.panel &&
      self.panel.contains(other.panel),
  );
  if (hasDescendant) return false;

  // 在所有没有子级模态层的活跃层中，最后入栈的才是栈顶。
  for (let i = modalStack.length - 1; i >= 0; i -= 1) {
    const candidate = modalStack[i];
    if (!candidate) continue;
    const candidateHasChild = modalStack.some(
      (other) =>
        other.id !== candidate.id &&
        candidate.panel &&
        other.panel &&
        candidate.panel !== other.panel &&
        candidate.panel.contains(other.panel),
    );
    if (!candidateHasChild) {
      return candidate.id === id;
    }
  }
  return false;
}

/** 是否存在至少一个打开的模态层（供全局单键快捷键抑制穿透误触）。 */
export function hasOpenModalLayer(): boolean {
  return modalStack.length > 0;
}

/** 仅供测试清理遗留模态栈与滚动锁计数。 */
export function resetModalLayerStateForTest(): void {
  modalStack.length = 0;
  scrollLockCount = 0;
  if (typeof document !== "undefined") {
    document.body.style.overflow = "";
    document.body.style.paddingRight = "";
  }
  savedBodyOverflow = "";
  savedBodyPaddingRight = "";
}

/**
 * 模态层通用行为（确认对话框 / 详情抽屉 / 命令面板 / 移动端导航抽屉共用）：
 * - 全局 LIFO 栈管理：多层叠加时仅栈顶模态层响应 Escape 与 Tab 焦点循环，防止按键穿透双关；
 * - 引用计数滚动锁：仅首层锁定、末层恢复背景滚动，并自动补偿滚动条宽度避免布局抖动；
 * - 支持 locked 态（如异步提交中阻止 Escape 关闭）；
 * - 打开时焦点移入容器，关闭后安全归还打开前焦点元素。
 */
export function useModalLayer<T extends HTMLElement>({
  open,
  onClose,
  initialFocusSelector,
  restoreRef,
  locked = false,
}: {
  open: boolean;
  onClose: () => void;
  initialFocusSelector?: string;
  /**
   * 关闭时优先归还焦点的元素 ref（如唤出按钮）。
   * 缺省归还「打开瞬间的焦点元素」（Safari 桌面版点击按钮不聚焦，
   * 唤出方希望确定性归还时显式传入）。
   */
  restoreRef?: RefObject<HTMLElement | null>;
  /** 锁定状态下禁用 Escape 关闭（如表单提交/不可取消异步操作中）。 */
  locked?: boolean;
}): RefObject<T | null> {
  const containerRef = useRef<T>(null);
  const triggerRef = useRef<HTMLElement | null>(null);
  const onCloseRef = useRef(onClose);
  const lockedRef = useRef(locked);

  useEffect(() => {
    onCloseRef.current = onClose;
  }, [onClose]);

  useEffect(() => {
    lockedRef.current = locked;
  }, [locked]);

  useEffect(() => {
    if (!open) {
      return;
    }

    const layerId = Symbol("modal-layer");
    const panel = containerRef.current;
    modalStack.push({ id: layerId, panel });
    acquireScrollLock();

    const currentActive = document.activeElement as HTMLElement | null;
    triggerRef.current = currentActive;
    const targetToRestore = restoreRef?.current ?? currentActive;
    const initial = initialFocusSelector
      ? panel?.querySelector<HTMLElement>(initialFocusSelector)
      : null;
    (initial ?? panel)?.focus();

    const onKeyDown = (event: KeyboardEvent) => {
      if (!isTopmostLayer(layerId)) {
        return;
      }

      if (event.key === "Escape") {
        if (lockedRef.current) {
          event.preventDefault();
          return;
        }
        event.preventDefault();
        onCloseRef.current();
        return;
      }

      if (event.key !== "Tab" || !panel) {
        return;
      }
      const focusables = panel.querySelectorAll<HTMLElement>(MODAL_FOCUSABLE_SELECTOR);
      if (focusables.length === 0) {
        event.preventDefault();
        panel.focus();
        return;
      }
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      if (!first || !last) {
        return;
      }
      const active = document.activeElement;
      if (event.shiftKey && (active === first || !panel.contains(active))) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && (active === last || !panel.contains(active))) {
        event.preventDefault();
        first.focus();
      }
    };

    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      const idx = modalStack.findIndex((entry) => entry.id === layerId);
      if (idx >= 0) {
        modalStack.splice(idx, 1);
      }
      releaseScrollLock();
      if (targetToRestore && targetToRestore.isConnected) {
        targetToRestore.focus();
      }
    };
  }, [open, initialFocusSelector, restoreRef]);

  return containerRef;
}


/**
 * AnimatePresence 退出期间保持模态层激活（焦点循环、滚动锁、Escape 抑制），
 * 直到退出动画完成后再释放，避免视觉上仍停留的浮层提前失去模态语义。
 * 将 active 传给 useModalLayer，并把 onExitComplete 传给 AnimatePresence。
 */
export function useModalLayerPresence(open: boolean): {
  active: boolean;
  onExitComplete: () => void;
} {
  const [held, setHeld] = useState(open);
  const active = open || held;

  useEffect(() => {
    if (open) {
      setHeld(true);
    }
  }, [open]);

  const onExitComplete = useCallback(() => {
    if (!open) {
      setHeld(false);
    }
  }, [open]);

  return { active, onExitComplete };
}
