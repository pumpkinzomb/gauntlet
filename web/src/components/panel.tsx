import type { ReactNode } from "react";

import { cn } from "@/lib/utils";

/**
 * The one bordered level of a screen. Divide its content with rules or space, not with a second
 * frame. `flush` drops the body padding for rows and tables that run to the edge.
 */
export function Panel({
  title,
  meta,
  actions,
  flush = false,
  className,
  bodyClassName,
  children,
}: {
  readonly title?: ReactNode;
  /** Secondary text after the title, such as a count. */
  readonly meta?: ReactNode;
  readonly actions?: ReactNode;
  readonly flush?: boolean;
  readonly className?: string;
  readonly bodyClassName?: string;
  readonly children: ReactNode;
}) {
  return (
    <section
      className={cn("flex min-w-0 flex-col overflow-hidden rounded-lg border bg-card text-card-foreground", className)}
    >
      {[title, meta, actions].some(Boolean) && (
        <div className="flex min-h-11 flex-wrap items-center justify-between gap-x-3 gap-y-1 border-b px-4 py-1.5">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            {title && <h2 className="font-semibold text-base">{title}</h2>}
            {meta && <span className="text-muted-foreground text-xs tabular-nums">{meta}</span>}
          </div>
          {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
        </div>
      )}
      <div className={cn("min-w-0 flex-1", !flush && "p-4", bodyClassName)}>{children}</div>
    </section>
  );
}
