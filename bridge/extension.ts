import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { errorText } from "./client.ts";
import { startDelivery } from "./delivery.ts";
import { registerHooks } from "./hooks.ts";
import { sanitizeText } from "./sanitize.ts";
import { closeSession, openSession, type Session } from "./session.ts";
import { registerTools } from "./tools.ts";
import {
  clearStatus,
  registerCommand,
  registerRenderer,
  statusUpdater,
} from "./ui.ts";

const OWNER = Symbol.for("dot-agents.owner");

type Owned = typeof globalThis & { [OWNER]?: symbol };

export function activate(pi: ExtensionAPI, entry: string): void {
  const self = Symbol("dot-agents");
  const owned = globalThis as Owned;
  const registered = new Set<string>();
  let session: Session | undefined;
  const current = () => session;
  const showStatus = statusUpdater(current);

  registerHooks(pi, current);
  registerRenderer(pi);
  registerCommand(pi, current);

  pi.on("session_start", async (_event, ctx) => {
    // pi dedupes extensions by path string, so a symlinked install can load twice; one instance owns the session.
    if (owned[OWNER] && owned[OWNER] !== self) return;
    owned[OWNER] = self;
    try {
      session = await openSession(pi, ctx, entry);
      session.lost = session.root
        ? () =>
            ctx.hasUI &&
            ctx.ui.notify("dot-agents: kernel connection lost", "error")
        : () => {
            ctx.abort();
            ctx.shutdown();
          };
      registerTools(pi, current, session.tools, registered);
      if (!session.responder) startDelivery(pi, session, showStatus);
      for (const warning of session.warnings)
        session.ui?.notify(sanitizeText(warning), "warning");
    } catch (error) {
      session = undefined;
      if (ctx.hasUI)
        ctx.ui.notify(`dot-agents: ${sanitizeText(errorText(error))}`, "error");
    }
  });

  pi.on("session_shutdown", async () => {
    const closing = session;
    session = undefined;
    showStatus.cancel();
    if (closing) {
      clearStatus(closing);
      await closeSession(closing);
    }
    if (owned[OWNER] === self) delete owned[OWNER];
  });
}
