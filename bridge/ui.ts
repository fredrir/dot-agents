import type {
  ExtensionAPI,
  ExtensionCommandContext,
} from "@earendil-works/pi-coding-agent";
import { getMarkdownTheme } from "@earendil-works/pi-coding-agent";
import { Container, Markdown, Text } from "@earendil-works/pi-tui";
import { throttle } from "es-toolkit/function";
import { errorText } from "./client.ts";
import { type Delivered, MESSAGE_TYPE } from "./delivery.ts";
import type { AgentView } from "./gen/dotagents/v1/kernel_pb.ts";
import { type Session } from "./session.ts";
import { sanitize } from "./security.ts";

const STATUS_KEY = "dot-agents";
const STATUS_INTERVAL_MS = 500;
const WORKING: ReadonlySet<string> = new Set(["queued", "starting", "running"]);
const USAGE = "usage: /dot-agents [message <agent> <text> | interrupt <agent>]";

function plural(count: number, noun: string): string {
  return `${count} ${noun}${count === 1 ? "" : "s"}`;
}

function tokens(count: bigint): string {
  const n = Number(count);
  if (n < 1000) return String(n);
  if (n < 1_000_000) return `${Math.round(n / 1000)}k`;
  return `${(n / 1_000_000).toFixed(1)}M`;
}

function describe(agent: AgentView): string {
  const usage = agent.usage
    ? `↑${tokens(agent.usage.input + agent.usage.cacheRead)} ↓${tokens(agent.usage.output)}`
    : "";
  return [
    agent.name,
    agent.status,
    plural(Number(agent.turns), "turn"),
    usage,
    agent.currentTool,
  ]
    .filter(Boolean)
    .map((part) => sanitize.text(part))
    .join("  ");
}

export function statusUpdater(
  current: () => Session | undefined,
): (() => void) & { cancel: () => void } {
  return throttle(() => {
    const session = current();
    if (!session?.ui) return;
    const working = [...session.views.values()].filter(
      (agent) => agent.depth > 0 && WORKING.has(agent.status),
    ).length;
    session.ui.setStatus(
      STATUS_KEY,
      working ? `${plural(working, "agent")} working` : undefined,
    );
  }, STATUS_INTERVAL_MS);
}

export function clearStatus(session: Session): void {
  session.ui?.setStatus(STATUS_KEY, undefined);
}

export function registerRenderer(pi: ExtensionAPI): void {
  pi.registerMessageRenderer<Delivered>(
    MESSAGE_TYPE,
    (message, _options, theme) => {
      const container = new Container();
      const from = message.details?.sender
        ? `from ${sanitize.text(message.details.sender)}`
        : sanitize.text(message.details?.kind ?? "message");
      container.addChild(
        new Text(theme.fg("accent", `dot-agents  ${from}`), 0, 0),
      );
      const body =
        typeof message.content === "string"
          ? message.content
          : message.content
              .flatMap((part) => (part.type === "text" ? [part.text] : []))
              .join("\n\n");
      container.addChild(
        new Markdown(sanitize.markdown(body), 2, 0, getMarkdownTheme()),
      );
      return container;
    },
  );
}

async function pick(
  ctx: ExtensionCommandContext,
  session: Session,
): Promise<void> {
  const { agents } = await session.client.snapshot({ caller: session.caller });
  const children = agents.filter((agent) => agent.depth > 0);
  if (!children.length) return ctx.ui.notify("no agents", "info");
  const labels = children.map(describe);
  const picked = await ctx.ui.select("dot-agents", labels);
  const agent = picked ? children[labels.indexOf(picked)] : undefined;
  if (!agent) return;
  const name = sanitize.text(agent.name);
  const action = await ctx.ui.select(name, ["message", "interrupt"]);
  if (action === "interrupt") return interrupt(ctx, session, name);
  if (action !== "message") return;
  const text = await ctx.ui.input(`message ${name}`);
  if (text?.trim()) await message(ctx, session, name, text.trim());
}

async function message(
  ctx: ExtensionCommandContext,
  session: Session,
  agent: string,
  text: string,
): Promise<void> {
  await session.client.sendUserMessage({ caller: session.caller, agent, text });
  ctx.ui.notify(`sent to ${sanitize.text(agent)}`, "info");
}

async function interrupt(
  ctx: ExtensionCommandContext,
  session: Session,
  agent: string,
): Promise<void> {
  await session.client.interrupt({ caller: session.caller, agent });
  ctx.ui.notify(`interrupting ${sanitize.text(agent)}`, "info");
}

export function registerCommand(
  pi: ExtensionAPI,
  current: () => Session | undefined,
): void {
  pi.registerCommand("dot-agents", {
    description: "Message or interrupt dot-agents",
    handler: async (args, ctx) => {
      const session = current();
      if (!session?.root || session.dead)
        return ctx.ui.notify("dot-agents kernel is not connected", "warning");
      const [action, agent, ...words] = args
        .trim()
        .split(/\s+/)
        .filter(Boolean);
      try {
        if (!action) return await pick(ctx, session);
        if (action === "interrupt" && agent)
          return await interrupt(ctx, session, agent);
        if (action === "message" && agent && words.length)
          return await message(ctx, session, agent, words.join(" "));
        ctx.ui.notify(USAGE, "warning");
      } catch (error) {
        ctx.ui.notify(errorText(error), "error");
      }
    },
  });
}
