import { ArrowRight, Compass, GitBranch, Inbox, Radar, Radio, ShieldCheck } from "lucide-react";
import type { ReactNode } from "react";

export type EmptyStateIllustration = "campfire" | "mailbox" | "tree" | "watchtower" | "clearing" | "shield" | "none" | ReactNode;

export interface EmptyStateProps {
  eyebrow?: string;
  title: string;
  description: string;
  action?: ReactNode;
  /** action 为按钮等非导航元素时设为 false，避免误配右箭头暗示「跳转」。 */
  actionArrow?: boolean;
  /** 顶部结构化线框徽标，默认展示值守雷达图标 */
  illustration?: EmptyStateIllustration;
}

function renderIllustration(ill: EmptyStateIllustration) {
  if (ill === "none") return null;
  if (ill === "mailbox") {
    return (
      <span className="empty-state__emblem" data-emblem="mailbox">
        <Inbox size={22} strokeWidth={1.65} aria-hidden="true" />
      </span>
    );
  }
  if (ill === "tree") {
    return (
      <span className="empty-state__emblem" data-emblem="tree">
        <GitBranch size={22} strokeWidth={1.65} aria-hidden="true" />
      </span>
    );
  }
  if (ill === "watchtower") {
    return (
      <span className="empty-state__emblem" data-emblem="watchtower">
        <Radar size={22} strokeWidth={1.65} aria-hidden="true" />
      </span>
    );
  }
  if (ill === "clearing") {
    return (
      <span className="empty-state__emblem" data-emblem="clearing">
        <Compass size={22} strokeWidth={1.65} aria-hidden="true" />
      </span>
    );
  }
  if (ill === "shield") {
    return (
      <span className="empty-state__emblem" data-emblem="shield">
        <ShieldCheck size={22} strokeWidth={1.65} aria-hidden="true" />
      </span>
    );
  }
  if (ill === "campfire" || ill === undefined) {
    return (
      <span className="empty-state__emblem" data-emblem="campfire">
        <Radio size={22} strokeWidth={1.65} aria-hidden="true" />
      </span>
    );
  }
  return ill;
}

export function EmptyState({
  eyebrow,
  title,
  description,
  action,
  actionArrow = true,
  illustration = "campfire",
}: EmptyStateProps) {
  const illNode = renderIllustration(illustration);

  return (
    <section className="empty-state" aria-label={title || "空状态"}>
      {illNode ? (
        <div className="empty-state__illustration" aria-hidden="true">
          {illNode}
        </div>
      ) : null}
      {eyebrow ? <p className="eyebrow">{eyebrow}</p> : null}
      <h2>{title}</h2>
      {description ? <p>{description}</p> : null}
      {action ? (
        <div className="empty-state__action">
          {action}
          {actionArrow ? <ArrowRight aria-hidden="true" size={16} /> : null}
        </div>
      ) : null}
    </section>
  );
}
