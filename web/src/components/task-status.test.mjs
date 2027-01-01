import { createElement } from "react";

import { renderToStaticMarkup } from "react-dom/server";

import { StatusBadge } from "@/components/status-badge";
import { StatusText } from "@/components/status-text";
import { OracleScore, TaskLifecycleBadge, TaskOutcomeBadge, TaskStatusBadge, TaskStatusText } from "@/components/task-status";
import { statusMeta, taskDisplayStatusMeta } from "@/lib/status";

import assert from "node:assert/strict";
import test from "node:test";

function checkStatus(task, domain, value) {
  const render = (component, props) => renderToStaticMarkup(createElement(component, props));
  assert.equal(render(TaskStatusBadge, { task, dot: true }), render(StatusBadge, { domain, value, dot: true }));
  assert.equal(
    render(TaskStatusText, { task, className: "test" }),
    render(StatusText, { domain, value, className: "test" }),
  );
}

test("list badges keep lifecycle status even with a verified outcome", () => {
  for (const display_status of ["done", "early_stopped", "cancelled"]) {
    for (const verdict of ["solved", "unsolved", "unknown"]) {
      const task = { status: "done", display_status, verified_outcome: { verdict } };
      assert.equal(
        renderToStaticMarkup(createElement(TaskLifecycleBadge, { task, dot: true })),
        renderToStaticMarkup(createElement(StatusBadge, { domain: "taskDisplay", value: display_status, dot: true })),
      );
    }
  }
});

test("verdict-aware badges and text still show the oracle verdict", () => {
  for (const verdict of ["solved", "unsolved", "unknown"]) {
    checkStatus(
      { status: "cancelled", display_status: "cancelled", verified_outcome: { verdict } },
      "taskVerdict",
      verdict,
    );
  }
});

test("unverified tasks prefer the server display status and otherwise resolve the lifecycle", () => {
  checkStatus({ status: "failed", display_status: "cancelled", verified_outcome: null }, "taskDisplay", "cancelled");
  checkStatus({ status: "timeout", end_reason: "operator_cancelled" }, "taskDisplay", "cancelled");
  checkStatus({ status: "cancelled", display_status: "early_stopped" }, "taskDisplay", "early_stopped");
  checkStatus({ status: "running" }, "taskDisplay", "running");
});

test("task display labels and tones distinguish resource limits from failures", () => {
  for (const [key, label, tone] of [
    ["running", "Task running", "blue"],
    ["done", "Task ended", "slate"],
    ["early_stopped", "Early-stopped", "slate"],
    ["cancelled", "Cancelled", "amber"],
    ["timeout", "Timed out", "amber"],
    ["deadline_timeout", "Timed out", "amber"],
    ["budget_exhausted", "Budget exhausted", "amber"],
    ["failed", "Failed", "red"],
    ["blocked", "Failed", "red"],
    ["exhausted", "Task ended", "amber"],
    ["stopped", "Task ended", "amber"],
  ]) {
    assert.deepEqual(taskDisplayStatusMeta(key), { label, tone }, key);
  }
});

test("verified verdicts keep their own tones", () => {
  assert.equal(statusMeta("taskVerdict", "solved").tone, "green");
  assert.equal(statusMeta("taskVerdict", "unsolved").tone, "red");
  assert.equal(statusMeta("taskVerdict", "unknown").tone, "neutral");
});

test("oracle scores use one win condition regardless of agent goals", () => {
  for (const [verdict, expected] of [
    ["solved", "1/1"],
    ["unsolved", "0/1"],
    ["unknown", "0/1"],
    [null, "0/1"],
    [undefined, "0/1"],
  ]) {
    const task = { goals_met: 2, goals_total: 3, verified_outcome: verdict && { verdict } };
    const html = renderToStaticMarkup(createElement(OracleScore, { task }));
    assert.equal(html.replace(/<[^>]+>/g, ""), expected);
  }
});

test("outcome badge shows 완료 for solved and lifecycle (never 미해결) otherwise", () => {
  assert.equal(
    renderToStaticMarkup(createElement(TaskOutcomeBadge, { task: { status: "done", display_status: "done", verified_outcome: { verdict: "solved" } }, dot: true })),
    renderToStaticMarkup(createElement(StatusBadge, { domain: "taskVerdict", value: "solved", dot: true })),
  );
  for (const verified_outcome of [{ verdict: "unsolved" }, { verdict: "unknown" }, null]) {
    const task = { status: "failed", display_status: "cancelled", verified_outcome };
    assert.equal(
      renderToStaticMarkup(createElement(TaskOutcomeBadge, { task, dot: true })),
      renderToStaticMarkup(createElement(StatusBadge, { domain: "taskDisplay", value: "cancelled", dot: true })),
    );
  }
});
