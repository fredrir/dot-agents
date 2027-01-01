import { spawn } from "node:child_process";
import { existsSync } from "node:fs";
import * as path from "node:path";
import { type Client, createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-node";
import {
  type ExtensionContext,
  getAgentDir,
} from "@earendil-works/pi-coding-agent";
import { KernelService } from "./gen/dotagents/v1/kernel_pb.ts";

const STOP_TIMEOUT_MS = 10_000;

export interface Kernel {
  client: Client<typeof KernelService>;
  agentId: string;
  exited?: Promise<string>;
  stop?: () => Promise<void>;
}

function connect(socketPath: string): Client<typeof KernelService> {
  return createClient(
    KernelService,
    createConnectTransport({
      baseUrl: "http://dot-agents",
      httpVersion: "1.1",
      nodeOptions: { socketPath },
    }),
  );
}

export function joinKernel(): Kernel | undefined {
  const { DOT_AGENTS_SOCKET: socket, DOT_AGENTS_AGENT: agentId } = process.env;
  if (!socket || !agentId) return undefined;
  delete process.env.DOT_AGENTS_SOCKET;
  delete process.env.DOT_AGENTS_AGENT;
  return { client: connect(socket), agentId };
}

function piCommand(): string[] {
  const script = process.argv[1];
  return script && !script.startsWith("/$bunfs/") && existsSync(script)
    ? [process.execPath, script]
    : [process.execPath];
}

export async function startKernel(ctx: ExtensionContext): Promise<Kernel> {
  const root = path.resolve(import.meta.dirname, "..");
  const binary = path.join(root, "bin", "dot-agents");
  if (!existsSync(binary))
    throw new Error(`${binary} is missing; run "bun run build" in ${root}`);
  const home = getAgentDir();
  const child = spawn(
    binary,
    [
      "--config",
      path.join(home, "dot-agents.json"),
      "--session-dir",
      path.join(home, "dot-agents"),
      "--",
      ...piCommand(),
    ],
    {
      cwd: ctx.cwd,
      env: {
        ...process.env,
        DOT_AGENTS_OWNER: ctx.sessionManager.getSessionId(),
      },
      stdio: ["pipe", "pipe", "pipe"],
    },
  );
  let stderr = "";
  child.stderr.setEncoding("utf8").on("data", (chunk: string) => {
    stderr = (stderr + chunk).slice(-2000);
  });
  const exited = new Promise<string>((resolve) => {
    child.once("error", (error) => resolve(error.message));
    child.once("close", () => resolve(stderr.trim()));
  });
  const announced = await Promise.race([
    new Promise<string>((resolve) => {
      child.stdout.setEncoding("utf8").once("data", resolve);
    }),
    exited.then((reason) => Promise.reject(new Error(reason))),
  ]);
  const { socket, agent } = JSON.parse(announced) as {
    socket: string;
    agent: string;
  };
  return {
    client: connect(socket),
    agentId: agent,
    exited,
    stop: async () => {
      child.stdin.end();
      const timer = setTimeout(() => child.kill("SIGKILL"), STOP_TIMEOUT_MS);
      await exited;
      clearTimeout(timer);
    },
  };
}
