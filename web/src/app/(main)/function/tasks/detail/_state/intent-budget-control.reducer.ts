import {
  createRequests,
  isRequestAction,
  type RequestAction,
  type Requests,
  requestReducer,
} from "@/lib/reducers/request";
import { setSlice } from "@/lib/reducers/slice";
import type { IntentBudget } from "@/lib/types";

// POST /tasks/{id}/intent-budget has the bounds of the task budget, so parsing is shared with it.
import type { BudgetField, TaskBudgetDraft } from "./task-budget-control.reducer";

const EMPTY_DRAFT: TaskBudgetDraft = { tokens: "", turns: "", cost_usd: "" };

type IntentBudgetRequest = "load" | "save";

export type IntentBudgetControlState = {
  /** Last server snapshot; null until the first load succeeds. */
  budget: IntentBudget | null;
  draft: TaskBudgetDraft;
  requests: Requests<IntentBudgetRequest>;
};

export type IntentBudgetControlAction =
  | RequestAction<IntentBudgetRequest>
  | { type: "budgetLoaded"; budget: IntentBudget }
  | { type: "fieldChanged"; field: BudgetField; value: string }
  | { type: "saved"; budget: IntentBudget };

export const initialIntentBudgetControlState: IntentBudgetControlState = {
  budget: null,
  draft: EMPTY_DRAFT,
  requests: createRequests(["load", "save"]),
};

export function intentBudgetControlReducer(
  state: IntentBudgetControlState,
  action: IntentBudgetControlAction,
): IntentBudgetControlState {
  if (isRequestAction<IntentBudgetRequest>(action))
    return setSlice(state, "requests", requestReducer(state.requests, action));
  switch (action.type) {
    case "budgetLoaded":
      // A poll never touches what the operator is typing.
      return { ...state, budget: action.budget };
    case "fieldChanged":
      return { ...state, draft: { ...state.draft, [action.field]: action.value } };
    case "saved":
      return { ...state, budget: action.budget, draft: EMPTY_DRAFT };
  }
}
