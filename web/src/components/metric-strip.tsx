import type { ReactNode } from "react";

import { type Tone, toneText } from "@/lib/status";
import { cn } from "@/lib/utils";

export type Metric = {
  readonly key: string;
  readonly label: ReactNode;
  /** Pass "—" for a value that is not known. A failed read must never arrive here as 0. */
  readonly value: ReactNode;
  readonly hint?: ReactNode;
  readonly tone?: Tone;
};

/** A row of figures in one frame. The cells wrap; the 1px gap over the border colour draws the rules. */
export function MetricStrip({ items, className }: { readonly items: readonly Metric[]; readonly className?: string }) {
  return (
    <dl className={cn("flex flex-wrap gap-px overflow-hidden rounded-lg border bg-border", className)}>
      {items.map((item) => (
        <div key={item.key} className="min-w-28 flex-1 basis-28 bg-card px-4 py-3">
          <dt className="truncate text-muted-foreground text-xs">{item.label}</dt>
          <dd className={cn("mt-0.5 font-semibold text-xl tabular-nums", item.tone && toneText[item.tone])}>
            {item.value}
          </dd>
          {item.hint && <dd className="mt-0.5 text-muted-foreground text-xs">{item.hint}</dd>}
        </div>
      ))}
    </dl>
  );
}
