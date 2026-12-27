"use client";

import * as React from "react";

import { CircleAlertIcon, GaugeIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Popover,
  PopoverContent,
  PopoverDescription,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from "@/components/ui/popover";
import { Progress } from "@/components/ui/progress";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { intlLocale, t } from "@/i18n";
import { api } from "@/lib/api";
import { formatTokens } from "@/lib/format";
import { setVisibleInterval } from "@/lib/polling";
import type { TaskBudget } from "@/lib/types";
import { cn, formatCurrency } from "@/lib/utils";

import {
  BUDGET_FIELDS,
  BUDGET_MAX,
  type BudgetField,
  budgetUpdate,
  budgetUsage,
  EXTEND_MAX_MINUTES,
  initialTaskBudgetControlState,
  parseBudgetField,
  parseExtendMinutes,
  taskBudgetControlReducer,
} from "../_state/task-budget-control.reducer";

const FIELD_LABELS: Record<BudgetField, string> = {
  tokens: t("Tokens"),
  turns: t("Turns"),
  cost_usd: t("Cost (USD)"),
};

function formatAmount(field: BudgetField, value: number): string {
  if (field === "tokens") return formatTokens(value);
  if (field === "turns") return value.toLocaleString(intlLocale);
  return formatCurrency(value, { minimumFractionDigits: 2, maximumFractionDigits: 4 });
}

function usageText(field: BudgetField, budget: TaskBudget): string {
  const { cap, spent, remaining } = budgetUsage(field, budget);
  const capLabel = cap == null ? t("Unlimited") : formatAmount(field, cap);
  if (spent == null) return capLabel;
  if (cap == null) return t("{spent} used · Unlimited", { spent: formatAmount(field, spent) });
  return t("{spent} of {cap} used · {remaining} left", {
    spent: formatAmount(field, spent),
    cap: capLabel,
    remaining: formatAmount(field, remaining ?? 0),
  });
}

function BudgetFieldRow({
  field,
  budget,
  value,
  disabled,
  onChange,
}: {
  field: BudgetField;
  budget: TaskBudget;
  value: string;
  disabled: boolean;
  onChange: (value: string) => void;
}) {
  const inputId = `task-budget-${field}`;
  const { percent } = budgetUsage(field, budget);
  const invalid = parseBudgetField(field, value) === null;
  const max = BUDGET_MAX[field].toLocaleString(intlLocale);
  return (
    <Field className="gap-1.5" data-invalid={invalid}>
      <div className="flex flex-wrap items-baseline justify-between gap-x-2">
        <FieldLabel htmlFor={inputId}>{FIELD_LABELS[field]}</FieldLabel>
        <span id={`${inputId}-usage`} className="text-muted-foreground text-xs tabular-nums">
          {usageText(field, budget)}
        </span>
      </div>
      {percent != null && (
        <Progress
          value={percent}
          aria-label={FIELD_LABELS[field]}
          className={cn(
            percent >= 80 && "[&>[data-slot=progress-indicator]]:bg-warning",
            percent >= 100 && "[&>[data-slot=progress-indicator]]:bg-destructive",
          )}
        />
      )}
      <Input
        id={inputId}
        inputMode={field === "cost_usd" ? "decimal" : "numeric"}
        autoComplete="off"
        value={value}
        placeholder={budget[field] == null ? t("Unlimited") : String(budget[field])}
        disabled={disabled}
        aria-invalid={invalid}
        aria-describedby={invalid ? `${inputId}-usage ${inputId}-error` : `${inputId}-usage`}
        onChange={(event) => onChange(event.target.value)}
      />
      {invalid && (
        <FieldError id={`${inputId}-error`} className="text-xs">
          {field === "cost_usd"
            ? t("Enter an amount from 0 to {max} with at most 6 decimals", { max })
            : t("Enter a whole number from 0 to {max}", { max })}
        </FieldError>
      )}
    </Field>
  );
}

/** Run budget (tokens, turns, cost) and time of a task, editable while it runs. */
export function TaskBudgetControl({
  taskId,
  terminal,
  onExtend,
  onUpdated,
}: {
  taskId: string;
  terminal: boolean;
  /** Adds time to the task; resolves to whether it worked. */
  onExtend: (seconds: number) => Promise<boolean>;
  onUpdated: () => void;
}) {
  const [state, dispatch] = React.useReducer(taskBudgetControlReducer, initialTaskBudgetControlState);
  const { open, budget, draft, minutes, requests } = state;
  // Only the newest read may update the panel: a poll sent before a save would bring the old caps back.
  const requestSeq = React.useRef(0);

  React.useEffect(() => {
    if (!open) return;
    let live = true;
    const load = async () => {
      const seq = ++requestSeq.current;
      try {
        const next = await api.taskBudget(taskId);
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
  }, [open, taskId]);

  const saving = requests.save.pending;
  const extending = requests.extend.pending;
  const update = budget && budgetUpdate(draft, budget);
  const seconds = parseExtendMinutes(minutes);

  const save = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!update || saving || terminal) return;
    dispatch({ type: "request/started", key: "save" });
    try {
      const saved = await api.updateTaskBudget(taskId, update);
      const seq = ++requestSeq.current;
      // The save already succeeded: a failed refresh falls back to the caps it returned.
      const fresh = await api.taskBudget(taskId).catch(() => saved);
      dispatch({ type: "saved", budget: seq === requestSeq.current ? fresh : saved });
      toast.success(t("Budget updated"));
    } catch (error) {
      toast.error(t("Update failed: {error}", { error: (error as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "save" });
      // A 409 means the task ended meanwhile; reloading it locks the fields.
      onUpdated();
    }
  };

  const extend = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!seconds || extending || terminal) return;
    dispatch({ type: "request/started", key: "extend" });
    if (await onExtend(seconds)) dispatch({ type: "minutesChanged", minutes: "" });
    dispatch({ type: "request/finished", key: "extend" });
  };

  return (
    <Popover open={open} onOpenChange={(next) => dispatch({ type: "openChanged", open: next })}>
      <PopoverTrigger asChild>
        <Button size="sm" variant="outline" aria-label={t("View or edit the task run budget")}>
          <GaugeIcon data-icon="inline-start" />
          <span className="hidden lg:inline">{t("Budget")}</span>
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-[min(24rem,calc(100vw-2rem))] gap-4 p-4">
        <PopoverHeader>
          <PopoverTitle className="flex items-center gap-2">
            {t("Budget director")}
            {budget?.hard_exhausted && (
              <Badge variant="destructive">
                <CircleAlertIcon aria-hidden="true" />
                {t("Budget exhausted")}
              </Badge>
            )}
          </PopoverTitle>
          <PopoverDescription>
            {terminal
              ? t("The task has ended; its budget can no longer be changed.")
              : t("Empty fields stay unchanged; 0 means unlimited. Changes apply to a running task immediately.")}
          </PopoverDescription>
        </PopoverHeader>

        {budget ? (
          <form className="flex flex-col gap-3" onSubmit={save}>
            {BUDGET_FIELDS.map((field) => (
              <BudgetFieldRow
                key={field}
                field={field}
                budget={budget}
                value={draft[field]}
                disabled={terminal || saving}
                onChange={(value) => dispatch({ type: "fieldChanged", field, value })}
              />
            ))}
            <Button type="submit" size="sm" className="self-end" disabled={terminal || saving || !update}>
              {saving && <Spinner data-icon="inline-start" />}
              {t("Save budget")}
            </Button>
          </form>
        ) : (
          <p className="text-muted-foreground">
            {requests.load.error
              ? t("Failed to load the budget: {error}", { error: requests.load.error })
              : t("Loading…")}
          </p>
        )}

        <Separator />

        <form onSubmit={extend}>
          <Field className="gap-1.5" data-invalid={seconds === null}>
            <FieldLabel htmlFor="task-budget-minutes">{t("Add time (minutes)")}</FieldLabel>
            <div className="flex gap-2">
              <Input
                id="task-budget-minutes"
                inputMode="numeric"
                autoComplete="off"
                value={minutes}
                placeholder={`1–${EXTEND_MAX_MINUTES}`}
                disabled={terminal || extending}
                aria-invalid={seconds === null}
                aria-describedby={seconds === null ? "task-budget-minutes-error" : undefined}
                onChange={(event) => dispatch({ type: "minutesChanged", minutes: event.target.value })}
              />
              <Button type="submit" variant="outline" disabled={terminal || extending || !seconds}>
                {extending && <Spinner data-icon="inline-start" />}
                {t("Add time")}
              </Button>
            </div>
            {seconds === null && (
              <FieldError id="task-budget-minutes-error" className="text-xs">
                {t("Enter a whole number from 1 to {max}", { max: EXTEND_MAX_MINUTES })}
              </FieldError>
            )}
          </Field>
        </form>
      </PopoverContent>
    </Popover>
  );
}
