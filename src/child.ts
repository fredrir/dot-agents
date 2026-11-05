import { type ChildProcessWithoutNullStreams, spawn } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import type { ThinkingLevel } from "@earendil-works/pi-agent-core";
import type { AssistantMessage, StopReason } from "@earendil-works/pi-ai";
import type { JsonAgentSessionEvent } from "@earendil-works/pi-coding-agent";
import type PQueue from "p-queue";
import { lineReader, peekString } from "./jsonl.ts";
import { isSettled, type TaskState, type TaskStatus } from "./types.ts";
import { addUsage, emptyUsage } from "./usage.ts";

const ABORT_GRACE_MS = 2000;
const KILL_GRACE_MS = 3000;
const STDERR_TAIL_CHARS = 4000;
const TOOL_LABEL_CHARS = 60;
const SESSION_DIR = path.join(os.tmpdir(), "pi-subagent-sessions");
const TYPE_PREFIX = '{"type":"';
const MESSAGE_END_ROLE_PREFIX = '{"type":"message_end","message":{"role":"';
const TOOL_END_ID_PREFIX = '{"type":"tool_execution_end","toolCallId":"';
const PRIMARY_ARGS = [
  "command",
  "path",
  "file_path",
  "pattern",
  "url",
  "query",
];
const DIALOG_METHODS: ReadonlySet<string> = new Set([
  "select",
  "confirm",
  "input",
  "editor",
]);
const RELEVANT_RECORDS: ReadonlySet<string> = new Set([
  "response",
  "extension_ui_request",
  "message_end",
  "tool_execution_start",
  "tool_execution_end",
  "agent_settled",
]);

export interface Launcher {
  command: string;
  args: readonly string[];
}

export interface ChildSpec {
  task: string;
  cwd: string;
  model?: string;
  thinking?: ThinkingLevel;
  tools?: string[];
  extensions?: string[];
  systemPrompt?: string;
}

type ChildRecord =
  | Extract<
      JsonAgentSessionEvent,
      { type: "message_end" | "tool_execution_start" | "agent_settled" }
    >
  | { type: "tool_execution_end"; toolCallId: string }
  | { type: "extension_ui_request"; id: string; method: string }
  | {
      type: "response";
      command: string;
      success: boolean;
      error?: string;
      data?: { sessionFile?: string };
    };

interface LastTurn {
  stopReason?: StopReason;
  errorMessage?: string;
}

export function resolveLauncher(piBinary: string | null): Launcher {
  if (piBinary) return { command: piBinary, args: [] };
  const script = process.argv[1];
  if (script && !script.startsWith("/$bunfs/") && fs.existsSync(script)) {
    return { command: process.execPath, args: [script] };
  }
  const runtime = path.basename(process.execPath).toLowerCase();
  return /^(node|bun)(\.exe)?$/.test(runtime)
    ? { command: "pi", args: [] }
    : { command: process.execPath, args: [] };
}

function expandHome(entry: string): string {
  return entry === "~" || entry.startsWith("~/")
    ? os.homedir() + entry.slice(1)
    : entry;
}

function childArgs(spec: ChildSpec): string[] {
  const args = ["--mode", "rpc", "--session-dir", SESSION_DIR];
  if (spec.model) args.push("--model", spec.model);
  if (spec.thinking) args.push("--thinking", spec.thinking);
  if (spec.tools) args.push("--tools", spec.tools.join(","));
  if (spec.systemPrompt) args.push("--append-system-prompt", spec.systemPrompt);
  if (spec.extensions) {
    args.push("--no-extensions");
    for (const entry of spec.extensions) args.push("-e", expandHome(entry));
  }
  return args;
}

function isDirectory(dir: string): boolean {
  try {
    return fs.statSync(dir).isDirectory();
  } catch {
    return false;
  }
}

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

function toolLabel(name: string, args: unknown): string {
  const record =
    args && typeof args === "object" ? (args as Record<string, unknown>) : {};
  const primary = PRIMARY_ARGS.map((key) => record[key]).find(
    (value): value is string => typeof value === "string" && value.length > 0,
  );
  const label = primary
    ? `${name}: ${primary.replace(/\s+/g, " ").trim()}`
    : name;
  return label.length > TOOL_LABEL_CHARS
    ? `${label.slice(0, TOOL_LABEL_CHARS - 1)}…`
    : label;
}

function textOf(message: AssistantMessage): string {
  return message.content
    .flatMap((part) => (part.type === "text" ? [part.text] : []))
    .join("\n")
    .trim();
}

// Skips JSON.parse for streaming deltas, transcript dumps, and tool outputs, which dominate the stream.
function parseRecord(line: string): ChildRecord | undefined {
  if (!line) return undefined;
  const type = peekString(line, TYPE_PREFIX);
  if (type !== undefined && !RELEVANT_RECORDS.has(type)) return undefined;
  if (type === "message_end") {
    const role = peekString(line, MESSAGE_END_ROLE_PREFIX);
    if (role !== undefined && role !== "assistant") return undefined;
  }
  if (type === "tool_execution_end") {
    const toolCallId = peekString(line, TOOL_END_ID_PREFIX);
    if (toolCallId !== undefined) return { type, toolCallId };
  }
  try {
    return JSON.parse(line) as ChildRecord;
  } catch {
    return undefined;
  }
}

function joinDetail(...parts: (string | undefined)[]): string {
  return parts.filter(Boolean).join("\n\n");
}

export class Subagent {
  readonly state: TaskState;
  readonly done: Promise<void>;
  delivered = false;

  private readonly spec: ChildSpec;
  private readonly launcher: Launcher;
  private readonly env: NodeJS.ProcessEnv;
  private readonly queueSignal = new AbortController();
  private readonly listeners = new Set<() => void>();
  private readonly activeTools = new Map<string, string>();
  private readonly timers: NodeJS.Timeout[] = [];
  private child?: ChildProcessWithoutNullStreams;
  private abortRequested = false;
  private settledAborted = false;
  private promptError?: string;
  private last: LastTurn = {};
  private stderr = "";

  constructor(
    id: string,
    agent: string,
    spec: ChildSpec,
    launcher: Launcher,
    env: NodeJS.ProcessEnv,
    queue: PQueue,
  ) {
    this.state = {
      id,
      agent,
      status: "queued",
      turns: 0,
      toolCalls: 0,
      usage: emptyUsage(),
    };
    this.spec = spec;
    this.launcher = launcher;
    this.env = env;
    this.done = this.schedule(queue);
  }

  get finished(): boolean {
    return isSettled(this.state.status);
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  steer(message: string): boolean {
    if (this.state.status !== "running" || this.abortRequested) return false;
    return this.send({ type: "steer", message });
  }

  abort(): void {
    if (this.finished || this.abortRequested) return;
    this.abortRequested = true;
    if (!this.child) {
      this.queueSignal.abort();
      return;
    }
    this.send({ type: "abort" });
    this.timers.push(setTimeout(() => this.kill(), ABORT_GRACE_MS).unref());
  }

  kill(): void {
    this.abortRequested = true;
    this.queueSignal.abort();
    const child = this.child;
    if (!child || child.exitCode !== null || child.signalCode !== null) return;
    child.kill("SIGTERM");
    this.timers.push(
      setTimeout(() => child.kill("SIGKILL"), KILL_GRACE_MS).unref(),
    );
  }

  private changed(): void {
    for (const listener of this.listeners) listener();
  }

  private send(record: Record<string, unknown>): boolean {
    const stdin = this.child?.stdin;
    if (!stdin?.writable) return false;
    stdin.write(`${JSON.stringify(record)}\n`);
    return true;
  }

  private settle(status: TaskStatus, error?: string): void {
    this.state.status = status;
    this.state.error = error;
    this.state.currentTool = undefined;
    this.state.durationMs = this.state.startedAt
      ? Date.now() - this.state.startedAt
      : 0;
    this.changed();
  }

  // add() rejects on abort even while running, so wait for the child itself before settling.
  private async schedule(queue: PQueue): Promise<void> {
    let running: Promise<void> | undefined;
    const start = () => {
      running = this.run().catch((error: unknown) => {
        this.settle("failed", errorText(error));
      });
      return running;
    };
    await queue.add(start, { signal: this.queueSignal.signal }).catch(() => {});
    if (running) await running;
    else if (this.state.status === "queued") this.settle("aborted");
  }

  private async run(): Promise<void> {
    this.state.status = "running";
    this.state.startedAt = Date.now();
    this.changed();
    if (this.abortRequested) return this.settle("aborted");
    if (!isDirectory(this.spec.cwd)) {
      return this.settle("failed", `cwd not found: ${this.spec.cwd}`);
    }
    fs.mkdirSync(SESSION_DIR, { recursive: true });

    const exit = await new Promise<{
      code: number | null;
      signal: NodeJS.Signals | null;
      spawnError?: string;
    }>((resolve) => {
      const child = spawn(
        this.launcher.command,
        [...this.launcher.args, ...childArgs(this.spec)],
        { cwd: this.spec.cwd, env: this.env, stdio: ["pipe", "pipe", "pipe"] },
      );
      this.child = child;
      const lines = lineReader((line) => this.onLine(line));
      let spawnError: string | undefined;

      child.stdin.on("error", () => {});
      child.stdout.setEncoding("utf8").on("data", lines.push);
      child.stderr.setEncoding("utf8").on("data", (chunk: string) => {
        this.stderr = (this.stderr + chunk).slice(-STDERR_TAIL_CHARS);
      });
      child.on("error", (error) => {
        spawnError = error.message;
      });
      child.on("close", (code, signal) => {
        lines.end();
        for (const timer of this.timers) clearTimeout(timer);
        resolve({ code, signal, spawnError });
      });

      this.send({ type: "prompt", message: this.spec.task });
      this.send({ type: "get_state" });
    });

    if (
      this.abortRequested ||
      this.settledAborted ||
      this.last.stopReason === "aborted"
    ) {
      return this.settle("aborted");
    }
    const stderr = this.stderr.trim();
    if (exit.spawnError) {
      return this.settle("failed", joinDetail(exit.spawnError, stderr));
    }
    if (this.promptError) {
      return this.settle("failed", joinDetail(this.promptError, stderr));
    }
    if (exit.code !== 0) {
      const reason =
        this.last.errorMessage ?? `exit ${exit.code ?? exit.signal}`;
      return this.settle("failed", joinDetail(reason, stderr));
    }
    if (this.last.stopReason === "error") {
      const reason = this.last.errorMessage ?? "model error";
      return this.settle("failed", joinDetail(reason, stderr));
    }
    if (!this.state.output) {
      return this.settle("failed", joinDetail("no output", stderr));
    }
    this.settle("ok");
  }

  private onLine(line: string): void {
    const record = parseRecord(line);
    if (!record) return;
    switch (record.type) {
      case "response":
        if (record.command === "get_state") {
          this.state.sessionFile = record.data?.sessionFile;
        } else if (record.command === "prompt" && !record.success) {
          this.promptError = record.error ?? "prompt rejected";
          this.child?.stdin.end();
        }
        return;
      case "extension_ui_request":
        if (DIALOG_METHODS.has(record.method)) {
          this.send({
            type: "extension_ui_response",
            id: record.id,
            cancelled: true,
          });
        }
        return;
      case "message_end":
        if (record.message.role === "assistant")
          this.onAssistant(record.message);
        return;
      case "tool_execution_start": {
        const label = toolLabel(record.toolName, record.args);
        this.state.toolCalls++;
        this.activeTools.set(record.toolCallId, label);
        this.state.currentTool = label;
        this.changed();
        return;
      }
      case "tool_execution_end":
        this.activeTools.delete(record.toolCallId);
        this.state.currentTool = [...this.activeTools.values()].at(-1);
        this.changed();
        return;
      case "agent_settled":
        this.settledAborted ||= record.aborted;
        this.child?.stdin.end();
        return;
    }
  }

  private onAssistant(message: AssistantMessage): void {
    this.state.turns++;
    this.state.model = message.model;
    addUsage(this.state.usage, message.usage);
    this.last = {
      stopReason: message.stopReason,
      errorMessage: message.errorMessage,
    };
    const text = textOf(message);
    if (text) this.state.output = text;
    this.changed();
  }
}
