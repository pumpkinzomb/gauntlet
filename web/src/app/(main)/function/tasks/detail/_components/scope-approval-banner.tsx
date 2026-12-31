"use client";

import { useEffect, useRef, useState } from "react";

import { ChevronDownIcon, ShieldAlertIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";
import { pendingScopeApprovals, type ScopeApproval } from "@/lib/scope-approval";
import { toneClasses } from "@/lib/status";
import type { TaskScopeResponse, TaskScopeRisk } from "@/lib/types";
import { cn } from "@/lib/utils";

const SCOPE_BANNER_INLINE_LIMIT = 6;

// Operator "Deny" was in-memory only, so re-entering the task re-raised every denied
// entry. Persist denials per task in localStorage so a denied entry stays hidden across
// remounts/reloads. The scope row itself is untouched (still pending server-side and
// visible in the full scope list), so a denial is reversible by approving it there.
const DENIED_SCOPE_PREFIX = "gauntlet.scope.denied.";

function loadDeniedScope(taskId: string): Set<string> {
  if (typeof window === "undefined") return new Set();
  try {
    const raw = window.localStorage.getItem(DENIED_SCOPE_PREFIX + taskId);
    const parsed = raw ? JSON.parse(raw) : [];
    return new Set(Array.isArray(parsed) ? parsed.filter((k): k is string => typeof k === "string") : []);
  } catch {
    return new Set();
  }
}

function saveDeniedScope(taskId: string, keys: Set<string>): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(DENIED_SCOPE_PREFIX + taskId, JSON.stringify([...keys]));
  } catch {
    // storage unavailable/full: the denial still holds for this session via React state.
  }
}

function pendingFromResponse(result: TaskScopeResponse, taskId: string) {
  return pendingScopeApprovals(
    Array.isArray(result.scope) ? result.scope : [],
    taskId,
    Array.isArray(result.egress) ? result.egress : [],
    result.risk,
  );
}

const riskLabels = { safe: t("Safe"), caution: t("Caution"), danger: t("Danger") };

function ScopeRiskBadge({ risk }: { risk: TaskScopeRisk }) {
  const { tier, reason } = risk;
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Badge
          asChild
          variant={tier === "danger" ? "destructive" : "outline"}
          className={cn(
            "cursor-help px-1.5",
            tier === "safe" && "border-success/40 bg-success/12 text-success",
            tier === "caution" && toneClasses.red,
            tier === "danger" && "border-destructive/60 font-semibold",
          )}
        >
          <button type="button">
            {tier === "danger" && <ShieldAlertIcon aria-hidden="true" />}
            {riskLabels[tier]}
          </button>
        </Badge>
      </TooltipTrigger>
      <TooltipContent>{t("Scope risk: {reason}", { reason })}</TooltipContent>
    </Tooltip>
  );
}

// Agent-added scope rows only cover the task until an operator promotes them;
// without this banner the worker just 403s.
export function ScopeApprovalBanner({ taskId }: { taskId: string }) {
  const [entries, setPending] = useState<ScopeApproval[]>([]);
  const [dismissed, setDismissed] = useState<Set<string>>(() => loadDeniedScope(taskId));
  const [busy, setBusy] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const loadedTaskID = useRef<string | null>(null);
  const requestSeq = useRef(0);

  useEffect(() => {
    let live = true;
    if (loadedTaskID.current !== taskId) {
      loadedTaskID.current = taskId;
      setPending([]);
      setDismissed(loadDeniedScope(taskId));
    }
    const load = () => {
      const seq = ++requestSeq.current;
      return (
        api
          .taskScope(taskId)
          .then((result) => {
            if (!live || seq !== requestSeq.current) return;
            setPending(pendingFromResponse(result, taskId));
          })
          // A 503 without an asset store is expected; an unknown list renders nothing.
          .catch(() => {
            if (live && seq === requestSeq.current) setPending([]);
          })
      );
    };
    void load();
    const stop = setVisibleInterval(load, 15_000);
    return () => {
      live = false;
      stop();
    };
  }, [taskId]);

  // Keep local dismissals across polls and exclude them from Approve all.
  const pending = entries.filter((entry) => !dismissed.has(entry.key));
  if (pending.length === 0) return null;
  // A long list (an agent can add hundreds of hosts) stays folded: the banner sits in
  // the sticky page header, and every row it takes comes out of the tab below it.
  const collapsible = pending.length > SCOPE_BANNER_INLINE_LIMIT;

  const approve = async (targets: ScopeApproval[]) => {
    setBusy(true);
    try {
      // Another operator may have approved the host since this banner loaded.
      // Posting the stale canonical target would then create an ip/cidr twin,
      // because the server conflict key includes kind. Read the current scope
      // first; if the read fails, abort the approval so the operator can retry
      // instead of writing from a stale snapshot.
      const fresh = await api.taskScope(taskId);
      const stillPending = new Set(pendingFromResponse(fresh, taskId).map((entry) => entry.key));
      let wrote = false;
      for (const target of targets) {
        if (!stillPending.has(target.key)) continue;
        await api.addTaskScope(taskId, target.kind, target.value);
        wrote = true;
      }
      if (wrote) {
        toast.success(t("Scope approved. Worker egress opens on the task's next command."));
      } else {
        // Another operator approved or removed every selected entry before the
        // fresh read; do not claim a grant this click did not create.
        toast.info(t("Scope was already approved or is no longer pending."));
      }
    } catch {
      toast.error(t("Failed to approve scope."));
    } finally {
      // Approve all can fail part way; always show what the server now holds, and a
      // failed refresh must not turn a successful approval into an error toast.
      const seq = ++requestSeq.current;
      await api.taskScope(taskId).then(
        (result) => {
          if (seq !== requestSeq.current) return;
          setPending(pendingFromResponse(result, taskId));
        },
        () => undefined,
      );
      setBusy(false);
    }
  };

  return (
    <div
      role="alert"
      className="fade-in slide-in-from-top-1 flex shrink-0 animate-in flex-wrap items-center gap-x-2 gap-y-1 border-warning/40 border-b bg-warning/12 px-4 py-1.5 text-warning text-xs duration-200 "
    >
      <ShieldAlertIcon className="size-3.5 shrink-0" />
      <span className="font-semibold">{t("Scope approval needed")}</span>
      <span>
        {t(
          "Unapproved scope entries: {count}. Worker egress is deny-by-default, and an unapproved entry grants nothing until an operator approves it.",
          { count: pending.length },
        )}
      </span>
      {collapsible && (
        <Button size="xs" variant="outline" aria-expanded={expanded} onClick={() => setExpanded((open) => !open)}>
          <ChevronDownIcon className={cn("transition-transform", expanded && "rotate-180")} />
          {expanded ? t("Collapse") : t("Expand")}
        </Button>
      )}
      {pending.length > 1 && (
        <Button size="xs" disabled={busy} onClick={() => void approve(pending)}>
          {t("Approve all")}
        </Button>
      )}
      <div
        className={cn(
          "flex max-h-24 min-w-0 basis-full flex-wrap items-center gap-1 overflow-y-auto",
          collapsible && !expanded && "hidden",
        )}
      >
        <TooltipProvider>
          {pending.map((target) => (
            <span
              key={target.key}
              className="inline-flex items-center gap-1 rounded-md border border-warning/40 bg-background/60 py-0.5 pe-0.5 ps-1.5"
            >
              {target.risk && <ScopeRiskBadge risk={target.risk} />}
              <span className="font-mono">{target.label}</span>
              <Button
                size="xs"
                variant="outline"
                disabled={busy}
                aria-label={t("Approve {value}", { value: target.label })}
                onClick={() => void approve([target])}
              >
                {t("Approve")}
              </Button>
              <Button
                type="button"
                size="xs"
                variant="outline"
                disabled={busy}
                onClick={() =>
                  setDismissed((keys) => {
                    const next = new Set(keys).add(target.key);
                    saveDeniedScope(taskId, next);
                    return next;
                  })
                }
              >
                {t("Deny")}
                <span className="sr-only"> {target.label}</span>
              </Button>
            </span>
          ))}
        </TooltipProvider>
      </div>
    </div>
  );
}
