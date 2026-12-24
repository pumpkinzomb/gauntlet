import type * as React from "react";

import Link from "next/link";

import { ChevronRightIcon, ShieldCheckIcon } from "lucide-react";

import { Panel } from "@/components/panel";
import { StatusText } from "@/components/status-text";
import { t } from "@/i18n";
import { statusMeta, type Tone } from "@/lib/status";
import type { InterceptPending, Settings, Stats, Task } from "@/lib/types";

import type { FindingCounts, SourceState } from "../_state/dashboard-page.reducer";
import { formatRelative, known, StaleMark, Unknown } from "./source-state";

const APPROVALS_SHOWN = 4;
const TERMINAL = ["done", "failed", "timeout"];

type AttentionRow = {
  key: string;
  href: string;
  tone: Tone;
  label: string;
  title: React.ReactNode;
  detail?: React.ReactNode;
  time?: string;
};

/** What waits for a person: approvals, stuck tasks, untriaged findings, then missing setup. */
export function AttentionPanel({
  pending,
  tasks,
  findingCounts,
  stats,
  settings,
  states,
}: {
  pending: InterceptPending[];
  tasks: Task[];
  findingCounts: FindingCounts;
  stats: Stats | null;
  settings: Settings | null;
  states: Record<"pending" | "tasks" | "counts" | "stats" | "settings", SourceState>;
}) {
  const rows: AttentionRow[] = [];

  if (states.pending.status === "error") {
    rows.push({
      key: "pending-error",
      href: "/system/intercept/approvals",
      tone: "red",
      label: t("Could not load"),
      title: t("Could not check for pending approvals. Agents may be waiting for a decision."),
    });
  }
  for (const item of pending.slice(0, APPROVALS_SHOWN)) {
    rows.push({
      key: `approval-${item.id}`,
      href: "/system/intercept/approvals",
      tone: "amber",
      label: t("Pending approval"),
      title: <span className="font-mono">{item.tool_name}</span>,
      detail: [item.agent_name, item.reason].filter(Boolean).join(" · "),
      time: item.created_at,
    });
  }
  if (pending.length > APPROVALS_SHOWN) {
    rows.push({
      key: "approvals-more",
      href: "/system/intercept/approvals",
      tone: "amber",
      label: t("Pending approval"),
      title: t("{count} more…", { count: pending.length - APPROVALS_SHOWN }),
    });
  }
  for (const task of tasks) {
    if (TERMINAL.includes(task.status)) continue;
    const exhausted = task.llm_failover_state === "chain_exhausted";
    if (!exhausted && !task.stalled && task.engine_mode !== "stalled") continue;
    rows.push({
      key: `task-${task.id}`,
      href: `/function/tasks/detail?id=${task.id}`,
      tone: "red",
      label: exhausted ? t("Configuration chain exhausted") : statusMeta("engine", "stalled").label,
      title: task.name ? task.name : task.description,
      detail: exhausted ? task.llm_failover_reason : undefined,
    });
  }
  if (known(states.counts) && findingCounts.pending > 0) {
    rows.push({
      key: "triage",
      href: "/function/findings",
      tone: "amber",
      label: statusMeta("finding", "pending").label,
      title: t("{count} findings to triage", { count: findingCounts.pending }),
    });
  }
  if (known(states.stats) && stats && !stats.llm_configured) {
    rows.push({
      key: "llm",
      href: "/system/llm",
      tone: "red",
      label: t("Not configured"),
      title: t("LLM config"),
    });
  }
  if (known(states.settings) && settings && !settings.traffic_capture) {
    rows.push({
      key: "capture",
      href: "/system/settings",
      tone: "amber",
      label: t("Capture is off"),
      title: t(
        "Traffic capture is off: findings stay recorded, but captured HTTP traffic is required for provable findings.",
      ),
    });
  }

  // "Nothing" is only true once every source has answered.
  const unanswered = Object.values(states).find((state) => !known(state));

  return (
    <Panel title={t("Needs attention")} actions={<StaleMark state={states.pending} />} flush>
      {rows.length > 0 && (
        <ul className="divide-y">
          {rows.map((row) => (
            <li key={row.key}>
              <Link
                href={row.href}
                className="grid min-h-9 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 px-4 py-1.5 outline-none hover:bg-muted/50 focus-visible:bg-muted sm:grid-cols-[10rem_minmax(0,1fr)_auto]"
              >
                <StatusText tone={row.tone} label={row.label} className="max-sm:col-span-2" />
                <span className="min-w-0 sm:truncate">
                  <span className="font-medium">{row.title}</span>
                  {row.detail && <span className="ms-2 text-muted-foreground">{row.detail}</span>}
                </span>
                <span className="flex items-center gap-2 text-muted-foreground text-xs tabular-nums">
                  {row.time && formatRelative(row.time)}
                  <ChevronRightIcon aria-hidden className="size-3.5 rtl:rotate-180" />
                </span>
              </Link>
            </li>
          ))}
        </ul>
      )}
      {rows.length === 0 && (
        <p className="flex items-center gap-2 px-4 py-3 text-muted-foreground">
          {unanswered ? (
            <Unknown state={unanswered} />
          ) : (
            <>
              <ShieldCheckIcon aria-hidden className="size-4 text-success" />
              {t("Nothing needs a decision right now.")}
            </>
          )}
        </p>
      )}
    </Panel>
  );
}
