import {
  AlertTriangle,
  ArrowRight,
  FolderGit2,
  Keyboard,
  RefreshCw,
  Search,
  SunMoon,
  X,
} from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import React, { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { getVisibleNavGroups, type NavFeatureFlags } from "../app/navigation";
import { reconcileAll, retryAllDeadOutbox } from "../features/monitor/api";
import { ApiError, toApiError } from "../lib/api/errors";
import { SPRINGS, TRANSITIONS } from "../lib/motion";
import { hasOpenModalLayer, useModalLayer, useModalLayerPresence } from "../lib/use-modal-layer";
import { LiquidGlassSurface } from "./motion";
import { toggleLightDarkTheme } from "./theme-toggle";
import { toast } from "./toast";

export interface CommandPaletteProps {
  open: boolean;
  onClose: () => void;
  featureFlags?: NavFeatureFlags;
  onOpenShortcuts?: () => void;
}

interface PaletteAction {
  id: string;
  category: string;
  title: string;
  subtitle?: string;
  keywords?: readonly string[];
  shortcut?: string;
  destructive?: boolean;
  confirmPrompt?: string;
  icon?: React.ReactNode;
  perform: () => void | Promise<void>;
}

interface CachedRepoEntry {
  id?: string;
  full_name?: string;
}

function extractCachedRepos(raw: unknown): { id: string; full_name: string }[] {
  const out: { id: string; full_name: string }[] = [];
  const list = Array.isArray(raw)
    ? raw
    : raw && typeof raw === "object" && "items" in raw && Array.isArray((raw as { items: unknown }).items)
      ? ((raw as { items: unknown[] }).items)
      : [];
  for (const item of list) {
    if (!item || typeof item !== "object") continue;
    const entry = item as CachedRepoEntry;
    if (typeof entry.full_name === "string" && entry.full_name) {
      out.push({
        id: typeof entry.id === "string" && entry.id ? entry.id : entry.full_name,
        full_name: entry.full_name,
      });
    }
  }
  return out;
}

export function CommandPalette({
  open,
  onClose,
  featureFlags,
  onOpenShortcuts,
}: CommandPaletteProps) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const listId = useId();
  const [query, setQuery] = useState("");
  const [selectedIndex, setSelectedIndex] = useState(0);
  const [pendingAction, setPendingAction] = useState<PaletteAction | null>(null);
  const [actionLoading, setActionLoading] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);
  const itemRefs = useRef<Map<number, HTMLDivElement>>(new Map());
  const openRef = useRef(open);
  useLayoutEffect(() => {
    openRef.current = open;
  }, [open]);

  const { active: layerActive, onExitComplete } = useModalLayerPresence(open);
  const containerRef = useModalLayer<HTMLDivElement>({
    open: layerActive,
    onClose: () => {
      if (!openRef.current) return;
      if (pendingAction) {
        if (!actionLoading) {
          setPendingAction(null);
        }
        return;
      }
      onClose();
    },
    locked: actionLoading || !open,
    initialFocusSelector: ".command-palette-input",
  });

  // 重置状态
  useEffect(() => {
    if (open) {
      setQuery("");
      setSelectedIndex(0);
      setPendingAction(null);
      setActionLoading(false);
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
          keywords: item.keywords,
          shortcut: item.shortcut,
          icon: <Icon size={16} />,
          perform: () => {
            void navigate({ to: item.to });
            onClose();
          },
        };
      }),
    );

    const quickActions: PaletteAction[] = [
      {
        id: "quick-toggle-theme",
        category: "快捷操作",
        title: "切换亮色 / 暗色主题",
        subtitle: "立即切换页面配色主题并同步顶栏选择器",
        keywords: ["theme", "dark", "light", "mode"],
        icon: <SunMoon size={16} />,
        perform: () => {
          const next = toggleLightDarkTheme();
          toast.info(next === "dark" ? "已切换为深色主题" : "已切换为浅色主题");
          onClose();
        },
      },
      {
        id: "quick-refresh-active",
        category: "快捷操作",
        title: "刷新当前页数据",
        subtitle: "使当前页面激活的数据查询失效并重新拉取",
        keywords: ["refresh", "reload", "invalidate"],
        icon: <RefreshCw size={16} />,
        perform: () => {
          void queryClient.invalidateQueries({ type: "active" });
          toast.success("已刷新当前页数据");
          onClose();
        },
      },
      {
        id: "quick-open-shortcuts",
        category: "快捷操作",
        title: "查看快捷键说明",
        subtitle: "显示全局导航与详情抽屉键盘快捷键速查表",
        keywords: ["shortcut", "hotkey", "keyboard", "help"],
        shortcut: "?",
        icon: <Keyboard size={16} />,
        perform: () => {
          onClose();
          onOpenShortcuts?.();
        },
      },
    ];

    return [
      ...navActions,
      ...quickActions,
      {
        id: "act-reconcile-all",
        category: "危险动作",
        title: "强制全量对账",
        subtitle: "对所有活跃仓库立即发起全量对账拉取",
        keywords: ["reconcile", "sync"],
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
        keywords: ["retry", "outbox", "dead"],
        destructive: true,
        confirmPrompt: "确定要重试所有处于死信（dead）状态的投递消息吗？",
        icon: <RefreshCw size={16} />,
        perform: async () => {
          await retryAllDeadOutbox();
        },
      },
    ];
  }, [featureFlags, navigate, onClose, onOpenShortcuts, queryClient]);

  const trimmedQuery = query.trim();

  const filteredActions = useMemo(() => {
    const base = !trimmedQuery
      ? actions
      : (() => {
          const lower = trimmedQuery.toLowerCase();
          return actions.filter(
            (a) =>
              a.title.toLowerCase().includes(lower) ||
              (a.subtitle && a.subtitle.toLowerCase().includes(lower)) ||
              a.category.toLowerCase().includes(lower) ||
              Boolean(a.keywords?.some((k) => k.toLowerCase().includes(lower))),
          );
        })();

    if (!open || !trimmedQuery) {
      return base;
    }

    const lower = trimmedQuery.toLowerCase();
    const seen = new Set<string>();
    const repoMatches: PaletteAction[] = [];
    for (const [, data] of queryClient.getQueriesData<unknown>({ queryKey: ["repositories"] })) {
      for (const repo of extractCachedRepos(data)) {
        if (seen.has(repo.full_name)) continue;
        if (!repo.full_name.toLowerCase().includes(lower)) continue;
        seen.add(repo.full_name);
        repoMatches.push({
          id: `repo-${repo.id}`,
          category: "仓库直达",
          title: repo.full_name,
          subtitle: "前往仓库管理列表查看并配置值守规则",
          icon: <FolderGit2 size={16} />,
          perform: () => {
            void navigate({ to: "/repos" });
            onClose();
          },
        });
        if (repoMatches.length >= 6) break;
      }
      if (repoMatches.length >= 6) break;
    }

    return repoMatches.length > 0 ? [...base, ...repoMatches] : base;
  }, [actions, navigate, onClose, open, queryClient, trimmedQuery]);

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

  useEffect(() => {
    if (!open || pendingAction) return;
    itemRefs.current.get(selectedIndex)?.scrollIntoView?.({ block: "nearest" });
  }, [open, pendingAction, selectedIndex]);

  const handleSelect = (action: PaletteAction) => {
    if (!openRef.current) return;
    if (action.destructive) {
      setPendingAction(action);
      setActionError(null);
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
    if (!openRef.current || !pendingAction) return;
    setActionLoading(true);
    setActionError(null);
    try {
      await pendingAction.perform();
      toast.success(`${pendingAction.title}已执行`);
      setPendingAction(null);
      onClose();
    } catch (err: unknown) {
      setActionError(
        err instanceof ApiError
          ? err.message
          : err instanceof Error && err.message
            ? err.message
            : toApiError(err).message,
      );
    } finally {
      setActionLoading(false);
    }
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (!openRef.current) {
      e.preventDefault();
      e.stopPropagation();
      return;
    }
    if (pendingAction) {
      if (e.key === "Enter" && !actionLoading) {
        e.preventDefault();
        void handleConfirmAction();
      } else if (e.key === "Escape" && !actionLoading) {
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
      setSelectedIndex((prev) => (prev - 1 + Math.max(1, filteredActions.length)) % Math.max(1, filteredActions.length));
    } else if (e.key === "Enter") {
      e.preventDefault();
      const current = filteredActions[selectedIndex];
      if (current) {
        handleSelect(current);
      }
    }
  };

  if (typeof document === "undefined") return null;

  const activeOptionId = filteredActions[selectedIndex]
    ? `${listId}-opt-${selectedIndex}`
    : undefined;

  // 危险动作确认态下点遮罩等同「取消确认」，避免绕过二次确认直接丢弃待执行动作。
  const handleOverlayClick = () => {
    if (!openRef.current || actionLoading) return;
    if (pendingAction) {
      setPendingAction(null);
      return;
    }
    onClose();
  };

  return createPortal(
    <AnimatePresence onExitComplete={onExitComplete}>
      {open ? (
        <motion.div
          key="command-palette-overlay"
          className="command-palette-overlay"
          onClick={handleOverlayClick}
          onPointerDownCapture={(event) => {
            if (!openRef.current) {
              event.preventDefault();
              event.stopPropagation();
            }
          }}
          onKeyDownCapture={(event) => {
            if (!openRef.current) {
              event.preventDefault();
              event.stopPropagation();
            }
          }}
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          transition={TRANSITIONS.enter}
        >
          <div className="command-palette-scrim" aria-hidden="true" />
          <motion.div
            className="command-palette-shell"
            initial={{ opacity: 0, scale: 0.96, y: -8 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            exit={{ opacity: 0, scale: 0.97, y: -4, transition: TRANSITIONS.exit }}
            transition={SPRINGS.panel}
            onClick={(e) => e.stopPropagation()}
          >
            <LiquidGlassSurface
              ref={containerRef}
              intensity="medium"
              className="command-palette-dialog"
              tabIndex={-1}
              role="dialog"
              aria-modal="true"
              aria-label="全局指令面板"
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
            <div className="command-palette-confirm__actions">
              <button
                type="button"
                className="quiet-button"
                onClick={() => {
                  if (openRef.current) setPendingAction(null);
                }}
                disabled={actionLoading}
              >
                取消
              </button>
              <button
                type="button"
                className="primary-button primary-button--danger"
                onClick={() => void handleConfirmAction()}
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
                role="combobox"
                aria-expanded="true"
                aria-autocomplete="list"
                aria-controls={listId}
                aria-activedescendant={activeOptionId}
                autoFocus
              />
              <button
                type="button"
                className="command-palette-close"
                onClick={() => {
                  if (openRef.current) onClose();
                }}
                aria-label="关闭指令面板"
              >
                <X size={18} />
              </button>
            </div>

            <div id={listId} className="command-palette-list" role="listbox" aria-label="可执行指令">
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
                          id={`${listId}-opt-${index}`}
                          ref={(el) => {
                            if (el) {
                              itemRefs.current.set(index, el);
                            } else {
                              itemRefs.current.delete(index);
                            }
                          }}
                          className={`command-palette-item ${isSelected ? "selected" : ""} ${
                            action.destructive ? "destructive" : ""
                          }`}
                          onClick={() => handleSelect(action)}
                          onMouseEnter={() => setSelectedIndex(index)}
                          role="option"
                          aria-selected={isSelected}
                          tabIndex={-1}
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
            </LiquidGlassSurface>
          </motion.div>
        </motion.div>
      ) : null}
    </AnimatePresence>,
    document.body,
  );
}

/**
 * 全局热键 Hook：监听 Cmd+K / Ctrl+K、`/` 聚焦搜索、`?` 快捷键说明以及 G 序列导航。
 */
export function useGlobalHotkeys({
  onTogglePalette,
  onNavigate,
  onOpenShortcuts,
}: {
  onTogglePalette: () => void;
  onNavigate: (path: string) => void;
  onOpenShortcuts?: () => void;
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

      // 存在活动模态弹层（弹窗、抽屉、指令面板等）时，屏蔽后台全局单键/序列快捷键
      if (hasOpenModalLayer()) {
        gPressedRef.current = false;
        return;
      }

      // 按 ? 打开快捷键说明弹窗
      if (e.key === "?" && !e.metaKey && !e.ctrlKey && !e.altKey) {
        if (onOpenShortcuts) {
          e.preventDefault();
          onOpenShortcuts();
          return;
        }
      }

      // 按 / 键聚焦当前页面搜索框
      if (e.key === "/" && !e.metaKey && !e.ctrlKey && !e.altKey) {
        const searchInput = document.querySelector<HTMLInputElement>(
          'input[type="search"], [data-search-input], .rs-search-input, .search-input',
        );
        if (searchInput) {
          e.preventDefault();
          searchInput.focus();
          return;
        }
      }

      // 序列键：G 随后 D, I, P, R, A, T, S, N
      if (e.key.toLowerCase() === "g" && !e.metaKey && !e.ctrlKey && !e.altKey && !gPressedRef.current) {
        gPressedRef.current = true;
        if (timerRef.current) clearTimeout(timerRef.current);
        timerRef.current = setTimeout(() => {
          gPressedRef.current = false;
        }, 1000);
        return;
      }

      if (gPressedRef.current && !e.metaKey && !e.ctrlKey && !e.altKey) {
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
        } else if (key === "t") {
          e.preventDefault();
          onNavigate("/tasks");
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
  }, [onTogglePalette, onNavigate, onOpenShortcuts]);
}
