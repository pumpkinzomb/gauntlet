import { dashboardPageReducer, initialDashboardPageState, sourceState } from "./dashboard-page.reducer.ts";
import assert from "node:assert/strict";
import test from "node:test";

const live = { ...initialDashboardPageState.live, findings: [{ id: 1, severity: "high" }], pending: [{ id: 9 }] };
const system = { ...initialDashboardPageState.system, assetCounts: { domain: 3 } };

test("unchanged live and system polls keep the same state", () => {
  const s = [
    { type: "liveLoaded", live },
    { type: "systemLoaded", system },
  ].reduce(dashboardPageReducer, initialDashboardPageState);
  const again = [
    { type: "liveLoaded", live: structuredClone(live) },
    { type: "systemLoaded", system: structuredClone(system) },
  ].reduce(dashboardPageReducer, s);
  assert.equal(again, s);
});

test("a poll that changes one nested field updates it", () => {
  const s = dashboardPageReducer(initialDashboardPageState, { type: "liveLoaded", live });
  const next = structuredClone(live);
  next.findings[0].severity = "low";
  assert.equal(dashboardPageReducer(s, { type: "liveLoaded", live: next }).live.findings[0].severity, "low");
});

test("a profile refresh keeps the selected ID across renames and falls back to All when it disappears", () => {
  const refresh = (state, llmProfiles) =>
    dashboardPageReducer(state, { type: "systemLoaded", system: { ...system, llmProfiles } });
  const profile = { id: "2", name: "Beta" };
  const selected = dashboardPageReducer(refresh(initialDashboardPageState, [profile]), {
    type: "tokenViewChanged",
    patch: { tab: 2, version: "new", days: 7 },
  });
  const renamed = refresh(selected, [{ ...profile, name: "Renamed" }]);
  assert.equal(renamed.tokenView, selected.tokenView);
  const defaultBucket = dashboardPageReducer(selected, { type: "tokenViewChanged", patch: { tab: null } });
  assert.equal(refresh(defaultBucket, []).tokenView.tab, null);

  for (const profiles of [[], [{ id: "3", name: "Renamed" }]]) {
    const next = refresh(renamed, profiles);
    assert.deepEqual(next.tokenView, { tab: "all", version: "new", days: 7 });
    assert.deepEqual(next.system.llmProfiles, profiles);
    assert.equal(refresh(next, [profile]).tokenView.tab, "all");
  }
});

test("a source that never answered is an error, not an empty value; one that did goes stale and recovers", () => {
  const failed = (state, at) => dashboardPageReducer(state, { type: "sourcesFailed", keys: ["pending"], at });
  assert.equal(sourceState(initialDashboardPageState.sources, "pending").status, "loading");
  const down = failed(initialDashboardPageState, 1);
  assert.equal(sourceState(down.sources, "pending").status, "error");
  assert.equal(failed(down, 2), down);

  const up = dashboardPageReducer(down, { type: "liveLoaded", live: { pending: [] } });
  assert.equal(sourceState(up.sources, "pending").status, "ok");
  assert.equal(sourceState(up.sources, "pending", "findings").status, "loading");

  const stale = failed(failed(up, 5), 9);
  assert.deepEqual(sourceState(stale.sources, "pending"), { status: "stale", since: 5 });
  const recovered = dashboardPageReducer(stale, { type: "liveLoaded", live: { pending: [] } });
  assert.equal(sourceState(recovered.sources, "pending").status, "ok");
});

test("a partial poll keeps the sources it did not bring", () => {
  const s = dashboardPageReducer(initialDashboardPageState, { type: "liveLoaded", live });
  const next = dashboardPageReducer(s, { type: "liveLoaded", live: { pending: [] } });
  assert.equal(next.live.findings, s.live.findings);
  assert.deepEqual(next.live.pending, []);
});

test("switching company drops the previous company's findings until the new ones load", () => {
  const s = dashboardPageReducer(initialDashboardPageState, { type: "liveLoaded", live });
  const next = dashboardPageReducer(s, { type: "companyChanged" });
  assert.deepEqual(next.live.findings, []);
  assert.equal(sourceState(next.sources, "findings").status, "loading");
  assert.equal(sourceState(next.sources, "pending").status, "ok");
  assert.equal(dashboardPageReducer(initialDashboardPageState, { type: "companyChanged" }), initialDashboardPageState);
});
