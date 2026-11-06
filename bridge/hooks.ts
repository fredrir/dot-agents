import type { Usage } from "@earendil-works/pi-ai";
import type {
  ExtensionAPI,
  ExtensionContext,
} from "@earendil-works/pi-coding-agent";
import { isFenced } from "./client.ts";
import { markLost, type Session } from "./session.ts";

export const IDENTITY_TYPE = "dot-agents.identity";
export const COMPACTION_TYPE = "dot-agents.compaction";
const SECTION = "subagents";

function hasIdentity(ctx: ExtensionContext): boolean {
  return ctx.sessionManager
    .buildContextEntries()
    .some(
      (entry) =>
        entry.type === "custom_message" &&
        (entry.customType === IDENTITY_TYPE ||
          entry.customType === COMPACTION_TYPE),
    );
}

function background(session: Session, work: Promise<unknown>): void {
  work.catch((error: unknown) => {
    if (isFenced(error)) markLost(session);
  });
}

function usageOf(message: unknown): Usage | undefined {
  const candidate = message as { role?: unknown; usage?: Usage };
  return candidate.role === "assistant" ? candidate.usage : undefined;
}

export function registerHooks(
  pi: ExtensionAPI,
  current: () => Session | undefined,
): void {
  pi.on("before_agent_start", (event, ctx) => {
    const session = current();
    if (!session || session.dead) return undefined;
    const options = event.systemPromptOptions;
    session.inputs = {
      contextFiles: options.contextFiles.map((file) => ({
        path: file.path,
        chars: BigInt(file.content.length),
      })),
      skills: options.skills.map((skill) => skill.name),
    };
    options.sections[SECTION] = session.systemPrompt;
    if (!session.root || hasIdentity(ctx)) return undefined;
    return {
      message: {
        customType: IDENTITY_TYPE,
        content: session.identity,
        display: false,
      },
    };
  });

  pi.on("before_provider_request", (event) => {
    const session = current();
    if (!session || session.dead || session.responder) return undefined;
    background(
      session,
      session.client.recordRequest({
        caller: session.caller,
        payloadJson: JSON.stringify(event.payload),
        contextFiles: session.inputs.contextFiles,
        skills: session.inputs.skills,
      }),
    );
    return undefined;
  });

  pi.on("message_end", (event, ctx) => {
    const session = current();
    const usage = usageOf(event.message);
    if (!session || session.dead || session.responder || !usage)
      return undefined;
    background(
      session,
      session.client.recordUsage({
        caller: session.caller,
        usage: {
          input: BigInt(usage.input || 0),
          output: BigInt(usage.output || 0),
          cacheRead: BigInt(usage.cacheRead || 0),
          cacheWrite: BigInt(usage.cacheWrite || 0),
          total: BigInt(usage.totalTokens || 0),
        },
        contextTokens: BigInt(Math.round(ctx.getContextUsage()?.tokens ?? 0)),
      }),
    );
    return undefined;
  });

  const activity = (running: boolean) => {
    const session = current();
    if (!session?.root || session.dead) return;
    background(
      session,
      session.client.reportActivity({ caller: session.caller, running }),
    );
  };
  pi.on("agent_start", () => activity(true));
  pi.on("agent_settled", () => activity(false));

  pi.on("session_compact", async (event) => {
    const session = current();
    if (!session || session.dead || session.responder) return;
    const entry = event.compactionEntry;
    try {
      const { marker } = await session.client.recordCompaction({
        caller: session.caller,
        tokensBefore: BigInt(entry.tokensBefore),
        summary: entry.summary,
        firstKeptEntryId: entry.firstKeptEntryId,
      });
      pi.sendMessage(
        { customType: COMPACTION_TYPE, content: marker, display: true },
        { deliverAs: "steer" },
      );
    } catch (error) {
      if (isFenced(error)) markLost(session);
    }
  });
}
