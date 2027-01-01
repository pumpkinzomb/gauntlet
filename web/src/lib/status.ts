// Centralised status → color/label semantics, reused across the whole app.
// Spec §8.3: intent / coverage / task / severity each have a consistent color set.

import { t } from "@/i18n";
import type { Task, VerifiedOutcome } from "@/lib/types";

export type Tone = "neutral" | "blue" | "green" | "amber" | "red" | "rose" | "violet" | "slate";

// Colours come from the semantic tokens in globals.css, which hold 4.5:1 over their own tint in every preset.
export const toneClasses: Record<Tone, string> = {
  neutral: "bg-muted text-muted-foreground border-transparent",
  blue: "bg-info/12 text-info border-info/25",
  green: "bg-success/12 text-success border-success/25",
  amber: "bg-warning/12 text-warning border-warning/25",
  red: "bg-danger/12 text-danger border-danger/25",
  // rose is used for "Critical" — a solid high-emphasis fill clearly above the soft red outline of "High".
  rose: "bg-critical text-critical-foreground border-critical",
  violet: "bg-agent/12 text-agent border-agent/25",
  slate: "bg-muted text-muted-foreground border-border",
};

export const toneText: Record<Tone, string> = {
  neutral: "text-muted-foreground",
  blue: "text-info",
  green: "text-success",
  amber: "text-warning",
  red: "text-danger",
  rose: "text-danger",
  violet: "text-agent",
  slate: "text-muted-foreground",
};

export const toneDot: Record<Tone, string> = {
  neutral: "bg-muted-foreground",
  blue: "bg-info",
  green: "bg-success",
  amber: "bg-warning",
  red: "bg-danger",
  rose: "bg-critical-foreground",
  violet: "bg-agent",
  slate: "bg-muted-foreground",
};

interface StatusMeta {
  label: string;
  tone: Tone;
}

const intent: Record<string, StatusMeta> = {
  open: { label: t("Open"), tone: "slate" },
  running: { label: t("Running"), tone: "blue" },
  paused: { label: t("Paused"), tone: "amber" },
  done: { label: t("Completed"), tone: "green" },
  // blocked = model/API/network failures exhausted the retries; this intent barely explored anything (not an interception).
  blocked: { label: t("Error"), tone: "red" },
  // exhausted = the step/time budget cut the run short midway, only partial results written back (not "direction exhausted").
  exhausted: { label: t("Budget exhausted"), tone: "violet" },
  // stopped = legacy soft-deleted state (kept for historical data).
  stopped: { label: t("Stopped"), tone: "slate" },
  // deleted = the user soft-deleted this intent (nodes and lineage kept; see delete_reason for the reason).
  deleted: { label: t("Deleted"), tone: "slate" },
};

const task: Record<string, StatusMeta> = {
  created: { label: t("Created"), tone: "slate" },
  queued: { label: t("Queued"), tone: "amber" },
  running: { label: t("Running"), tone: "blue" },
  paused: { label: t("Paused"), tone: "amber" },
  done: { label: t("Completed"), tone: "green" },
  failed: { label: t("Failed"), tone: "red" },
  timeout: { label: t("Timed out"), tone: "amber" },
};

const severity: Record<string, StatusMeta> = {
  critical: { label: t("Critical"), tone: "rose" },
  high: { label: t("High"), tone: "red" },
  medium: { label: t("Medium"), tone: "amber" },
  low: { label: t("Low"), tone: "slate" },
};

const finding: Record<string, StatusMeta> = {
  pending: { label: t("Pending"), tone: "amber" },
  in_progress: { label: t("In progress"), tone: "blue" },
  confirmed: { label: t("Confirmed"), tone: "red" },
  resolved: { label: t("Resolved"), tone: "green" },
  fixed: { label: t("Fixed"), tone: "green" },
  false_positive: { label: t("False positive"), tone: "slate" },
  ignored: { label: t("Ignored"), tone: "neutral" },
  duplicate: { label: t("Duplicate"), tone: "neutral" },
  risk_accepted: { label: t("Risk accepted"), tone: "violet" },
};

const engine: Record<string, StatusMeta> = {
  exploring: { label: t("Exploring"), tone: "blue" },
  paused: { label: t("Paused"), tone: "amber" },
  stalled: { label: t("Stalled"), tone: "red" },
  idle: { label: t("Idle"), tone: "neutral" },
};

const goal: Record<string, StatusMeta> = {
  open: { label: t("In progress"), tone: "blue" },
  met: { label: t("Met"), tone: "green" },
  abandoned: { label: t("Abandoned"), tone: "slate" },
};

const audit: Record<string, StatusMeta> = {
  allow: { label: t("Allow"), tone: "green" },
  block: { label: t("Block"), tone: "red" },
};

const node: Record<string, StatusMeta> = {
  observed: { label: t("Observed"), tone: "slate" },
  confirmed: { label: t("Confirmed"), tone: "green" },
  tombstoned: { label: t("Tombstoned"), tone: "neutral" },
};

// Notification delivery states. sending uses blue rather than amber: it is not "a problem"
// but "claimed and sending now", which must stay distinguishable from pending's waiting.
const delivery: Record<string, StatusMeta> = {
  pending: { label: t("Pending"), tone: "amber" },
  sending: { label: t("Sending"), tone: "blue" },
  sent: { label: t("Sent"), tone: "green" },
  failed: { label: t("Failed"), tone: "red" },
  skipped: { label: t("Skipped"), tone: "neutral" },
};

// Planner recovery states shown on the task detail page (planner_progress).
const planning: Record<string, StatusMeta> = {
  stalled: { label: t("Planning stalled"), tone: "amber" },
  retrying: { label: t("Planning retrying"), tone: "amber" },
  needs_attention: { label: t("Planning needs attention"), tone: "red" },
};

// The list uses raw lifecycle keys when there is no verdict. Other views also
// use display_status, which splits timeout into deadline and budget cases.
const ended: StatusMeta = { label: t("Task ended"), tone: "amber" };
const failed: StatusMeta = { label: t("Failed"), tone: "red" };
const taskDisplay: Record<string, StatusMeta> = {
  open: { label: t("Open"), tone: "slate" },
  created: { label: t("Created"), tone: "slate" },
  queued: { label: t("Queued"), tone: "amber" },
  // "Task running" (진행중) is distinct from the generic Running (실행 중) used elsewhere.
  running: { label: t("Task running"), tone: "blue" },
  paused: { label: t("Paused"), tone: "amber" },
  done: { label: t("Task ended"), tone: "slate" },
  early_stopped: { label: t("Early-stopped"), tone: "slate" },
  exhausted: ended,
  stopped: ended,
  failed,
  blocked: failed,
  timeout: { label: t("Timed out"), tone: "amber" },
  deadline_timeout: { label: t("Timed out"), tone: "amber" },
  budget_exhausted: { label: t("Budget exhausted"), tone: "amber" },
  cancelled: { label: t("Cancelled"), tone: "amber" },
  deleted: { label: t("Deleted"), tone: "slate" },
  unknown: { label: t("Unknown status"), tone: "neutral" },
};

const taskVerdict: Record<VerifiedOutcome["verdict"], StatusMeta> = {
  solved: { label: t("Task completed"), tone: "green" },
  unsolved: { label: t("Unsolved"), tone: "red" },
  unknown: { label: t("Unknown verdict"), tone: "neutral" },
};

const maps = {
  intent,
  task,
  taskDisplay,
  taskVerdict,
  severity,
  finding,
  engine,
  goal,
  audit,
  node,
  delivery,
  planning,
} as const;

export type StatusDomain = keyof typeof maps;

export function statusMeta(domain: StatusDomain, key: string): StatusMeta {
  // A domain may define an `unknown` entry as its own fallback (the task display
  // taxonomy does, so a bogus display key degrades to 상태 미상 rather than echoing
  // the raw key). Only then fall back to a neutral chip of the key itself.
  const table = maps[domain] as Record<string, StatusMeta>;
  return table[key] ?? table.unknown ?? { label: t(key), tone: "neutral" };
}

// ── Task display-status taxonomy (see .work/CANCEL_TIMEOUT_CHIP_DESIGN.md) ──
// The display keys and their chips live in the `taskDisplay` domain above (so the
// shared StatusBadge renders them). These helpers expose the key constants, the
// unknown-guarded meta lookup, and the (status, end_reason) → display-key resolver.
export const TaskDisplay = {
  created: "created",
  queued: "queued",
  running: "running",
  paused: "paused",
  done: "done",
  earlyStopped: "early_stopped",
  failed: "failed",
  deadlineTimeout: "deadline_timeout",
  budgetExhausted: "budget_exhausted",
  cancelled: "cancelled",
  unknown: "unknown",
} as const;

export type TaskDisplayStatus = (typeof TaskDisplay)[keyof typeof TaskDisplay];

// Unknown-key guard: an unrecognised display key resolves to the "unknown" entry,
// never echoing the raw key back to the user.
export function taskDisplayStatusMeta(key: string): StatusMeta {
  return statusMeta("taskDisplay", key);
}

// The raw lifecycle statuses that are settled. Mirror of db.IsTerminal.
const terminalTaskStatuses = new Set(["done", "failed", "timeout", "cancelled"]);

export function isTerminalTaskStatus(status: string): boolean {
  return terminalTaskStatuses.has(status);
}

// Nonterminal states never carry an end reason; drop any stale value. Mirror of
// db.DisplayEndReason.
export function displayEndReason(status: string, endReason: string): string {
  return isTerminalTaskStatus(status) ? endReason : "";
}

// Mirror of db.ResolveDisplayStatus. Prefer the server-sent `display_status`; use
// this only when it is absent (older server, mock data). The status is NEVER inferred
// from elapsed time, cost, names or free text — only the (status, end_reason) pair.
export function resolveTaskDisplayStatus(status: string, endReason: string): TaskDisplayStatus {
  switch (status) {
    case "created":
      return TaskDisplay.created;
    case "queued":
      return TaskDisplay.queued;
    case "running":
      return TaskDisplay.running;
    case "paused":
      return TaskDisplay.paused;
    case "done":
      return TaskDisplay.done;
    case "cancelled":
      return TaskDisplay.cancelled;
    case "failed":
      return endReason === "operator_cancelled" ? TaskDisplay.cancelled : TaskDisplay.failed;
    case "timeout":
      switch (endReason) {
        case "operator_cancelled":
          return TaskDisplay.cancelled;
        case "budget":
          return TaskDisplay.budgetExhausted;
        case "deadline":
        case "":
          return TaskDisplay.deadlineTimeout;
        default:
          return TaskDisplay.unknown;
      }
    default:
      return TaskDisplay.unknown;
  }
}

// Sorting and filtering use the lifecycle even when a verified verdict is shown.
export function taskDisplayStatus(
  task: Pick<Task, "display_status" | "end_reason"> & { status: string },
): TaskDisplayStatus {
  return (
    task.display_status ?? resolveTaskDisplayStatus(task.status, displayEndReason(task.status, task.end_reason ?? ""))
  );
}

// HTTP response status code → text colour (5xx red, 4xx amber, 3xx blue, 2xx green).
export function httpStatusTone(code: number): string {
  if (code >= 500) return "text-danger";
  if (code >= 400) return "text-warning";
  if (code >= 300) return "text-info";
  if (code >= 200) return "text-success";
  return "text-muted-foreground";
}
