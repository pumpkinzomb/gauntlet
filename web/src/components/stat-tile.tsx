import type { ReactNode } from "react";

import { type Tone, toneText } from "@/lib/status";
import { cn } from "@/lib/utils";

/**
 * A single emphasised headline figure. Reuses MetricStrip's card cell styling
 * (bg-card px-4 py-3, tabular-nums, toneText[tone]) so it reads as native, with
 * a slightly larger value than a MetricStrip cell for a hero number.
 */
export function StatTile({
  label,
  value,
  sub,
  tone,
  trend,
}: {
  readonly label: ReactNode;
  readonly value: ReactNode;
  readonly sub?: ReactNode;
  readonly tone?: Tone;
  /** A tiny +Δ since the last sweep. */
  readonly trend?: ReactNode;
}) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5 rounded-lg border bg-card px-4 py-3">
      <span className="truncate text-muted-foreground text-xs">{label}</span>
      <span className={cn("font-semibold text-2xl tabular-nums", tone && toneText[tone])}>{value}</span>
      {sub && <span className="text-muted-foreground text-xs tabular-nums">{sub}</span>}
      {trend && <span className="text-xs tabular-nums">{trend}</span>}
    </div>
  );
}
