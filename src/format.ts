import {
  DEFAULT_MAX_BYTES,
  DEFAULT_MAX_LINES,
  formatSize,
  truncateHead,
} from "@earendil-works/pi-coding-agent";
import { isSettled, type TaskState, type TaskStatus } from "./types.ts";

const SUMMARY_ORDER: readonly TaskStatus[] = [
  "ok",
  "failed",
  "aborted",
  "running",
  "queued",
];

export function plural(count: number, noun: string): string {
  return `${count} ${noun}${count === 1 ? "" : "s"}`;
}

export function formatTokens(count: number): string {
  if (count < 1000) return String(count);
  if (count < 10_000) return `${(count / 1000).toFixed(1)}k`;
  if (count < 1_000_000) return `${Math.round(count / 1000)}k`;
  return `${(count / 1_000_000).toFixed(1)}M`;
}

export function formatDuration(ms: number): string {
  const seconds = Math.round(ms / 1000);
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60)
    return `${minutes}m${String(seconds % 60).padStart(2, "0")}s`;
  return `${Math.floor(minutes / 60)}h${String(minutes % 60).padStart(2, "0")}m`;
}

export function elapsedMs(task: TaskState, now = Date.now()): number {
  return task.durationMs ?? (task.startedAt ? now - task.startedAt : 0);
}

export function statsLine(task: TaskState, now?: number): string {
  const parts = [formatDuration(elapsedMs(task, now))];
  if (task.turns) parts.push(plural(task.turns, "turn"));
  if (task.toolCalls) parts.push(plural(task.toolCalls, "tool"));
  if (task.usage.input || task.usage.output) {
    parts.push(
      `↑${formatTokens(task.usage.input)} ↓${formatTokens(task.usage.output)}`,
    );
  }
  if (task.usage.cost.total) parts.push(`$${task.usage.cost.total.toFixed(3)}`);
  return parts.join("  ");
}

export function countStatuses(
  tasks: readonly TaskState[],
): Record<TaskStatus, number> {
  const counts: Record<TaskStatus, number> = {
    queued: 0,
    running: 0,
    ok: 0,
    failed: 0,
    aborted: 0,
  };
  for (const task of tasks) counts[task.status]++;
  return counts;
}

export function summarize(tasks: readonly TaskState[]): string {
  const counts = countStatuses(tasks);
  return SUMMARY_ORDER.filter((status) => counts[status] || status === "ok")
    .map((status) => `${counts[status]} ${status}`)
    .join(", ");
}

function clampOutput(output: string, spill: () => string): string {
  const head = truncateHead(output, {
    maxBytes: DEFAULT_MAX_BYTES,
    maxLines: DEFAULT_MAX_LINES,
  });
  if (!head.truncated) return output;
  const kept = `${head.outputLines} of ${head.totalLines} lines, ${formatSize(head.outputBytes)} of ${formatSize(head.totalBytes)}`;
  return `${head.content}\n\n[truncated: ${kept}; full output: ${spill()}]`;
}

function taskSection(
  task: TaskState,
  spill: (id: string, output: string) => string,
  now: number,
): string {
  const facts = [formatDuration(elapsedMs(task, now)), task.currentTool];
  const lines = [
    `### ${task.id}: ${task.status} (${facts.filter(Boolean).join(", ")})`,
  ];
  if (task.sessionFile) lines.push(`session: ${task.sessionFile}`);
  if (!isSettled(task.status)) return lines.join("\n");
  const output =
    task.output &&
    clampOutput(task.output, () => spill(task.id, task.output ?? ""));
  const body = [task.error, output].filter(Boolean).join("\n\n");
  return `${lines.join("\n")}\n\n${body || "(no output)"}`;
}

export function modelReport(
  tasks: readonly TaskState[],
  spill: (id: string, output: string) => string,
): string {
  const now = Date.now();
  const wallMs = Math.max(0, ...tasks.map((task) => elapsedMs(task, now)));
  const sections = [
    `${plural(tasks.length, "task")}: ${summarize(tasks)} (${formatDuration(wallMs)})`,
    ...tasks.map((task) => taskSection(task, spill, now)),
  ];
  const pending = tasks.filter((task) => !isSettled(task.status));
  if (pending.length) {
    const ids = pending.map((task) => task.id).join(", ");
    sections.push(
      `Still running: ${ids}. Use subagent_wait, subagent_steer or subagent_abort.`,
    );
  }
  return sections.join("\n\n");
}
