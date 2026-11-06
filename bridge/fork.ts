import * as fs from "node:fs";
import * as path from "node:path";
import {
  type ExtensionContext,
  SessionManager,
} from "@earendil-works/pi-coding-agent";

// A fork sees the completed turns only: cut just before the assistant message that called the fork tool.
export function forkSnapshot(
  ctx: ExtensionContext,
  toolCallId: string,
  sessionDir: string,
): string {
  const manager = ctx.sessionManager;
  const file = manager.getSessionFile();
  if (!file) return "";
  for (let id = manager.getLeafId(); id;) {
    const entry = manager.getEntry(id);
    if (!entry) return "";
    if (
      entry.type === "message" &&
      entry.message.role === "assistant" &&
      entry.message.content.some(
        (block) => block.type === "toolCall" && block.id === toolCallId,
      )
    ) {
      return entry.parentId ? branch(file, entry.parentId, sessionDir) : "";
    }
    id = entry.parentId ?? null;
  }
  return "";
}

// createBranchedSession writes next to the parent; move the fork so it stays out of the user's session list.
function branch(file: string, leafId: string, sessionDir: string): string {
  const created = SessionManager.open(file).createBranchedSession(leafId);
  if (!created || !sessionDir) return created ?? "";
  fs.mkdirSync(sessionDir, { recursive: true });
  const target = path.join(sessionDir, path.basename(created));
  fs.renameSync(created, target);
  return target;
}
