import type { AgentToolResult } from "@earendil-works/pi-agent-core";
import type { JsonValue } from "@earendil-works/pi-ai";
import type { TSchema } from "typebox";
import type {
  ExtensionAPI,
  ExtensionContext,
} from "@earendil-works/pi-coding-agent";
import { errorText, isCanceled, isFenced } from "./client.ts";
import { forkSnapshot } from "./fork.ts";
import type { ToolDefinition } from "./gen/dotagents/v1/kernel_pb.ts";
import { markLost, modelId, type Session } from "./session.ts";

const WAIT_TOOL = "wait_agent";
const PENDING_POLL_MS = 500;

type Result = AgentToolResult<undefined>;

function result(text: string, structured?: JsonValue, isError = false): Result {
  return {
    content: [{ type: "text", text }],
    details: undefined,
    structuredContent: structured,
    isError,
  };
}

export function registerTools(
  pi: ExtensionAPI,
  current: () => Session | undefined,
  defs: readonly ToolDefinition[],
  registered: Set<string>,
): void {
  for (const def of defs) {
    if (registered.has(def.name)) continue;
    registered.add(def.name);
    pi.registerTool({
      name: def.name,
      label: def.label,
      description: def.description,
      parameters: JSON.parse(def.parametersJson) as TSchema,
      outputSchema: JSON.parse(def.outputSchemaJson) as TSchema,
      execute: (toolCallId, params, signal, _onUpdate, ctx) =>
        execute(current(), def, toolCallId, params, signal, ctx),
    });
  }
}

async function execute(
  session: Session | undefined,
  def: ToolDefinition,
  toolCallId: string,
  params: unknown,
  signal: AbortSignal | undefined,
  ctx: ExtensionContext,
): Promise<Result> {
  if (!session || session.dead)
    throw new Error("dot-agents kernel is not connected");
  if (def.name === WAIT_TOOL && ctx.hasPendingMessages())
    return result('{"timedOut":false}', { timedOut: false });
  const controller = new AbortController();
  const abort = () => controller.abort();
  signal?.addEventListener("abort", abort, { once: true });
  const poll =
    def.name === WAIT_TOOL
      ? setInterval(() => ctx.hasPendingMessages() && abort(), PENDING_POLL_MS)
      : undefined;
  try {
    const response = await session.client.callTool(
      {
        caller: session.caller,
        toolCallId,
        name: def.name,
        argumentsJson: JSON.stringify(params ?? {}),
        forkSessionFile: def.forkSnapshot
          ? forkSnapshot(ctx, toolCallId, session.sessionDir)
          : "",
        model: modelId(ctx),
        thinking: ctx.thinkingLevel ?? "",
      },
      { signal: controller.signal },
    );
    const structured = response.structuredJson
      ? (JSON.parse(response.structuredJson) as JsonValue)
      : undefined;
    return result(response.text, structured, response.isError);
  } catch (error) {
    if (def.name === WAIT_TOOL && isCanceled(error) && !signal?.aborted) {
      return result('{"timedOut":false}', { timedOut: false });
    }
    if (isFenced(error)) markLost(session);
    throw new Error(errorText(error), { cause: error });
  } finally {
    clearInterval(poll);
    signal?.removeEventListener("abort", abort);
  }
}
