import type { ReactNode } from "react";

import { RevealText } from "../motion";

export interface ModulePageHeaderProps {
  icon: ReactNode;
  eyebrow?: string;
  title: string;
  description?: string;
  actions?: ReactNode;
  className?: string;
}

export function ModulePageHeader({
  icon,
  eyebrow,
  title,
  description,
  actions,
  className,
}: ModulePageHeaderProps) {
  return (
    <section className={className ? `page-intro rs-page-header ${className}` : "page-intro rs-page-header"}>
      <div className="rs-page-header__title">
        <span className="rs-page-header__badge" aria-hidden="true">
          {icon}
        </span>
        <div>
          {eyebrow ? <span className="rs-eyebrow">{eyebrow}</span> : null}
          <RevealText as="h1" text={title} />
          {description ? <p>{description}</p> : null}
        </div>
      </div>
      {actions ? <div className="rs-toolbar">{actions}</div> : null}
    </section>
  );
}
