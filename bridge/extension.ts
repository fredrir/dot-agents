import type { TSchema } from "typebox";
import {
  type ExtensionAPI,
  type ExtensionCommandContext,
  type ExtensionContext,
  SessionManager,
} from "@earendil-works/pi-coding-agent";
import type { Tool, Worker } from "./gen/dotagents/v1/kernel_pb.ts";
import { joinKernel, type Kernel, startKernel } from "./kernel.ts";

const NAME = "dot-agents";

export default function dotAgents(pi: ExtensionAPI): void {
  let kernel: Kernel | undefined;
  let workers: Worker[] = [];
  let sent: Promise<unknown> = Promise.resolve();

  pi.on("session_start", async (_event, ctx) => {
    try {
      kernel = joinKernel() ?? (await startKernel(ctx));
      const { tools, sessionDir } = await kernel.client.attach({
        agentId: kernel.agentId,
      });
      for (const tool of tools) registerTool(tool, sessionDir);
      if (kernel.exited) void follow(kernel, ctx);
    } catch (error) {
      ctx.ui.notify(`${NAME}: ${message(error)}`, "error");
    }
  });

  pi.on("session_shutdown", async (_event, ctx) => {
    const closing = kernel;
    kernel = undefined;
    ctx.ui.setStatus(NAME, undefined);
    await closing?.stop?.();
  });

  pi.on("input", () => wake());

  function wake(): void {
    kernel?.client.wake({ agentId: kernel.agentId }).catch(() => {});
  }

  function registerTool(tool: Tool, sessionDir: string): void {
    pi.registerTool({
      name: tool.name,
      label: tool.label,
      description: tool.description,
      parameters: JSON.parse(tool.parametersJson) as TSchema,
      execute: async (toolCallId, params, signal, _onUpdate, ctx) => {
        if (tool.name === "wait_agent" && ctx.hasPendingMessages())
          return {
            content: [{ type: "text", text: "Stopped waiting." }],
            details: undefined,
          };
        // Waking keeps the reply, and any message in it. Canceling the call could lose one.
        signal?.addEventListener("abort", wake, { once: true });
        try {
          // pi runs the calls of one reply in parallel, but they build on each other. Marking
          // the tools as sequential would also hold up other tools in that reply, such as bash.
          const reply = sent.then(() =>
            call(
              tool.name,
              params,
              ctx,
              tool.name === "subagent_fork"
                ? copySession(ctx, toolCallId, sessionDir)
                : undefined,
            ),
          );
          if (tool.name !== "wait_agent") sent = reply.catch(() => {});
          const { text, isError } = await reply;
          return {
            content: [{ type: "text", text }],
            details: undefined,
            isError,
          };
        } finally {
          signal?.removeEventListener("abort", wake);
        }
      },
    });
  }

  async function call(
    name: string,
    args: unknown,
    ctx: ExtensionContext,
    forkSessionFile?: string,
  ) {
    if (!kernel) throw new Error(`${NAME} is not running`);
    return kernel.client.callTool({
      agentId: kernel.agentId,
      name,
      argumentsJson: JSON.stringify(args),
      model: ctx.model && `${ctx.model.provider}/${ctx.model.id}`,
      thinking: ctx.thinkingLevel,
      forkSessionFile,
    });
  }

  async function follow(from: Kernel, ctx: ExtensionContext): Promise<void> {
    let status: string | undefined;
    try {
      for await (const update of from.client.events({
        agentId: from.agentId,
      })) {
        if (kernel !== from) return;
        workers = update.workers;
        const next = summary(workers);
        if (next !== status) ctx.ui.setStatus(NAME, (status = next));
        if (update.messages.length)
          pi.sendMessage(
            {
              customType: NAME,
              content: update.messages.join("\n\n"),
              display: true,
            },
            { deliverAs: "steer", triggerTurn: true },
          );
      }
    } catch (error) {
      if (kernel !== from) return;
      const reason = (await from.exited) || message(error);
      kernel = undefined;
      ctx.ui.setStatus(NAME, undefined);
      ctx.ui.notify(
        `${NAME} stopped, and its workers with it: ${reason}`,
        "error",
      );
    }
  }

  pi.registerCommand(NAME, {
    description: "List, message or interrupt workers",
    handler: async (args, ctx) => {
      const [action, agent, ...words] = args.split(/\s+/).filter(Boolean);
      try {
        if (!action) await pick(ctx);
        else if (action === "message" && agent && words.length)
          await act(ctx, "send_message", { agent, message: words.join(" ") });
        else if (action === "interrupt" && agent)
          await act(ctx, "interrupt_agent", { agent });
        else
          ctx.ui.notify(
            `usage: /${NAME} [message <agent> <text> | interrupt <agent>]`,
            "warning",
          );
      } catch (error) {
        ctx.ui.notify(message(error), "error");
      }
    },
  });

  async function pick(ctx: ExtensionCommandContext): Promise<void> {
    if (!workers.length) return ctx.ui.notify("no workers", "info");
    const rows = workers.map(describe);
    const row = await ctx.ui.select(NAME, rows);
    const agent = workers[rows.indexOf(row ?? "")]?.name;
    if (!agent) return;
    const action = await ctx.ui.select(agent, ["message", "interrupt"]);
    if (action === "interrupt") return act(ctx, "interrupt_agent", { agent });
    if (action !== "message") return;
    const text = await ctx.ui.input(`message ${agent}`);
    if (text?.trim()) await act(ctx, "send_message", { agent, message: text });
  }

  async function act(
    ctx: ExtensionContext,
    tool: string,
    args: object,
  ): Promise<void> {
    const { text, isError } = await call(tool, args, ctx);
    ctx.ui.notify(text, isError ? "error" : "info");
  }
}

/** Copies the session up to, but not including, the message with this tool call. */
function copySession(
  ctx: ExtensionContext,
  toolCallId: string,
  sessionDir: string,
): string | undefined {
  const file = ctx.sessionManager.getSessionFile();
  const caller = ctx.sessionManager
    .getBranch()
    .findLast(
      (entry) =>
        entry.type === "message" &&
        entry.message.role === "assistant" &&
        entry.message.content.some(
          (block) => block.type === "toolCall" && block.id === toolCallId,
        ),
    );
  if (!file || !caller?.parentId) return undefined;
  return SessionManager.open(file, sessionDir).createBranchedSession(
    caller.parentId,
  );
}

function summary(workers: readonly Worker[]): string | undefined {
  const count = (...statuses: string[]) =>
    workers.filter((worker) => statuses.includes(worker.status)).length;
  const running = count("running", "waiting");
  const queued = count("queued");
  if (!running && !queued) return undefined;
  return `${running} running` + (queued ? `, ${queued} queued` : "");
}

function describe(worker: Worker): string {
  const kilo = (tokens: bigint) => `${Math.round(Number(tokens) / 1000)}k`;
  return [
    worker.name,
    worker.status,
    `${worker.turns} turns`,
    `↑${kilo(worker.inputTokens)} ↓${kilo(worker.outputTokens)}`,
    worker.tool,
  ]
    .filter(Boolean)
    .join("  ");
}

function message(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
