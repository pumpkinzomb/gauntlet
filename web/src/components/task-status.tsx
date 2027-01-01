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

export function TaskStatusBadge({ task, ...props }: TaskStatusProps & { dot?: boolean }) {
  return <StatusBadge {...taskStatusProps(task)} {...props} />;
}

export function TaskStatusText({ task, ...props }: TaskStatusProps) {
  return <StatusText {...taskStatusProps(task)} {...props} />;
}
