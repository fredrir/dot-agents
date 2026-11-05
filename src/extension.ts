import type {
  ExtensionAPI,
  ExtensionUIContext,
} from "@earendil-works/pi-coding-agent";
import { throttle } from "es-toolkit/function";
import PQueue from "p-queue";
import { registerCommand } from "./command.ts";
import { plural } from "./format.ts";
import { Registry } from "./registry.ts";
import { discoverRoles } from "./roles.ts";
import { parseSettings } from "./settings.ts";
import { registerTools, type ToolDeps } from "./tools.ts";

const STATUS_KEY = "subagent";
const STATUS_INTERVAL_MS = 500;

export function activate(pi: ExtensionAPI, childEnv: string): void {
  const readSettings = () =>
    parseSettings((pi.getSettings() as { subagents?: unknown }).subagents);
  const registry = new Registry();
  const deps: ToolDeps = {
    registry,
    childEnv,
    queue: new PQueue({
      concurrency: parseSettings(undefined).settings.concurrency,
    }),
    readSettings: () => readSettings().settings,
  };
  let ui: ExtensionUIContext | undefined;

  const showStatus = throttle(() => {
    const running = registry.active().length;
    ui?.setStatus(
      STATUS_KEY,
      running ? `${plural(running, "subagent")} running` : undefined,
    );
  }, STATUS_INTERVAL_MS);
  registry.onChange(showStatus);
  registerCommand(pi, registry);

  pi.on("session_start", (_event, ctx) => {
    ui = ctx.hasUI ? ctx.ui : undefined;
    const { settings, error } = readSettings();
    deps.queue.concurrency = settings.concurrency;
    const { roles, errors } = discoverRoles(
      ctx.cwd,
      settings.agentScope,
      ctx.isProjectTrusted(),
    );
    for (const warning of error ? [error, ...errors] : errors) {
      ui?.notify(`subagent ${warning}`, "warning");
    }
    registerTools(pi, deps, roles);
  });

  pi.on("session_shutdown", async () => {
    showStatus.cancel();
    ui?.setStatus(STATUS_KEY, undefined);
    await registry.killAll();
  });
}
