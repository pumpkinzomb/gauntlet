"use client";

import * as React from "react";

import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { PopoverDescription, PopoverHeader, PopoverTitle } from "@/components/ui/popover";
import { Spinner } from "@/components/ui/spinner";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";

import { initialIntentBudgetControlState, intentBudgetControlReducer } from "../_state/intent-budget-control.reducer";
import { BUDGET_FIELDS, budgetUpdate } from "../_state/task-budget-control.reducer";
import { BudgetFieldRow } from "./budget-field-row";

/**
 * Budget of one worker run (one intent). It lives inside the budget popover, which unmounts on close,
 * so every open starts from empty fields.
 */
export function IntentBudgetControl({
  taskId,
  terminal,
  onUpdated,
}: {
  taskId: string;
  terminal: boolean;
  onUpdated: () => void;
}) {
  const [state, dispatch] = React.useReducer(intentBudgetControlReducer, initialIntentBudgetControlState);
  const { budget, draft, requests } = state;
  // Only the newest read may update the section: a poll sent before a save would bring the old caps back.
  const requestSeq = React.useRef(0);

  React.useEffect(() => {
    let live = true;
    const load = async () => {
      const seq = ++requestSeq.current;
      try {
        const next = await api.intentBudget(taskId);
        if (!live || seq !== requestSeq.current) return;
        dispatch({ type: "budgetLoaded", budget: next });
        dispatch({ type: "request/errorCleared", key: "load" });
      } catch (error) {
        if (live && seq === requestSeq.current)
          dispatch({ type: "request/failed", key: "load", error: (error as Error).message });
      }
    };
    void load();
    const stopPolling = setVisibleInterval(load, 5000);
    return () => {
      live = false;
      stopPolling();
    };
  }, [taskId]);

  const saving = requests.save.pending;
  const update = budget && budgetUpdate(draft, budget);

  const save = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!update || saving || terminal) return;
    dispatch({ type: "request/started", key: "save" });
    try {
      const saved = await api.updateIntentBudget(taskId, update);
      // The POST returns the effective caps; drop any read still in flight.
      requestSeq.current++;
      dispatch({ type: "saved", budget: saved });
      toast.success(t("Budget updated"));
    } catch (error) {
      toast.error(t("Update failed: {error}", { error: (error as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "save" });
      // A 409 means the task ended meanwhile; reloading it locks the fields.
      onUpdated();
    }
  };

  return (
    <section className="flex flex-col gap-3">
      <PopoverHeader>
        <PopoverTitle>{t("Per-intent (worker-run) budget")}</PopoverTitle>
        <PopoverDescription>
          {terminal
            ? t("The task has ended; its budget can no longer be changed.")
            : t(
                "Budget for one worker run (one intent). Raising it lets a single worker do more before it is cut. Changes apply to future worker runs without restart.",
              )}
        </PopoverDescription>
      </PopoverHeader>

      {budget ? (
        <form className="flex flex-col gap-3" onSubmit={save}>
          {BUDGET_FIELDS.map((field) => (
            <BudgetFieldRow
              key={field}
              idPrefix="intent-budget"
              field={field}
              budget={budget}
              value={draft[field]}
              disabled={terminal || saving}
              onChange={(value) => dispatch({ type: "fieldChanged", field, value })}
            />
          ))}
          <Button type="submit" size="sm" className="self-end" disabled={terminal || saving || !update}>
            {saving && <Spinner data-icon="inline-start" />}
            {t("Save per-intent budget")}
          </Button>
        </form>
      ) : (
        <p className="text-muted-foreground">
          {requests.load.error
            ? t("Failed to load the budget: {error}", { error: requests.load.error })
            : t("Loading…")}
        </p>
      )}
    </section>
  );
}
