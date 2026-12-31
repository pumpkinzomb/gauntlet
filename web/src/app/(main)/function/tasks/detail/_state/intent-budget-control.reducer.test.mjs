import { initialIntentBudgetControlState, intentBudgetControlReducer } from "./intent-budget-control.reducer.ts";
import assert from "node:assert/strict";
import test from "node:test";

const budget = { id: "7", tokens: 1_500_000, turns: 60, cost_micros: 15_000_000, cost_usd: 15 };

test("a poll keeps the draft; saving clears it", () => {
  const typed = intentBudgetControlReducer(initialIntentBudgetControlState, {
    type: "fieldChanged",
    field: "turns",
    value: "90",
  });
  const polled = intentBudgetControlReducer(typed, { type: "budgetLoaded", budget });
  assert.equal(polled.draft.turns, "90");
  assert.deepEqual(polled.budget, budget);
  const saved = intentBudgetControlReducer(polled, { type: "saved", budget: { ...budget, turns: 90 } });
  assert.equal(saved.draft.turns, "");
  assert.equal(saved.budget.turns, 90);
});
