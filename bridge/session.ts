import type {
  ExtensionAPI,
  ExtensionContext,
  ExtensionUIContext,
} from "@earendil-works/pi-coding-agent";
import {
  type Caller,
  connect,
  type KernelClient,
  ROOT_TOKEN_HEADER,
} from "./client.ts";
import type {
  AgentView,
  ToolDefinition,
} from "./gen/dotagents/v1/kernel_pb.ts";
import { KernelProcess, resolveKernelBinary } from "./kernel-process.ts";
import { resolveLauncher } from "./launcher.ts";

export const ENV_SOCKET = "DOT_AGENTS_SOCKET";
export const ENV_AGENT = "DOT_AGENTS_AGENT_ID";
export const ENV_EPOCH = "DOT_AGENTS_LEASE_EPOCH";
export const ENV_DIALOG = "DOT_AGENTS_DIALOG_ID";

export interface PromptInputs {
  contextFiles: { path: string; chars: bigint }[];
  skills: string[];
}

export interface Session {
  client: KernelClient;
  caller: Caller;
  root: boolean;
  responder: boolean;
  name: string;
  tools: ToolDefinition[];
  systemPrompt: string;
  identity: string;
  sessionDir: string;
  warnings: string[];
  ui?: ExtensionUIContext;
  views: Map<string, AgentView>;
  inputs: PromptInputs;
  dead: boolean;
  closed: AbortController;
  kernel?: KernelProcess;
  lost: () => void;
}

interface Settings {
  kernelBinary?: unknown;
  piBinary?: unknown;
}

function text(value: unknown): string | undefined {
  return typeof value === "string" && value.trim() ? value.trim() : undefined;
}

export function modelId(ctx: ExtensionContext): string {
  return ctx.model ? `${ctx.model.provider}/${ctx.model.id}` : "";
}

export async function openSession(
  pi: ExtensionAPI,
  ctx: ExtensionContext,
  entry: string,
): Promise<Session> {
  const base = {
    sessionFile: ctx.sessionManager.getSessionFile() ?? "",
    sessionId: ctx.sessionManager.getSessionId(),
    cwd: ctx.cwd,
    model: modelId(ctx),
    thinking: ctx.thinkingLevel ?? "",
  };
  const memberId = process.env[ENV_AGENT] ?? "";
  const dialogId = process.env[ENV_DIALOG] ?? "";
  const socket = process.env[ENV_SOCKET];
  if ((memberId || dialogId) && socket) {
    const client = connect(socket);
    const caller = {
      agentId: memberId,
      leaseEpoch: BigInt(process.env[ENV_EPOCH] ?? "0"),
      dialogId: BigInt(dialogId || "0"),
    };
    const attached = await client.attach({ caller, ...base });
    return { ...build(client, attached, false, ctx), responder: !!dialogId };
  }

  const raw = (pi.getSettings() as { subagents?: unknown }).subagents;
  const settings = (raw && typeof raw === "object" ? raw : {}) as Settings;
  const kernel = await KernelProcess.start(
    resolveKernelBinary(text(settings.kernelBinary), entry),
    base.sessionId,
    ctx.cwd,
    {
      settingsJson: JSON.stringify(raw ?? {}),
      bridgeEntry: entry,
      launcher: resolveLauncher(text(settings.piBinary)),
    },
  );
  try {
    const client = connect(kernel.socket, kernel.rootToken);
    const attached = await client.attach(
      { ...base, root: {} },
      { headers: { [ROOT_TOKEN_HEADER]: kernel.rootToken } },
    );
    return { ...build(client, attached, true, ctx), kernel };
  } catch (error) {
    await kernel.stop();
    throw error;
  }
}

function build(
  client: KernelClient,
  attached: Awaited<ReturnType<KernelClient["attach"]>>,
  root: boolean,
  ctx: ExtensionContext,
): Session {
  return {
    client,
    caller: {
      agentId: attached.caller?.agentId ?? "",
      leaseEpoch: attached.caller?.leaseEpoch ?? 0n,
      dialogId: attached.caller?.dialogId ?? 0n,
    },
    root,
    responder: false,
    name: attached.name,
    tools: attached.tools,
    systemPrompt: attached.systemPrompt,
    identity: attached.identity,
    sessionDir: attached.sessionDir,
    warnings: attached.warnings,
    ui: ctx.hasUI ? ctx.ui : undefined,
    views: new Map(),
    inputs: { contextFiles: [], skills: [] },
    dead: false,
    closed: new AbortController(),
    lost: () => {},
  };
}

// A fenced or orphaned member must stop at once so it cannot keep editing beside its revived replacement.
export function markLost(session: Session): void {
  if (session.dead) return;
  session.dead = true;
  session.lost();
}

export async function closeSession(session: Session): Promise<void> {
  session.closed.abort();
  if (!session.root || !session.kernel) return;
  try {
    await session.client.shutdown(
      { caller: session.caller },
      { timeoutMs: 15_000 },
    );
  } catch {
    // The kernel also stops on stdin EOF below.
  }
  await session.kernel.stop();
}
