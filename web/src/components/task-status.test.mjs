import { createElement } from "react";

import { renderToStaticMarkup } from "react-dom/server";

import { StatusBadge } from "@/components/status-badge";
import { StatusText } from "@/components/status-text";
import { TaskStatusBadge, TaskStatusText } from "@/components/task-status";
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

test("a verdict overrides cancellation in both task status variants", () => {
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
