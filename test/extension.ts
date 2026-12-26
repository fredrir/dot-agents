// Misbehaving tools and handlers, as other extensions in a worker could have them.
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const result = (text: string) => ({
  content: [{ type: "text" as const, text }],
  details: undefined,
});

export default function (pi: ExtensionAPI): void {
  const tool = (
    name: string,
    run: (signal?: AbortSignal) => Promise<ReturnType<typeof result>>,
  ) =>
    pi.registerTool({
      name,
      label: name,
      description: name,
      parameters: { type: "object", properties: {} },
      execute: (_id, _params, signal) => run(signal),
    });

  tool("ignores_abort", async () => {
    await new Promise((resolve) => setTimeout(resolve, 60_000));
    return result("done");
  });
  tool("stops_slowly", async (signal) => {
    await new Promise((resolve) => signal?.addEventListener("abort", resolve));
    await new Promise((resolve) => setTimeout(resolve, 700));
    return result("stopped");
  });
  tool("works_in_background", async () => {
    setTimeout(
      () =>
        pi.sendMessage(
          { customType: "test", content: "CONTENT READY", display: true },
          { triggerTurn: true },
        ),
      700,
    );
    return result("started");
  });
  pi.on("input", (event) =>
    /^You are ".*TAKE THIS MESSAGE/s.test(event.text)
      ? { action: "handled" }
      : { action: "continue" },
  );
}
