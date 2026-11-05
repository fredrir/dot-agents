import * as fs from "node:fs";
import * as path from "node:path";
import type { ThinkingLevel } from "@earendil-works/pi-agent-core";
import {
  CONFIG_DIR_NAME,
  getAgentDir,
  parseFrontmatter,
} from "@earendil-works/pi-coding-agent";
import type { AgentScope } from "./settings.ts";

export interface Role {
  name: string;
  description: string;
  model?: string;
  thinking?: ThinkingLevel;
  tools?: string[];
  extensions?: string[];
  prompt: string;
}

export interface RoleDiscovery {
  roles: Map<string, Role>;
  errors: string[];
}

type Frontmatter = {
  name?: unknown;
  description?: unknown;
  model?: unknown;
  thinking?: unknown;
  tools?: unknown;
  extensions?: unknown;
};

const THINKING_LEVELS: ReadonlySet<string> = new Set<ThinkingLevel>([
  "off",
  "minimal",
  "low",
  "medium",
  "high",
  "xhigh",
  "max",
]);

function text(value: unknown): string | undefined {
  return typeof value === "string" && value.trim() ? value.trim() : undefined;
}

function nameList(value: unknown): string[] {
  const items = Array.isArray(value)
    ? value
    : typeof value === "string"
      ? value.split(",")
      : [];
  return items.flatMap((item) =>
    typeof item === "string" && item.trim() ? [item.trim()] : [],
  );
}

function parseRole(file: string, content: string): Role {
  const { frontmatter, body } = parseFrontmatter<Frontmatter>(content);
  const thinking = text(frontmatter.thinking)?.toLowerCase();
  const tools = nameList(frontmatter.tools);
  return {
    name: text(frontmatter.name) ?? path.basename(file).replace(/\.md$/i, ""),
    description: text(frontmatter.description) ?? "",
    model: text(frontmatter.model),
    thinking:
      thinking && THINKING_LEVELS.has(thinking)
        ? (thinking as ThinkingLevel)
        : undefined,
    tools: tools.length ? tools : undefined,
    extensions:
      "extensions" in frontmatter
        ? nameList(frontmatter.extensions)
        : undefined,
    prompt: body.trim(),
  };
}

function readRoleDir(dir: string, into: RoleDiscovery): void {
  let names: string[];
  try {
    names = fs
      .readdirSync(dir)
      .filter((name) => name.toLowerCase().endsWith(".md"));
  } catch {
    return;
  }
  for (const name of names) {
    const file = path.join(dir, name);
    let content: string;
    try {
      content = fs.readFileSync(file, "utf8");
    } catch {
      continue;
    }
    try {
      const role = parseRole(file, content);
      into.roles.set(role.name, role);
    } catch (error) {
      into.errors.push(
        `${file}: ${(error instanceof Error ? error.message : String(error)).split("\n")[0]}`,
      );
    }
  }
}

export function discoverRoles(
  cwd: string,
  scope: AgentScope,
  projectTrusted: boolean,
): RoleDiscovery {
  const found: RoleDiscovery = { roles: new Map(), errors: [] };
  if (scope !== "project")
    readRoleDir(path.join(getAgentDir(), "agents"), found);
  if (scope !== "user" && projectTrusted)
    readRoleDir(path.join(cwd, CONFIG_DIR_NAME, "agents"), found);
  found.roles = new Map(
    [...found.roles].sort(([a], [b]) => a.localeCompare(b)),
  );
  return found;
}
