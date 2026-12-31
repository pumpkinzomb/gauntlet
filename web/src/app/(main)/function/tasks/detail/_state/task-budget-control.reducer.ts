import {
  createRequests,
  isRequestAction,
  type RequestAction,
  type Requests,
  requestReducer,
} from "@/lib/reducers/request";
import { setSlice } from "@/lib/reducers/slice";
import type { TaskBudget, TaskBudgetUpdate } from "@/lib/types";

// Bounds enforced by POST /tasks/{id}/budget and /tasks/{id}/extend.
export const BUDGET_MAX = { tokens: 50_000_000_000, turns: 1_000_000, cost_usd: 100_000 } as const;
export const EXTEND_MAX_MINUTES = 360;

export type BudgetField = keyof typeof BUDGET_MAX;
export const BUDGET_FIELDS: BudgetField[] = ["tokens", "turns", "cost_usd"];

/** Raw field text. An empty field leaves that cap unchanged. */
export type TaskBudgetDraft = Record<BudgetField, string>;

const EMPTY_DRAFT: TaskBudgetDraft = { tokens: "", turns: "", cost_usd: "" };

type TaskBudgetRequest = "load" | "save" | "extend";

export type TaskBudgetControlState = {
  open: boolean;
  /** Last server snapshot; null until the first load succeeds. */
  budget: TaskBudget | null;
  draft: TaskBudgetDraft;
  minutes: string;
  requests: Requests<TaskBudgetRequest>;
};

export type TaskBudgetControlAction =
  | RequestAction<TaskBudgetRequest>
  | { type: "openChanged"; open: boolean }
  | { type: "budgetLoaded"; budget: TaskBudget }
  | { type: "fieldChanged"; field: BudgetField; value: string }
  | { type: "minutesChanged"; minutes: string }
  | { type: "saved"; budget: TaskBudget };

export const initialTaskBudgetControlState: TaskBudgetControlState = {
  open: false,
  budget: null,
  draft: EMPTY_DRAFT,
  minutes: "",
  requests: createRequests(["load", "save", "extend"]),
};

export function taskBudgetControlReducer(
  state: TaskBudgetControlState,
  action: TaskBudgetControlAction,
): TaskBudgetControlState {
  if (isRequestAction<TaskBudgetRequest>(action))
    return setSlice(state, "requests", requestReducer(state.requests, action));
  switch (action.type) {
    case "openChanged":
      // Every open starts from empty fields, so an abandoned edit is never saved later.
      return { ...state, open: action.open, draft: EMPTY_DRAFT, minutes: "" };
    case "budgetLoaded":
      // A poll never touches what the operator is typing.
      return { ...state, budget: action.budget };
    case "fieldChanged":
      return { ...state, draft: { ...state.draft, [action.field]: action.value } };
    case "minutesChanged":
      return { ...state, minutes: action.minutes };
    case "saved":
      return { ...state, budget: action.budget, draft: EMPTY_DRAFT };
  }
}

/** The number in a field, undefined when it is empty, or null when the backend would refuse or misread it. */
export function parseBudgetField(field: BudgetField, text: string): number | null | undefined {
  const value = text.trim();
  if (value === "") return undefined;
  // Costs are stored in millionths: a smaller positive amount would round to 0, which means unlimited.
  const pattern = field === "cost_usd" ? /^\d+(\.\d{1,6})?$/ : /^\d+$/;
  if (!pattern.test(value)) return null;
  const n = Number(value);
  return n <= BUDGET_MAX[field] ? n : null;
}

/** Seconds for /extend, undefined when the field is empty, or null when it is out of range. */
export function parseExtendMinutes(text: string): number | null | undefined {
  const value = text.trim();
  if (value === "") return undefined;
  const n = /^\d+$/.test(value) ? Number(value) : 0;
  return n >= 1 && n <= EXTEND_MAX_MINUTES ? n * 60 : null;
}

/** The changed caps only, or null when a field is invalid or nothing differs from the current caps. */
export function budgetUpdate(draft: TaskBudgetDraft, budget: TaskBudget): TaskBudgetUpdate | null {
  const update: TaskBudgetUpdate = {};
  for (const field of BUDGET_FIELDS) {
    const value = parseBudgetField(field, draft[field]);
    if (value === null) return null;
    if (value !== undefined && value !== (budget[field] ?? 0)) update[field] = value;
  }
  return Object.keys(update).length > 0 ? update : null;
}

export type BudgetUsage = { cap: number | null; spent?: number; remaining?: number | null; percent?: number };

/** Cap and, while the task has a live ledger, spend for one dimension. Costs are in USD. */
export function budgetUsage(field: BudgetField, budget: TaskBudget): BudgetUsage {
  const cap = budget[field];
  const usd = (micros: number | null | undefined) => (micros == null ? micros : micros / 1_000_000);
  const [spent, remaining] = {
    tokens: [budget.spent_tokens, budget.remaining_tokens],
    turns: [budget.spent_turns, budget.remaining_turns],
    cost_usd: [usd(budget.spent_cost_micros), usd(budget.remaining_cost_micros)],
  }[field];
  if (spent == null) return { cap };
  return { cap, spent, remaining, percent: cap ? Math.min(100, (spent / cap) * 100) : undefined };
}
