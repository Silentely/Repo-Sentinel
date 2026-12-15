import { X } from "lucide-react";
import { createPortal } from "react-dom";

import { useModalLayer } from "../lib/use-modal-layer";

export interface ShortcutsDialogProps {
  open: boolean;
  onClose: () => void;
}

interface ShortcutGroup {
  title: string;
  items: { keys: string[]; label: string }[];
}

const SHORTCUT_GROUPS: ShortcutGroup[] = [
  {
    title: "全局与面板",
    items: [
      { keys: ["⌘K", "Ctrl+K"], label: "打开 / 关闭全局指令面板" },
      { keys: ["?"], label: "查看键盘快捷键速查" },
      { keys: ["/"], label: "聚焦当前页面搜索框" },
    ],
  },
  {
    title: "快速导航（依次按键）",
    items: [
      { keys: ["G", "D"], label: "跳转到仪表盘" },
      { keys: ["G", "I"], label: "跳转到 Issues" },
      { keys: ["G", "P"], label: "跳转到 Pull Requests" },
      { keys: ["G", "R"], label: "跳转到 Actions" },
      { keys: ["G", "A"], label: "跳转到安全告警" },
      { keys: ["G", "T"], label: "跳转到任务中心" },
      { keys: ["G", "N"], label: "跳转到渠道配置" },
      { keys: ["G", "S"], label: "跳转到设置" },
    ],
  },
  {
    title: "弹层与详情抽屉",
    items: [
      { keys: ["Alt", "↑ / ↓"], label: "切换上一条 / 下一条记录" },
      { keys: ["Esc"], label: "关闭当前顶层弹窗或抽屉" },
    ],
  },
];

export function ShortcutsDialog({ open, onClose }: ShortcutsDialogProps) {
  const panelRef = useModalLayer<HTMLDivElement>({
    open,
    onClose,
    initialFocusSelector: ".shortcuts-dialog__close",
  });

  if (!open || typeof document === "undefined") {
    return null;
  }

  return createPortal(
    <div className="dialog-overlay" onClick={onClose} role="presentation">
      <div
        ref={panelRef}
        className="confirm-dialog shortcuts-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby="shortcuts-dialog-title"
        tabIndex={-1}
        onClick={(event) => event.stopPropagation()}
      >
        <div className="confirm-dialog__header">
          <h2 id="shortcuts-dialog-title">键盘快捷键速查</h2>
          <button
            type="button"
            className="panel-close-btn shortcuts-dialog__close"
            onClick={onClose}
            aria-label="关闭快捷键说明"
          >
            <X size={16} aria-hidden="true" />
          </button>
        </div>

        <div className="shortcuts-dialog__groups">
          {SHORTCUT_GROUPS.map((group) => (
            <section key={group.title} className="shortcuts-dialog__group">
              <h3 className="shortcuts-dialog__group-title">{group.title}</h3>
              <ul className="shortcuts-dialog__list">
                {group.items.map((item) => (
                  <li key={item.label} className="shortcuts-dialog__row">
                    <span>{item.label}</span>
                    <span className="shortcuts-dialog__keys">
                      {item.keys.map((keyLabel) => (
                        <kbd key={keyLabel}>{keyLabel}</kbd>
                      ))}
                    </span>
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </div>
      </div>
    </div>,
    document.body,
  );
}
