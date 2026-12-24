import type { ReactNode } from "react";

import { cn } from "@/lib/utils";

/** Filters at the start, what acts on the result (count, export, bulk edit) at the end. */
export function FilterBar({
  children,
  trailing,
  className,
}: {
  readonly children: ReactNode;
  readonly trailing?: ReactNode;
  readonly className?: string;
}) {
  return (
    <div className={cn("flex flex-wrap items-center gap-2", className)}>
      {children}
      {trailing && <div className="ms-auto flex flex-wrap items-center gap-2">{trailing}</div>}
    </div>
  );
}
