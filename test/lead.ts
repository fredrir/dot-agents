import { type ChildProcessWithoutNullStreams, spawn } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { type Call, Model, script, type Step } from "./model.ts";

const root = path.resolve(import.meta.dirname, "..");
const cli = path.join(
  root,
  "node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js",
);

export const use = (name: string, args: object = {}): Call => ({ name, args });
export const start = (name: string, ...steps: Step[]): Call =>
  use("subagent", { name, prompt: script(...steps) });
export const send = (agent: string, message: string): Call =>
  use("send_message", { agent, message });
export const wait = (args: object = {}): Step => ({
  use: [use("wait_agent", args)],
});
export const bash = (command: string): Step => ({
  use: [use("bash", { command })],
});

/** A real pi with this extension, its own config directory and the fake model. */
export class Lead implements AsyncDisposable {
  readonly model = new Model();
  readonly dir = fs.mkdtempSync(path.join(os.tmpdir(), "dot-agents-test-"));
  /** What dot-agents added to the lead's session. */
  readonly messages: string[] = [];
  readonly results: { tool: string; text: string; isError: boolean }[] = [];
  readonly notes: string[] = [];
  readonly status: (string | undefined)[] = [];
  settled = 0;
  readonly pi: ChildProcessWithoutNullStreams;
  private readonly closed: Promise<void>;

  constructor(config: object | string = {}) {
    const agent = path.join(this.dir, "agent");
    fs.mkdirSync(agent);
    fs.mkdirSync(path.join(this.dir, "work"));
    const write = (name: string, value: unknown) =>
      fs.writeFileSync(
        path.join(agent, name),
        typeof value === "string" ? value : JSON.stringify(value),
      );
    write("dot-agents.json", config);
    write("settings.json", {
      defaultProvider: "mock",
      defaultModel: "m",
      defaultProjectTrust: "always",
      enableInstallTelemetry: false,
      packages: [root],
      extensions: [path.join(root, "test/extension.ts")],
    });
    write("models.json", {
      providers: {
        mock: {
          baseUrl: this.model.url,
          api: "openai-completions",
          apiKey: "none",
          models: [{ id: "m", contextWindow: 500_000, maxTokens: 100_000 }],
        },
      },
    });
    this.pi = spawn("node", [cli, "--mode", "rpc"], {
      cwd: path.join(this.dir, "work"),
      env: { ...process.env, PI_CODING_AGENT_DIR: agent, PI_OFFLINE: "1" },
    });
    this.closed = new Promise((resolve) =>
      this.pi.once("close", () => resolve()),
    );
    let rest = "";
    this.pi.stdout.setEncoding("utf8").on("data", (chunk: string) => {
      const lines = (rest + chunk).split("\n");
      rest = lines.pop() ?? "";
      for (const line of lines) this.handle(JSON.parse(line));
    });
  }

  private handle(event: any): void {
    const text = (content: any) =>
      typeof content === "string"
        ? content
        : content.map((part: any) => part.text ?? "").join("\n");
    if (event.type === "agent_settled") this.settled++;
    if (event.type === "message_end" && event.message.role === "toolResult")
      this.results.push({
        tool: event.message.toolName,
        text: text(event.message.content),
        isError: event.message.isError,
      });
    const added = event.type === "message_end" ? event.message : event.entry;
    if (added?.customType === "dot-agents")
      this.messages.push(text(added.content));
    if (event.method === "notify") this.notes.push(event.message);
    if (event.method === "setStatus") this.status.push(event.statusText);
  }

  command(command: object): void {
    this.pi.stdin.write(`${JSON.stringify(command)}\n`);
  }

  prompt(message: string): void {
    this.command({ type: "prompt", message, streamingBehavior: "steer" });
  }

  /** Runs these steps and ends the turn. */
  run(...steps: Step[]): void {
    this.prompt(script(...steps, { say: "ok" }));
  }

  /** What pi does when the user presses Esc. */
  escape(): void {
    this.command({ type: "clear_queue" });
    this.command({ type: "abort" });
  }

  get heard(): string {
    return this.messages.join("\n");
  }

  result(tool: string): string | undefined {
    return this.results.findLast((result) => result.tool === tool)?.text;
  }

  /** Whether a model request of a worker contained this text. */
  workerSaw(text: string): boolean {
    return this.model.requests.some(
      (request) =>
        request.text.includes('a worker started by "') &&
        request.text.includes(text),
    );
  }

  async until(
    condition: () => unknown,
    what: string | RegExp,
    ms = 15_000,
  ): Promise<void> {
    const end = Date.now() + ms;
    while (!condition()) {
      if (Date.now() > end) {
        const { messages, results, notes, status } = this;
        const seen = JSON.stringify(
          { messages, results, notes, status },
          null,
          1,
        );
        throw new Error(
          `timed out waiting for ${what}\n${seen.slice(0, 4000)}`,
        );
      }
      await Bun.sleep(20);
    }
  }

  async hears(what: RegExp, ms?: number): Promise<void> {
    await this.until(() => what.test(this.heard), what, ms);
  }

  get kernelPid(): number {
    const { stdout } = Bun.spawnSync([
      "pgrep",
      "-P",
      `${this.pi.pid}`,
      "-f",
      "bin/dot-agents",
    ]);
    return Number(stdout.toString().trim());
  }

  /** The processes below the lead's pi, whatever they call themselves. */
  descendants(): number[] {
    const { stdout } = Bun.spawnSync(["ps", "-axo", "pid=,ppid="]);
    const pairs = stdout
      .toString()
      .trim()
      .split("\n")
      .map((line) => line.trim().split(/\s+/).map(Number));
    const found = [this.pi.pid ?? 0];
    for (const parent of found)
      for (const [pid, ppid] of pairs)
        if (ppid === parent && pid !== undefined) found.push(pid);
    return found.slice(1);
  }

  async quit(): Promise<void> {
    this.pi.stdin.end();
    await this.closed;
  }

  async [Symbol.asyncDispose](): Promise<void> {
    const timer = setTimeout(() => this.pi.kill("SIGKILL"), 8000);
    await this.quit();
    clearTimeout(timer);
    this.model.stop();
    fs.rmSync(this.dir, { recursive: true, force: true });
  }
}
