import {
  budgetUpdate,
  budgetUsage,
  initialTaskBudgetControlState,
  parseBudgetField,
  parseExtendMinutes,
  taskBudgetControlReducer,
} from "./task-budget-control.reducer.ts";
import assert from "node:assert/strict";
import test from "node:test";

const budget = { id: "7", tokens: 1000, turns: null, cost_micros: 2_500_000, cost_usd: 2.5 };
const draft = (patch) => ({ tokens: "", turns: "", cost_usd: "", ...patch });

test("fields follow the backend bounds, and empty means unchanged", () => {
  assert.equal(parseBudgetField("tokens", " "), undefined);
  assert.equal(parseBudgetField("tokens", "0"), 0);
  assert.equal(parseBudgetField("tokens", "50000000000"), 50_000_000_000);
  assert.equal(parseBudgetField("tokens", "50000000001"), null);
  assert.equal(parseBudgetField("turns", "1000001"), null);
  assert.equal(parseBudgetField("cost_usd", "100000"), 100_000);
  assert.equal(parseBudgetField("cost_usd", "100000.01"), null);
  for (const text of ["-1", "1.5", "1e3", "abc"]) assert.equal(parseBudgetField("turns", text), null);
});

test("a cost too small to store is refused instead of rounding to unlimited", () => {
  assert.equal(parseBudgetField("cost_usd", "0.000001"), 0.000001);
  assert.equal(parseBudgetField("cost_usd", "0.0000001"), null);
});

test("extend minutes become seconds within one call's limit", () => {
  assert.equal(parseExtendMinutes(""), undefined);
  assert.equal(parseExtendMinutes("1"), 60);
  assert.equal(parseExtendMinutes("360"), 21_600);
  for (const text of ["0", "361", "1.5", "-5"]) assert.equal(parseExtendMinutes(text), null);
});

test("only changed caps are sent", () => {
  assert.deepEqual(budgetUpdate(draft({ tokens: "2000" }), budget), { tokens: 2000 });
  assert.deepEqual(budgetUpdate(draft({ tokens: "0", cost_usd: "2.5" }), budget), { tokens: 0 });
  // Same caps, including 0 for an already unlimited dimension.
  assert.equal(budgetUpdate(draft({ tokens: "1000", turns: "0" }), budget), null);
  assert.equal(budgetUpdate(draft({}), budget), null);
  // One invalid field blocks the whole save.
  assert.equal(budgetUpdate(draft({ tokens: "2000", turns: "x" }), budget), null);
});

test("usage needs a live ledger, and an unlimited cap has no percentage", () => {
  assert.deepEqual(budgetUsage("tokens", budget), { cap: 1000 });
  const live = {
    ...budget,
    spent_tokens: 1500,
    remaining_tokens: 0,
    spent_turns: 4,
    remaining_turns: null,
    spent_cost_micros: 500_000,
    remaining_cost_micros: 2_000_000,
  };
  assert.deepEqual(budgetUsage("tokens", live), { cap: 1000, spent: 1500, remaining: 0, percent: 100 });
  assert.deepEqual(budgetUsage("turns", live), { cap: null, spent: 4, remaining: null, percent: undefined });
  assert.deepEqual(budgetUsage("cost_usd", live), { cap: 2.5, spent: 0.5, remaining: 2, percent: 20 });
});

test("a poll keeps the draft; saving and reopening clear it", () => {
  const typed = taskBudgetControlReducer(initialTaskBudgetControlState, {
    type: "fieldChanged",
    field: "turns",
    value: "9",
  });
  assert.equal(taskBudgetControlReducer(typed, { type: "budgetLoaded", budget }).draft.turns, "9");
  assert.equal(taskBudgetControlReducer(typed, { type: "saved", budget }).draft.turns, "");
  assert.equal(taskBudgetControlReducer(typed, { type: "openChanged", open: true }).draft.turns, "");
});
