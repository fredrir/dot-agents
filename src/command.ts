import type {
  ExtensionAPI,
  ExtensionCommandContext,
} from "@earendil-works/pi-coding-agent";
import type { Subagent } from "./child.ts";
import { statsLine } from "./format.ts";
import type { Registry } from "./registry.ts";

const USAGE = "usage: /dot-agents [steer <id> <message> | abort <id|all>]";

function describe(child: Subagent): string {
  const { id, status, currentTool } = child.state;
  const stats = status === "queued" ? "queued" : statsLine(child.state);
  return [id, stats, currentTool].filter(Boolean).join("  ");
}

function steer(
  ctx: ExtensionCommandContext,
  child: Subagent,
  message: string,
): void {
  const sent = child.steer(message);
  ctx.ui.notify(
    sent
      ? `steered ${child.state.id}`
      : `${child.state.id} is ${child.state.status}`,
    sent ? "info" : "warning",
  );
}

function abort(ctx: ExtensionCommandContext, children: Subagent[]): void {
  for (const child of children) child.abort();
  ctx.ui.notify(
    `aborting ${children.map((child) => child.state.id).join(", ")}`,
    "info",
  );
}

async function pick(
  ctx: ExtensionCommandContext,
  active: Subagent[],
): Promise<void> {
  const labels = active.map(describe);
  const picked = await ctx.ui.select("dot-agents", labels);
  const child = picked ? active[labels.indexOf(picked)] : undefined;
  if (!child) return;
  const action = await ctx.ui.select(child.state.id, ["steer", "abort"]);
  if (action === "abort") return abort(ctx, [child]);
  if (action !== "steer") return;
  const message = await ctx.ui.input(`steer ${child.state.id}`);
  if (message?.trim()) steer(ctx, child, message.trim());
}

export function registerCommand(pi: ExtensionAPI, registry: Registry): void {
  pi.registerCommand("dot-agents", {
    description: "Steer or abort running dot-agents",
    handler: async (args, ctx) => {
      const [action, id, ...words] = args.trim().split(/\s+/).filter(Boolean);
      const active = registry.active();
      if (!action) {
        if (!active.length)
          return ctx.ui.notify("no running dot-agents", "info");
        return pick(ctx, active);
      }
      if (action === "abort" && id === "all") {
        if (!active.length)
          return ctx.ui.notify("no running dot-agents", "info");
        return abort(ctx, active);
      }
      const child = id ? registry.get(id) : undefined;
      if (action === "abort" && child) return abort(ctx, [child]);
      if (action === "steer" && child && words.length) {
        return steer(ctx, child, words.join(" "));
      }
      ctx.ui.notify(
        id && !child ? `unknown subagent: ${id}` : USAGE,
        "warning",
      );
    },
  });
}
