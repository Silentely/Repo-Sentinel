import {
  AlertTriangle,
  ArrowRight,
  Check,
  RefreshCw,
  Search,
  X,
} from "lucide-react";
import React, { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { getVisibleNavGroups, type NavFeatureFlags } from "../app/navigation";
import { reconcileAll, retryAllDeadOutbox } from "../features/monitor/api";
import { useModalLayer } from "../lib/use-modal-layer";

export interface CommandPaletteProps {
  open: boolean;
  onClose: () => void;
  featureFlags?: NavFeatureFlags;
}

interface PaletteAction {
  id: string;
  category: string;
  title: string;
  subtitle?: string;
  shortcut?: string;
  destructive?: boolean;
  confirmPrompt?: string;
  icon?: React.ReactNode;
  perform: () => void | Promise<void>;
}

export function CommandPalette({ open, onClose, featureFlags }: CommandPaletteProps) {
  const navigate = useNavigate();
  const [query, setQuery] = useState("");
  const [selectedIndex, setSelectedIndex] = useState(0);
  const [pendingAction, setPendingAction] = useState<PaletteAction | null>(null);
  const [actionLoading, setActionLoading] = useState(false);
  const [actionSuccess, setActionSuccess] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const successTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (successTimerRef.current) {
        clearTimeout(successTimerRef.current);
      }
    };
  }, []);

  const containerRef = useModalLayer<HTMLDivElement>({
    open,
    onClose: () => {
      if (pendingAction) {
        setPendingAction(null);
        return;
      }
      onClose();
    },
    initialFocusSelector: ".command-palette-input",
  });

  // 重置状态
  useEffect(() => {
    if (open) {
      setQuery("");
      setSelectedIndex(0);
      setPendingAction(null);
      setActionLoading(false);
      setActionSuccess(null);
      setActionError(null);
    }
  }, [open]);

  const actions = useMemo<PaletteAction[]>(() => {
    const navActions: PaletteAction[] = getVisibleNavGroups(featureFlags).flatMap((group) =>
      group.items.map((item) => {
        const Icon = item.icon;
        return {
          id: item.id,
          category: group.label,
          title: item.label,
          subtitle: item.subtitle,
          shortcut: item.shortcut,
          icon: <Icon size={16} />,
          perform: () => {
            navigate({ to: item.to });
            onClose();
          },
        };
      }),
    );

    return [
      ...navActions,
      {
        id: "act-reconcile-all",
        category: "危险动作",
        title: "强制全量对账",
        subtitle: "对所有活跃仓库立即发起全量对账拉取",
        destructive: true,
        confirmPrompt:
          "该操作将对所有活跃仓库触发并发全量同步，可能消耗较多 GitHub API 配额。确定继续吗？",
        icon: <RefreshCw size={16} />,
        perform: async () => {
          await reconcileAll();
        },
      },
      {
        id: "act-retry-dead",
        category: "危险动作",
        title: "重试全部死信投递",
        subtitle: "将所有处于 dead 失败状态的通知投递恢复为待重发",
        destructive: true,
        confirmPrompt: "确定要重试所有处于死信（dead）状态的投递消息吗？",
        icon: <RefreshCw size={16} />,
        perform: async () => {
          await retryAllDeadOutbox();
        },
      },
    ];
  }, [featureFlags, navigate, onClose]);

  const filteredActions = useMemo(() => {
    if (!query.trim()) return actions;
    const lower = query.trim().toLowerCase();
    return actions.filter(
      (a) =>
        a.title.toLowerCase().includes(lower) ||
        (a.subtitle && a.subtitle.toLowerCase().includes(lower)) ||
        a.category.toLowerCase().includes(lower),
    );
  }, [actions, query]);

  const groupedFilteredActions = useMemo(() => {
    const groups: { category: string; items: { action: PaletteAction; index: number }[] }[] = [];
    const byCategory = new Map<string, { action: PaletteAction; index: number }[]>();
    filteredActions.forEach((action, index) => {
      let bucket = byCategory.get(action.category);
      if (!bucket) {
        bucket = [];
        byCategory.set(action.category, bucket);
        groups.push({ category: action.category, items: bucket });
      }
      bucket.push({ action, index });
    });
    return groups;
  }, [filteredActions]);

  useEffect(() => {
    setSelectedIndex(0);
  }, [query]);

  const handleSelect = (action: PaletteAction) => {
    if (action.destructive) {
      setPendingAction(action);
      setActionError(null);
      setActionSuccess(null);
      return;
    }
    // 非危险动作直接执行；await 才能捕获异步拒绝（如路由跳转失败）。
    void (async () => {
      try {
        await action.perform();
      } catch (err) {
        console.error("Failed to perform palette action:", err);
      }
    })();
  };

  const handleConfirmAction = async () => {
    if (!pendingAction) return;
    setActionLoading(true);
    setActionError(null);
    try {
      await pendingAction.perform();
      setActionSuccess("操作执行成功");
      if (successTimerRef.current) clearTimeout(successTimerRef.current);
      successTimerRef.current = setTimeout(() => {
        setPendingAction(null);
        onClose();
      }, 700);
    } catch (err: unknown) {
      setActionError(err instanceof Error ? err.message : "执行失败");
    } finally {
      setActionLoading(false);
    }
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (pendingAction) {
      if (e.key === "Enter" && !actionLoading) {
        e.preventDefault();
        handleConfirmAction();
      } else if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setPendingAction(null);
      }
      return;
    }

    if (e.key === "ArrowDown") {
      e.preventDefault();
      setSelectedIndex((prev) => (prev + 1) % Math.max(1, filteredActions.length));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setSelectedIndex((prev) => (prev - 1 + filteredActions.length) % Math.max(1, filteredActions.length));
    } else if (e.key === "Enter") {
      e.preventDefault();
      const current = filteredActions[selectedIndex];
      if (current) {
        handleSelect(current);
      }
    }
  };

  if (!open) return null;

  // 危险动作确认态下点遮罩等同「取消确认」，避免绕过二次确认直接丢弃待执行动作。
  const handleOverlayClick = () => {
    if (pendingAction) {
      setPendingAction(null);
      return;
    }
    onClose();
  };

  return (
    <div className="dialog-overlay command-palette-overlay" onClick={handleOverlayClick}>
      <div
        ref={containerRef}
        className="command-palette-dialog"
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-label="全局指令面板"
        onClick={(e) => e.stopPropagation()}
        onKeyDown={handleKeyDown}
      >
        {pendingAction ? (
          <div className="command-palette-confirm">
            <div className="command-palette-confirm__header">
              <AlertTriangle className="text-warning" size={24} />
              <h3>二次确认危险操作</h3>
            </div>
            <p className="command-palette-confirm__body">
              {pendingAction.confirmPrompt || "确定要执行此操作吗？"}
            </p>
            {actionError && <div className="command-palette-error">{actionError}</div>}
            {actionSuccess && (
              <div className="command-palette-success">
                <Check size={16} /> {actionSuccess}
              </div>
            )}
            <div className="command-palette-confirm__actions">
              <button
                type="button"
                className="quiet-button"
                onClick={() => setPendingAction(null)}
                disabled={actionLoading}
              >
                取消
              </button>
              <button
                type="button"
                className="primary-button primary-button--danger"
                onClick={handleConfirmAction}
                disabled={actionLoading}
              >
                {actionLoading ? "执行中…" : "确认执行"}
              </button>
            </div>
          </div>
        ) : (
          <>
            <div className="command-palette-header">
              <Search className="command-palette-search-icon" size={18} />
              <input
                type="text"
                className="command-palette-input"
                placeholder="输入指令或搜索… (↑↓ 选择，Enter 执行，Esc 关闭)"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                autoFocus
              />
              <button
                type="button"
                className="command-palette-close"
                onClick={onClose}
                aria-label="关闭指令面板"
              >
                <X size={18} />
              </button>
            </div>

            <div className="command-palette-list">
              {groupedFilteredActions.length === 0 ? (
                <div className="command-palette-empty">没有匹配的指令</div>
              ) : (
                groupedFilteredActions.map((group) => (
                  <div key={group.category} className="command-palette-group" data-palette-group={group.category}>
                    <div className="command-palette-group__label">{group.category}</div>
                    {group.items.map(({ action, index }) => {
                      const isSelected = index === selectedIndex;
                      return (
                        <div
                          key={action.id}
                          className={`command-palette-item ${isSelected ? "selected" : ""} ${
                            action.destructive ? "destructive" : ""
                          }`}
                          onClick={() => handleSelect(action)}
                          onMouseEnter={() => setSelectedIndex(index)}
                          role="button"
                          tabIndex={0}
                        >
                          <div className="command-palette-item__icon">
                            {action.icon ?? <ArrowRight size={16} />}
                          </div>
                          <div className="command-palette-item__content">
                            <div className="command-palette-item__title">
                              {action.title}
                              <span className="command-palette-item__badge">{action.category}</span>
                            </div>
                            {action.subtitle && (
                              <div className="command-palette-item__subtitle">{action.subtitle}</div>
                            )}
                          </div>
                          {action.shortcut && (
                            <div className="command-palette-item__shortcut">
                              <kbd>{action.shortcut}</kbd>
                            </div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                ))
              )}
            </div>

            <div className="command-palette-footer">
              <span>
                <kbd>↑</kbd> <kbd>↓</kbd> 切换选项
              </span>
              <span>
                <kbd>Enter</kbd> 确认执行
              </span>
              <span>
                <kbd>Esc</kbd> 关闭
              </span>
            </div>
          </>
        )}
      </div>
    </div>
  );
}

/**
 * 全局热键 Hook：监听 Cmd+K / Ctrl+K 以及 G 序列导航。
 */
export function useGlobalHotkeys({
  onTogglePalette,
  onNavigate,
}: {
  onTogglePalette: () => void;
  onNavigate: (path: string) => void;
}) {
  const gPressedRef = useRef(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      // 检查 Cmd+K / Ctrl+K
      if ((e.metaKey || e.ctrlKey) && (e.key === "k" || e.key === "K")) {
        e.preventDefault();
        onTogglePalette();
        return;
      }

      // 如果聚焦在输入框内，不拦截单个字符快捷键
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.tagName === "SELECT" ||
          target.isContentEditable)
      ) {
        return;
      }

      // 按 / 键聚焦搜索框
      if (e.key === "/" && !e.metaKey && !e.ctrlKey) {
        const searchInput = document.querySelector<HTMLInputElement>(
          'input[type="search"], .search-input',
        );
        if (searchInput) {
          e.preventDefault();
          searchInput.focus();
          return;
        }
      }

      // 序列键：G 随后 D, I, P, R, A, S, N
      if (e.key.toLowerCase() === "g" && !e.metaKey && !e.ctrlKey && !gPressedRef.current) {
        gPressedRef.current = true;
        if (timerRef.current) clearTimeout(timerRef.current);
        timerRef.current = setTimeout(() => {
          gPressedRef.current = false;
        }, 1000);
        return;
      }

      if (gPressedRef.current && !e.metaKey && !e.ctrlKey) {
        gPressedRef.current = false;
        if (timerRef.current) clearTimeout(timerRef.current);

        const key = e.key.toLowerCase();
        if (key === "d") {
          e.preventDefault();
          onNavigate("/");
        } else if (key === "i") {
          e.preventDefault();
          onNavigate("/issues");
        } else if (key === "p") {
          e.preventDefault();
          onNavigate("/pull-requests");
        } else if (key === "r") {
          e.preventDefault();
          onNavigate("/actions");
        } else if (key === "a") {
          e.preventDefault();
          onNavigate("/security");
        } else if (key === "s") {
          e.preventDefault();
          onNavigate("/settings");
        } else if (key === "n") {
          e.preventDefault();
          onNavigate("/notifications");
        }
      }
    };

    window.addEventListener("keydown", handleKeyDown);
    return () => {
      window.removeEventListener("keydown", handleKeyDown);
      if (timerRef.current) clearTimeout(timerRef.current);
    };
  }, [onTogglePalette, onNavigate]);
}
