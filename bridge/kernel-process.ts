import { randomBytes } from "node:crypto";
import { type ChildProcessWithoutNullStreams, spawn } from "node:child_process";
import * as fs from "node:fs";
import * as path from "node:path";
import type { Launcher } from "./launcher.ts";

const START_TIMEOUT_MS = 15_000;
const STOP_TIMEOUT_MS = 20_000;
const STDERR_TAIL_CHARS = 2000;

const ENV_ROOT_TOKEN = "DOT_AGENTS_ROOT_TOKEN";
const ENV_SETTINGS_JSON = "DOT_AGENTS_SETTINGS_JSON";
const ENV_BRIDGE_ENTRY = "DOT_AGENTS_BRIDGE_ENTRY";
const ENV_LAUNCHER = "DOT_AGENTS_LAUNCHER";

const PROTOCOL_VERSION = 1;

export interface KernelConfig {
  settingsJson: string;
  bridgeEntry: string;
  launcher: Launcher;
}

function onPath(command: string): string | undefined {
  const extensions =
    process.platform === "win32"
      ? (process.env.PATHEXT ?? ".EXE;.CMD;.BAT;.COM").split(";")
      : [""];
  for (const directory of (process.env.PATH ?? "").split(path.delimiter)) {
    if (!directory) continue;
    for (const extension of extensions) {
      const candidate = path.join(directory, command + extension);
      try {
        if (fs.statSync(candidate).isFile()) return candidate;
      } catch {}
    }
  }
  return undefined;
}

function modified(file: string): number {
  try {
    return fs.statSync(file).mtimeMs;
  } catch {
    return 0;
  }
}

export function resolveKernelBinary(
  configured: string | undefined,
  entry: string,
): string {
  if (configured) return configured;
  const name = process.platform === "win32" ? "dot-agents.exe" : "dot-agents";
  const local = path.join(path.dirname(entry), "bin", name);
  const installed = onPath("dot-agents");
  if (!fs.existsSync(local)) return installed ?? "dot-agents";
  if (installed && modified(installed) > modified(local)) return installed;
  return local;
}

export class KernelProcess {
  private constructor(
    private readonly child: ChildProcessWithoutNullStreams,
    readonly socket: string,
    readonly rootToken: string,
  ) {}

  static start(
    binary: string,
    team: string,
    cwd: string,
    config: KernelConfig,
  ): Promise<KernelProcess> {
    const rootToken = randomBytes(32).toString("base64url");
    const child = spawn(binary, ["kernel", "--team", team, "--cwd", cwd], {
      stdio: ["pipe", "pipe", "pipe"],
      env: {
        ...process.env,
        [ENV_ROOT_TOKEN]: rootToken,
        [ENV_SETTINGS_JSON]: config.settingsJson,
        [ENV_BRIDGE_ENTRY]: config.bridgeEntry,
        [ENV_LAUNCHER]: JSON.stringify(config.launcher),
      },
    });
    return new Promise((resolve, reject) => {
      let stdout = "";
      let stderr = "";
      const settle = (error?: Error, socket?: string) => {
        clearTimeout(timer);
        child.stdout.removeAllListeners("data");
        child.removeListener("exit", onExit);
        child.removeListener("error", onError);
        if (error || !socket) {
          child.kill("SIGKILL");
          const tail = stderr.trim();
          reject(
            new Error(
              [error?.message ?? "kernel did not announce a socket", tail]
                .filter(Boolean)
                .join("\n"),
            ),
          );
          return;
        }
        child.stderr.removeAllListeners("data");
        child.stderr.resume();
        resolve(new KernelProcess(child, socket, rootToken));
      };
      const onExit = (code: number | null) =>
        settle(new Error(`kernel exited (${code ?? "signal"})`));
      const onError = (error: Error) => settle(error);
      const timer = setTimeout(
        () => settle(new Error("kernel start timed out")),
        START_TIMEOUT_MS,
      );
      child.once("exit", onExit);
      child.once("error", onError);
      child.stderr.setEncoding("utf8").on("data", (chunk: string) => {
        stderr = (stderr + chunk).slice(-STDERR_TAIL_CHARS);
      });
      child.stdout.setEncoding("utf8").on("data", (chunk: string) => {
        stdout += chunk;
        const newline = stdout.indexOf("\n");
        if (newline === -1) return;
        try {
          const announced = JSON.parse(stdout.slice(0, newline)) as {
            socket?: unknown;
            protocol?: unknown;
          };
          if (announced.protocol !== PROTOCOL_VERSION) {
            const version =
              typeof announced.protocol === "number"
                ? announced.protocol
                : "missing";
            settle(
              new Error(
                `kernel protocol ${version} (expected ${PROTOCOL_VERSION}); rebuild it with "bun run build" or "go install ./cmd/dot-agents"`,
              ),
            );
            return;
          }
          settle(
            undefined,
            typeof announced.socket === "string" ? announced.socket : undefined,
          );
        } catch (error) {
          settle(error instanceof Error ? error : new Error(String(error)));
        }
      });
    });
  }

  async stop(): Promise<void> {
    if (this.child.exitCode !== null || this.child.signalCode !== null) return;
    const exited = new Promise<void>((resolve) =>
      this.child.once("exit", () => resolve()),
    );
    this.child.stdin.end();
    const timer = setTimeout(() => this.child.kill("SIGKILL"), STOP_TIMEOUT_MS);
    await exited;
    clearTimeout(timer);
  }
}
