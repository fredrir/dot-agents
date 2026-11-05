import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const CHILD_ENV = "PI_SUBAGENT_CHILD";

export default async function subagentExtension(
  pi: ExtensionAPI,
): Promise<void> {
  // Children that keep ambient extensions load this one too, so bail out before importing the implementation.
  if (process.env[CHILD_ENV] === "1") return;
  const { activate } = await import("./src/extension.ts");
  activate(pi, CHILD_ENV);
}
