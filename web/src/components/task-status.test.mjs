import { createElement } from "react";

import { renderToStaticMarkup } from "react-dom/server";

import { StatusBadge } from "@/components/status-badge";
import { StatusText } from "@/components/status-text";
import { TaskStatusBadge, TaskStatusText } from "@/components/task-status";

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
  checkStatus({ status: "running" }, "taskDisplay", "running");
});
