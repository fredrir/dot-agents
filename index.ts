import { fileURLToPath } from "node:url";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

export default async function dotAgents(pi: ExtensionAPI): Promise<void> {
  const { activate } = await import("./bridge/extension.ts");
  activate(pi, fileURLToPath(import.meta.url));
}
