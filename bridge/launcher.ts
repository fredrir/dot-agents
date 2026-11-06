import * as fs from "node:fs";
import * as path from "node:path";

export interface Launcher {
  command: string;
  args: string[];
}

// Children run the same pi the root runs, whether that is a script under node/bun or a compiled binary.
export function resolveLauncher(piBinary: string | undefined): Launcher {
  if (piBinary) return { command: piBinary, args: [] };
  const script = process.argv[1];
  if (script && !script.startsWith("/$bunfs/") && fs.existsSync(script)) {
    return { command: process.execPath, args: [script] };
  }
  const runtime = path.basename(process.execPath).toLowerCase();
  return /^(node|bun)(\.exe)?$/.test(runtime)
    ? { command: "pi", args: [] }
    : { command: process.execPath, args: [] };
}
