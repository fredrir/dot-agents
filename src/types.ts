import type { Usage } from "@earendil-works/pi-ai";

export type TaskStatus = "queued" | "running" | "ok" | "failed" | "aborted";

export interface TaskState {
  id: string;
  agent: string;
  status: TaskStatus;
  turns: number;
  toolCalls: number;
  usage: Usage;
  model?: string;
  currentTool?: string;
  sessionFile?: string;
  startedAt?: number;
  durationMs?: number;
  output?: string;
  error?: string;
}

export interface SubagentDetails {
  tasks: TaskState[];
}

export function isSettled(status: TaskStatus): boolean {
  return status === "ok" || status === "failed" || status === "aborted";
}
