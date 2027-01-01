import { StatusBadge } from "@/components/status-badge";
import { StatusText } from "@/components/status-text";
import { taskDisplayStatus } from "@/lib/status";
import type { Task } from "@/lib/types";

type TaskStatusProps = {
  task: Pick<Task, "display_status" | "end_reason" | "verified_outcome"> & { status: string };
  className?: string;
};

function taskStatusProps(task: TaskStatusProps["task"]) {
  return task.verified_outcome
    ? { domain: "taskVerdict" as const, value: task.verified_outcome.verdict }
    : { domain: "taskDisplay" as const, value: taskDisplayStatus(task) };
}

export function TaskLifecycleBadge({ task, dot }: { task: Parameters<typeof taskDisplayStatus>[0]; dot?: boolean }) {
  return <StatusBadge domain="taskDisplay" value={taskDisplayStatus(task)} dot={dot} />;
}

export function TaskOutcomeBadge({ task, dot }: { task: TaskStatusProps["task"]; dot?: boolean }) {
  // Solved surfaces success as 완료; everything else shows its lifecycle
  // (종료/조기종료/취소/예산소진/시간초과/실패). Unsolved is conveyed by that
  // lifecycle plus the oracle-score column, never a 미해결 status chip.
  if (task.verified_outcome?.verdict === "solved") {
    return <StatusBadge domain="taskVerdict" value="solved" dot={dot} />;
  }
  return <StatusBadge domain="taskDisplay" value={taskDisplayStatus(task)} dot={dot} />;
}

export function TaskStatusBadge({ task, ...props }: TaskStatusProps & { dot?: boolean }) {
  return <StatusBadge {...taskStatusProps(task)} {...props} />;
}

export function TaskStatusText({ task, ...props }: TaskStatusProps) {
  return <StatusText {...taskStatusProps(task)} {...props} />;
}

export function OracleScore({ task }: { task: Pick<Task, "verified_outcome"> }) {
  const verdict = task.verified_outcome?.verdict;
  // The oracle checks one win condition, independent of the agent’s goal count.
  if (verdict === "solved") return <span className="text-success text-xs tabular-nums">1/1</span>;
  if (verdict === "unsolved") return <span className="text-danger text-xs tabular-nums">0/1</span>;
  // Not yet graded: show the 0/1 baseline (matches the agent-score fraction) rather than a dash.
  return <span className="text-muted-foreground text-xs tabular-nums">0/1</span>;
}
