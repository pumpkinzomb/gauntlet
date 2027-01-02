"use client";

import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress } from "@/components/ui/progress";
import { intlLocale, t } from "@/i18n";
import { formatTokens } from "@/lib/format";
import type { TaskBudget } from "@/lib/types";
import { cn, formatCurrency } from "@/lib/utils";

import { BUDGET_MAX, type BudgetField, budgetUsage, parseBudgetField } from "../_state/task-budget-control.reducer";

const FIELD_LABELS: Record<BudgetField, string> = {
  tokens: t("Tokens"),
  turns: t("Turns"),
  cost_usd: t("Cost (USD)"),
};

export function formatAmount(field: BudgetField, value: number): string {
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

export function BudgetFieldRow({
  idPrefix,
  field,
  budget,
  value,
  disabled,
  onChange,
}: {
  idPrefix: string;
  field: BudgetField;
  budget: TaskBudget;
  value: string;
  disabled: boolean;
  onChange: (value: string) => void;
}) {
  const inputId = `${idPrefix}-${field}`;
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
