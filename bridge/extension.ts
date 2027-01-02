import type { TSchema } from "typebox";
import {
  type ExtensionAPI,
  type ExtensionCommandContext,
  type ExtensionContext,
  SessionManager,
} from "@earendil-works/pi-coding-agent";
import type { Message, Tool, Worker } from "./gen/dotagents/v1/kernel_pb.ts";
import { joinKernel, type Kernel, startKernel } from "./kernel.ts";

const NAME = "dot-agents";

export default function dotAgents(pi: ExtensionAPI): void {
  let kernel: Kernel | undefined;
  let workers: Worker[] = [];
  let unread: Message[] = [];
  let running = false;
  let endsWait: ((message: Message) => boolean) | undefined;
  let input = false;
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
    show(takeUnread(), false);
    await closing?.stop?.();
  });

  pi.on("input", () => {
    input = true;
    wake();
  });
  pi.on("turn_start", () => {
    input = false;
  });

  pi.on("agent_start", () => setRunning(true));
  pi.on("turn_end", (event) => {
    const content = takeUnread();
    if (!content) return undefined;
    return {
      entries: [
        ...event.entries,
        { type: "custom_message", customType: NAME, content, display: true },
      ],
      continue: true,
    };
  });
  pi.on("agent_settled", (event) => {
    setRunning(false);
    show(takeUnread(), !event.aborted);
  });

  function setRunning(busy: boolean): void {
    running = busy;
    const lead = kernel?.exited && kernel;
    if (lead)
      sent = sent
        .then(() => lead.client.setBusy({ agentId: lead.agentId, busy }))
        .catch(() => {});
  }

  function takeUnread(): string {
    const content = unread.map(({ text }) => text).join("\n\n");
    unread = [];
    return content;
  }

  function show(content: string, triggerTurn: boolean): void {
    if (content)
      pi.sendMessage(
        { customType: NAME, content, display: true },
        { triggerTurn },
      );
  }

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
        const before = sent;
        const send = async () => {
          await before;
          return tool.name === "wait_agent"
            ? wait(params, signal, ctx)
            : call(
                tool.name,
                params,
                ctx,
                tool.name === "subagent_fork"
                  ? copySession(ctx, toolCallId, sessionDir)
                  : undefined,
              );
        };
        const reply = send();
        if (tool.name !== "wait_agent") sent = reply.catch(() => {});
        const { text, isError } = await reply;
        return {
          content: [{ type: "text", text }],
          details: undefined,
          isError,
        };
      },
    });
  }

  async function wait(
    params: unknown,
    signal: AbortSignal | undefined,
    ctx: ExtensionContext,
  ) {
    const { agents = [] } = params as { agents?: string[] };
    const ends = ({ urgent }: Message) => urgent || !agents.length;
    let reply = { text: "", isError: false };
    if (!unread.some(ends) && !input && !ctx.hasPendingMessages()) {
      signal?.addEventListener("abort", wake, { once: true });
      endsWait = ends;
      try {
        reply = await call("wait_agent", params, ctx);
      } finally {
        endsWait = undefined;
        signal?.removeEventListener("abort", wake);
      }
    }
    const text = [takeUnread(), reply.text].filter(Boolean).join("\n\n");
    return { text: text || "Stopped waiting.", isError: reply.isError };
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
    let problem = "";
    try {
      const updates = from.client.events({ agentId: from.agentId });
      let first = true;
      for await (const update of updates) {
        if (kernel !== from) return;
        workers = update.workers;
        const next = summary(workers);
        if (next !== status) ctx.ui.setStatus(NAME, (status = next));
        unread.push(...update.messages);
        if (first) show(takeUnread(), false);
        else if (endsWait && unread.some(endsWait)) wake();
        else if (!running) show(takeUnread(), true);
        first = false;
      }
    } catch (error) {
      problem = message(error);
    }
    if (kernel !== from) return;
    kernel = undefined;
    workers = [];
    ctx.ui.setStatus(NAME, undefined);
    const reason = (await from.exited) || problem || "it was told to";
    ctx.ui.notify(
      `${NAME} stopped, and its workers with it: ${reason}. /reload starts it again.`,
      "error",
    );
  }

  pi.registerCommand(NAME, {
    description: "List, message or interrupt workers",
    handler: async (args, ctx) => {
      const [, action, agent, text] =
        /^\s*(\S*)\s*(\S*)\s*([\s\S]*)$/.exec(args) ?? [];
      try {
        if (!action) await pick(ctx);
        else if (action === "message" && agent && text)
          await act(ctx, "send_message", { agent, message: text });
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
