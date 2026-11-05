import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import type {
  AgentToolResult,
  ThinkingLevel,
} from "@earendil-works/pi-agent-core";
import type {
  AgentToolUpdateCallback,
  ExtensionAPI,
  ExtensionToolContext,
} from "@earendil-works/pi-coding-agent";
import { throttle } from "es-toolkit/function";
import type PQueue from "p-queue";
import { type Static, Type } from "typebox";
import { type ChildSpec, resolveLauncher, type Subagent } from "./child.ts";
import { modelReport, summarize } from "./format.ts";
import type { Registry } from "./registry.ts";
import { renderIdsCall, renderResult, renderSubagentCall } from "./render.ts";
import { discoverRoles, type Role } from "./roles.ts";
import type { Settings } from "./settings.ts";
import { isSettled, type SubagentDetails } from "./types.ts";
import { addUsage, emptyUsage } from "./usage.ts";

const UPDATE_INTERVAL_MS = 250;
const TICK_INTERVAL_MS = 1000;

const WaitMinutes = Type.Optional(
  Type.Number({
    minimum: 0,
    description:
      "Return after this many minutes; unfinished children keep running. Omit to wait for all",
  }),
);

const TaskInput = Type.Object({
  agent: Type.String({ description: "Role name" }),
  task: Type.String({
    description: "Self-contained task; the child cannot see this conversation",
  }),
  cwd: Type.Optional(
    Type.String({ description: "Working directory, relative to the call cwd" }),
  ),
});

const SubagentParams = Type.Object({
  tasks: Type.Array(TaskInput, {
    minItems: 1,
    description: "Tasks to run in parallel",
  }),
  cwd: Type.Optional(
    Type.String({ description: "Default working directory for all tasks" }),
  ),
  waitMinutes: WaitMinutes,
});

const WaitParams = Type.Object({
  ids: Type.Optional(
    Type.Array(Type.String(), {
      description: "Child ids; default: every child not yet reported",
    }),
  ),
  waitMinutes: WaitMinutes,
});

const SteerParams = Type.Object({
  id: Type.String({ description: "Child id" }),
  message: Type.String({
    description: "Delivered after the child's current tool call finishes",
  }),
});

const AbortParams = Type.Object({
  ids: Type.Array(Type.String(), { minItems: 1, description: "Child ids" }),
});

type TaskInput = Static<typeof TaskInput>;
type Result = AgentToolResult<SubagentDetails>;
type OnUpdate = AgentToolUpdateCallback<SubagentDetails> | undefined;

export interface ToolDeps {
  queue: PQueue;
  registry: Registry;
  childEnv: string;
  readSettings: () => Settings;
}

interface Inherited {
  model?: string;
  thinking?: ThinkingLevel;
}

function textResult(text: string, isError = false): Result {
  return { content: [{ type: "text", text }], details: { tasks: [] }, isError };
}

function resolveDir(base: string, dir: string | undefined): string {
  if (!dir) return base;
  const clean = dir.replace(/^@/, "");
  const expanded =
    clean === "~" || clean.startsWith("~/")
      ? os.homedir() + clean.slice(1)
      : clean;
  return path.resolve(base, expanded);
}

function childSpec(
  role: Role,
  input: TaskInput,
  settings: Settings,
  baseCwd: string,
  inherited: Inherited,
): ChildSpec {
  const override = settings.agentOverrides[role.name] ?? {};
  const pinnedModel = override.model ?? role.model ?? settings.defaultModel;
  return {
    task: input.task,
    cwd: resolveDir(baseCwd, input.cwd),
    model: pinnedModel ?? inherited.model,
    thinking:
      override.thinking ??
      role.thinking ??
      settings.defaultThinking ??
      (pinnedModel ? undefined : inherited.thinking),
    tools: override.tools ?? role.tools,
    extensions:
      override.extensions ?? role.extensions ?? settings.defaultExtensions,
    systemPrompt: role.prompt || undefined,
  };
}

function spillToTemp(): (id: string, output: string) => string {
  let dir: string | undefined;
  return (id, output) => {
    dir ??= fs.mkdtempSync(path.join(os.tmpdir(), "pi-subagent-"));
    const file = path.join(dir, `${id}.md`);
    fs.writeFileSync(file, output);
    return file;
  };
}

function describeRoles(roles: ReadonlyMap<string, Role>): string {
  if (!roles.size) return "No roles installed.";
  const lines = [...roles.values()].map(
    (role) =>
      `- ${role.name}${role.description ? `: ${role.description}` : ""}`,
  );
  return ["Roles:", ...lines].join("\n");
}

async function waitFor(
  children: readonly Subagent[],
  waitMinutes: number | undefined,
  signal: AbortSignal | undefined,
): Promise<void> {
  const all = Promise.all(children.map((child) => child.done));
  const abortAll = () => {
    for (const child of children) child.abort();
  };
  if (signal?.aborted) abortAll();
  else signal?.addEventListener("abort", abortAll, { once: true });
  const timer = new AbortController();
  try {
    if (waitMinutes === undefined || signal?.aborted) {
      await all;
      return;
    }
    await Promise.race([
      all,
      sleep(waitMinutes * 60_000, undefined, { signal: timer.signal }).catch(
        () => {},
      ),
    ]);
    if (signal?.aborted) await all;
  } finally {
    timer.abort();
    signal?.removeEventListener("abort", abortAll);
  }
}

function report(children: readonly Subagent[]): Result {
  const fresh = children.filter((child) => child.finished && !child.delivered);
  const usage = fresh.reduce(
    (total, child) => addUsage(total, child.state.usage),
    emptyUsage(),
  );
  for (const child of fresh) child.delivered = true;
  const tasks = children.map((child) => ({ ...child.state }));
  return {
    content: [{ type: "text", text: modelReport(tasks, spillToTemp()) }],
    details: { tasks },
    usage,
    isError:
      tasks.every((task) => isSettled(task.status)) &&
      tasks.every((task) => task.status !== "ok"),
  };
}

async function watch(
  children: readonly Subagent[],
  waitMinutes: number | undefined,
  signal: AbortSignal | undefined,
  onUpdate: OnUpdate,
): Promise<Result> {
  const emit = throttle(() => {
    const tasks = children.map((child) => ({ ...child.state }));
    onUpdate?.({
      content: [{ type: "text", text: summarize(tasks) }],
      details: { tasks },
    });
  }, UPDATE_INTERVAL_MS);
  const unsubscribe = children.map((child) => child.subscribe(emit));
  const ticker = setInterval(emit, TICK_INTERVAL_MS);
  emit();
  try {
    await waitFor(children, waitMinutes, signal);
  } finally {
    clearInterval(ticker);
    for (const stop of unsubscribe) stop();
    emit.cancel();
  }
  return report(children);
}

function lookup(
  registry: Registry,
  ids: readonly string[],
): { children: Subagent[]; missing: string[] } {
  const children: Subagent[] = [];
  const missing: string[] = [];
  for (const id of new Set(ids)) {
    const child = registry.get(id);
    if (child) children.push(child);
    else missing.push(id);
  }
  return { children, missing };
}

async function runSubagents(
  deps: ToolDeps,
  params: Static<typeof SubagentParams>,
  signal: AbortSignal | undefined,
  onUpdate: OnUpdate,
  ctx: ExtensionToolContext,
): Promise<Result> {
  const settings = deps.readSettings();
  deps.queue.concurrency = settings.concurrency;
  const { roles } = discoverRoles(
    ctx.cwd,
    settings.agentScope,
    ctx.isProjectTrusted(),
  );
  const unknown = [...new Set(params.tasks.map((task) => task.agent))].filter(
    (name) => !roles.has(name),
  );
  if (unknown.length) {
    const available = [...roles.keys()].join(", ") || "none";
    return textResult(
      `unknown agent: ${unknown.join(", ")}\navailable: ${available}`,
      true,
    );
  }

  const baseCwd = resolveDir(ctx.cwd, params.cwd);
  const inherited: Inherited = {
    model: ctx.model ? `${ctx.model.provider}/${ctx.model.id}` : undefined,
    thinking: ctx.thinkingLevel,
  };
  const launcher = resolveLauncher(settings.piBinary);
  const env = { ...process.env, [deps.childEnv]: "1" };
  const children = params.tasks.map((input) =>
    deps.registry.create(
      input.agent,
      childSpec(
        roles.get(input.agent) as Role,
        input,
        settings,
        baseCwd,
        inherited,
      ),
      launcher,
      env,
      deps.queue,
    ),
  );
  return watch(children, params.waitMinutes, signal, onUpdate);
}

export function registerTools(
  pi: ExtensionAPI,
  deps: ToolDeps,
  roles: ReadonlyMap<string, Role>,
): void {
  pi.registerTool({
    name: "subagent",
    label: "Subagent",
    description: `Run isolated child agents in parallel and return their final reports.\n${describeRoles(roles)}`,
    promptSnippet:
      "Run isolated subagents in parallel for scouting, implementation, or review",
    promptGuidelines: [
      "Use subagent when work splits into independent tasks that benefit from separate context windows.",
      "subagent children cannot see this conversation: put the files, findings, and constraints each task needs into its task text.",
      "subagent with waitMinutes returns early while children keep running; collect them with subagent_wait, redirect one with subagent_steer, or stop one with subagent_abort.",
    ],
    parameters: SubagentParams,
    execute: (_id, params, signal, onUpdate, ctx) =>
      runSubagents(deps, params, signal, onUpdate, ctx),
    renderCall: renderSubagentCall,
    renderResult,
  });

  pi.registerTool({
    name: "subagent_wait",
    label: "Subagent wait",
    description:
      "Wait for subagent children and return their reports. Reports are delivered once unless ids are given",
    parameters: WaitParams,
    async execute(_id, params, signal, onUpdate) {
      const explicit = params.ids?.length
        ? lookup(deps.registry, params.ids)
        : { children: deps.registry.unreported(), missing: [] };
      if (explicit.missing.length) {
        return textResult(
          `unknown subagent: ${explicit.missing.join(", ")}`,
          true,
        );
      }
      if (!explicit.children.length)
        return textResult("no subagents to wait for");
      return watch(explicit.children, params.waitMinutes, signal, onUpdate);
    },
    renderCall: renderIdsCall("subagent_wait"),
    renderResult,
  });

  pi.registerTool({
    name: "subagent_steer",
    label: "Subagent steer",
    description:
      "Send a message to a running subagent child; it arrives after the child's current tool call finishes",
    parameters: SteerParams,
    async execute(_id, params) {
      const child = deps.registry.get(params.id);
      if (!child) return textResult(`unknown subagent: ${params.id}`, true);
      const sent = child.steer(params.message);
      return {
        content: [
          {
            type: "text",
            text: sent
              ? `steered ${params.id}; delivered after its current tool call`
              : `${params.id} is ${child.state.status}, not steered`,
          },
        ],
        details: { tasks: [{ ...child.state }] },
        isError: !sent,
      };
    },
    renderCall: renderIdsCall("subagent_steer"),
    renderResult,
  });

  pi.registerTool({
    name: "subagent_abort",
    label: "Subagent abort",
    description: "Abort subagent children and return what they produced",
    parameters: AbortParams,
    async execute(_id, params, signal, onUpdate) {
      const { children, missing } = lookup(deps.registry, params.ids);
      if (missing.length) {
        return textResult(`unknown subagent: ${missing.join(", ")}`, true);
      }
      for (const child of children) child.abort();
      return watch(children, undefined, signal, onUpdate);
    },
    renderCall: renderIdsCall("subagent_abort"),
    renderResult,
  });
}
