"use client";

import * as React from "react";

import { ClockIcon, CoinsIcon, DollarSignIcon, RepeatIcon } from "lucide-react";

import { t } from "@/i18n";
import { formatClock } from "@/lib/format";
import type { Task, TaskBudget } from "@/lib/types";
import { cn } from "@/lib/utils";

import { type BudgetField, budgetUsage } from "../_state/task-budget-control.reducer";
import { formatAmount } from "./budget-field-row";

const UNLIMITED = "∞";

/** Percent colour matching budget-field-row's progress bar (warning ≥80%, destructive ≥100%). */
function percentClass(percent: number | undefined): string {
  if (percent == null) return "";
  if (percent >= 100) return "text-destructive";
  if (percent >= 80) return "text-warning";
  return "";
}

/** One budget dimension as `used / cap (xx%)`, degrading to cap-only or `used / ∞`. */
function MetricChip({
  icon,
  label,
  field,
  budget,
  spentFallback,
}: {
  icon: React.ReactNode;
  label: string;
  field: BudgetField;
  budget: TaskBudget;
  /** Live spend to show when the task has no budget ledger yet (tokens only). */
  spentFallback?: number;
}) {
  const usage = budgetUsage(field, budget);
  const spent = usage.spent ?? spentFallback;
  const capLabel = usage.cap == null ? UNLIMITED : formatAmount(field, usage.cap);
  let valueText: string;
  let percent: number | undefined;
  if (spent == null) {
    valueText = capLabel; // no live spend known → show the cap alone
  } else if (usage.cap == null) {
    valueText = `${formatAmount(field, spent)} / ${UNLIMITED}`;
  } else {
    // budgetUsage only computes percent from its own spent; recompute for the fallback.
    percent = usage.percent ?? (usage.cap ? Math.min(100, (spent / usage.cap) * 100) : undefined);
    const pct = percent != null ? ` (${Math.round(percent)}%)` : "";
    valueText = `${formatAmount(field, spent)} / ${capLabel}${pct}`;
  }
  return (
    <span className="inline-flex items-center gap-1.5 whitespace-nowrap" title={label}>
      <span className="text-muted-foreground" aria-hidden="true">
        {icon}
      </span>
      <span className={cn("font-medium text-foreground tabular-nums", percentClass(percent))}>{valueText}</span>
    </span>
  );
}

/** Faint mid-dot separating the top-level chips, matching the header's divider weight. */
function ChipDivider() {
  return (
    <span className="select-none text-muted-foreground/40" aria-hidden="true">
      ·
    </span>
  );
}

/**
 * Compact budget + time summary for the task-detail header: elapsed/total time
 * with a live countdown to the deadline, and token / turn / cost usage against
 * each cap. Counts and limits only — no secrets. The countdown ticks client-side
 * from deadline_unix; unset or unlimited dimensions degrade to "∞" with no figure.
 */
export function TaskBudgetSummary({ task }: { task: Task }) {
  const hasDeadline = (task.deadline_unix ?? 0) > 0;
  // Tick only while a live countdown is running; a task without a deadline is static.
  const [nowSec, setNowSec] = React.useState(() => Math.floor(Date.now() / 1000));
  React.useEffect(() => {
    if (!hasDeadline) return;
    const id = setInterval(() => setNowSec(Math.floor(Date.now() / 1000)), 1000);
    return () => clearInterval(id);
  }, [hasDeadline]);

  const total = task.timeout_seconds ?? 0;
  const firstRun = task.first_run_unix ?? 0;
  const elapsed = firstRun > 0 ? Math.max(0, nowSec - firstRun) : 0;
  const remaining = hasDeadline ? Math.max(0, (task.deadline_unix ?? 0) - nowSec) : null;

  const budget = task.budget ? { id: task.id, ...task.budget } : null;
  const tokenFallback = task.tokens ? task.tokens.input_tokens + task.tokens.output_tokens : undefined;

  // Nothing to show without any timing or budget data.
  if (total <= 0 && firstRun <= 0 && !budget) return null;

  const timeExpired = remaining != null && remaining <= 0;

  // Each chip is a self-contained, non-wrapping cluster; a faint mid-dot sits
  // between them so the line reads as one rhythm and wraps cleanly when narrow.
  const chips: React.ReactNode[] = [];
  if (firstRun > 0 || total > 0) {
    chips.push(
      <span
        key="time"
        className="inline-flex items-center gap-1.5 whitespace-nowrap"
        title={t("Elapsed / total run time")}
      >
        <ClockIcon className="size-3.5 text-muted-foreground" aria-hidden="true" />
        <span className="font-medium text-foreground tabular-nums">
          {formatClock(elapsed)}
          {total > 0 ? ` / ${formatClock(total)}` : ` / ${UNLIMITED}`}
        </span>
        {remaining != null && (
          <span className={cn("tabular-nums", timeExpired ? "text-destructive" : "text-muted-foreground")}>
            · {t("{time} left", { time: formatClock(remaining) })}
          </span>
        )}
      </span>,
    );
  }
  if (budget) {
    chips.push(
      <MetricChip
        key="tokens"
        icon={<CoinsIcon className="size-3.5" />}
        label={t("Tokens")}
        field="tokens"
        budget={budget}
        spentFallback={tokenFallback}
      />,
      <MetricChip
        key="turns"
        icon={<RepeatIcon className="size-3.5" />}
        label={t("Turns")}
        field="turns"
        budget={budget}
      />,
      <MetricChip
        key="cost"
        icon={<DollarSignIcon className="size-3.5" />}
        label={t("Cost (USD)")}
        field="cost_usd"
        budget={budget}
      />,
    );
  }

  return (
    <div className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1 text-muted-foreground text-xs">
      {chips.map((chip, index) => (
        <React.Fragment key={(chip as React.ReactElement).key ?? index}>
          {index > 0 && <ChipDivider />}
          {chip}
        </React.Fragment>
      ))}
    </div>
  );
}
