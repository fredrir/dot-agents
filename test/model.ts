/**
 * A fake model. A user message can carry a script: each line that starts with ">> " is what the
 * model does in one turn. Without a script, or after it, the model repeats the last message.
 */
export type Step =
  | { say: string }
  | { sleep: number; say: string }
  | { stream: number }
  | { use: Call[]; say?: string }
  | { fail: string };

export interface Call {
  name: string;
  args: object;
}

export interface Request {
  step: Step | "echo";
  last: string;
  /** All messages of the conversation. */
  text: string;
  tools: string[];
}

export const script = (...steps: Step[]) =>
  steps.map((step) => `>> ${JSON.stringify(step)}`).join("\n");

interface Message {
  role: string;
  content: string | { text?: string }[] | null;
}

const textOf = ({ content }: Message) =>
  typeof content === "string"
    ? content
    : (content ?? []).map((part) => part.text ?? "").join("\n");

export class Model {
  readonly requests: Request[] = [];
  active = 0;
  peak = 0;
  private readonly server = Bun.serve({
    port: 0,
    hostname: "127.0.0.1",
    idleTimeout: 0,
    fetch: (request) => this.respond(request),
  });

  get url(): string {
    return `http://127.0.0.1:${this.server.port}/v1`;
  }

  stop(): void {
    void this.server.stop(true);
  }

  private async respond(request: globalThis.Request): Promise<Response> {
    const body = (await request.json()) as {
      messages: Message[];
      tools?: { function: { name: string } }[];
    };
    const texts = body.messages.map(textOf);
    const at = body.messages.findLastIndex(
      (message, i) => message.role === "user" && /^>> /m.test(texts[i] ?? ""),
    );
    const steps = (texts[at] ?? "")
      .split("\n")
      .filter((line) => line.startsWith(">> "))
      .map((line) => JSON.parse(line.slice(3)) as Step);
    const turn = body.messages
      .slice(at + 1)
      .filter((message) => message.role === "assistant").length;
    const step = steps[turn] ?? "echo";
    const last = texts.at(-1) ?? "";
    this.requests.push({
      step,
      last,
      text: texts.join("\n"),
      tools: (body.tools ?? []).map((tool) => tool.function.name),
    });
    if (step !== "echo" && "fail" in step)
      return Response.json({ error: { message: step.fail } }, { status: 400 });
    this.active++;
    this.peak = Math.max(this.peak, this.active);
    const encoder = new TextEncoder();
    let open = true;
    const close = () => {
      if (open) this.active--;
      open = false;
    };
    return new Response(
      new ReadableStream({
        start: async (controller) => {
          const send = (choice: object) => {
            if (open)
              controller.enqueue(
                encoder.encode(
                  `data: ${JSON.stringify({ id: "x", object: "chat.completion.chunk", created: 1, model: "m", choices: [{ index: 0, ...choice }] })}\n\n`,
                ),
              );
          };
          await play(step, last, send, () => open);
          if (!open) return;
          controller.enqueue(encoder.encode("data: [DONE]\n\n"));
          close();
          controller.close();
        },
        cancel: close,
      }),
      { headers: { "content-type": "text/event-stream" } },
    );
  }
}

async function play(
  step: Step | "echo",
  last: string,
  send: (choice: object) => void,
  open: () => boolean,
): Promise<void> {
  const say = (content: string) => send({ delta: { content } });
  let finish = "stop";
  if (step === "echo") say(`ECHO<<${last}>>`);
  else if ("use" in step) {
    if (step.say) say(step.say);
    step.use.forEach(({ name, args }, index) => {
      const id = `call_${crypto.randomUUID().slice(0, 8)}`;
      const call = { name, arguments: JSON.stringify(args) };
      send({
        delta: {
          tool_calls: [{ index, id, type: "function", function: call }],
        },
      });
    });
    finish = "tool_calls";
  } else if ("stream" in step) {
    for (let i = 0; i < step.stream && open(); i++) {
      say(`tok${i} `);
      await Bun.sleep(20);
    }
  } else if ("say" in step) {
    if ("sleep" in step) await Bun.sleep(step.sleep);
    say(step.say);
  }
  send({ delta: {}, finish_reason: finish });
}
