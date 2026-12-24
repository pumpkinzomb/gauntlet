import type { ReactNode } from "react";

import { cn } from "@/lib/utils";

/** The title row of a page: name and one line of context at the start, page-level controls at the end. */
export function PageHeader({
  title,
  description,
  meta,
  actions,
  className,
}: {
  readonly title: ReactNode;
  readonly description?: ReactNode;
  /** Sits next to the title, for a count or a state. */
  readonly meta?: ReactNode;
  readonly actions?: ReactNode;
  readonly className?: string;
}) {
  return (
    <header className={cn("flex flex-wrap items-start justify-between gap-x-4 gap-y-3", className)}>
      <div className="min-w-0 max-w-[80ch]">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <h1 className="min-w-0 font-semibold text-xl">{title}</h1>
          {meta}
        </div>
        {description && <p className="mt-0.5 text-muted-foreground">{description}</p>}
      </div>
      {actions && <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2">{actions}</div>}
    </header>
  );
}
