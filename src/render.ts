import type { AgentToolResult } from "@earendil-works/pi-agent-core";
import {
  getMarkdownTheme,
  type Theme,
  type ThemeColor,
  type ToolRenderResultOptions,
} from "@earendil-works/pi-coding-agent";
import {
  type Component,
  Container,
  Markdown,
  Text,
} from "@earendil-works/pi-tui";
import { countStatuses, plural, statsLine, summarize } from "./format.ts";
import type { SubagentDetails, TaskState, TaskStatus } from "./types.ts";

const MAX_ID_WIDTH = 18;
const MAX_CALL_ITEMS = 5;

const GLYPHS: Record<TaskStatus, [ThemeColor, string]> = {
  queued: ["dim", "○"],
  running: ["accent", "●"],
  ok: ["success", "✓"],
  failed: ["error", "✗"],
  aborted: ["warning", "◼"],
};

interface RenderContext {
  lastComponent: Component | undefined;
}

function fit(text: string, width: number): string {
  return text.length > width
    ? `${text.slice(0, width - 1)}…`
    : text.padEnd(width);
}

function rowName(task: TaskState): string {
  return task.id || task.agent;
}

function indent(text: string): string {
  return text.replace(/^/gm, "  ");
}

function listed(items: readonly string[]): string {
  const unique = [...new Set(items)];
  const extra =
    unique.length > MAX_CALL_ITEMS ? ` +${unique.length - MAX_CALL_ITEMS}` : "";
  return `${unique.slice(0, MAX_CALL_ITEMS).join(", ")}${extra}`;
}

function strings(values: unknown): string[] {
  return Array.isArray(values)
    ? values.filter(
        (value): value is string => typeof value === "string" && !!value,
      )
    : [];
}

function taskRow(
  task: TaskState,
  width: number,
  theme: Theme,
  now: number,
  expanded: boolean,
): string {
  const [color, glyph] = GLYPHS[task.status];
  const stats = task.status === "queued" ? "queued" : statsLine(task, now);
  const tool = task.currentTool ? `  ${task.currentTool}` : "";
  const model = expanded && task.model ? `  ${task.model}` : "";
  return [
    theme.fg(color, glyph),
    theme.fg("accent", fit(rowName(task), width)),
    theme.fg("muted", stats) +
      theme.fg("toolOutput", tool) +
      theme.fg("dim", model),
  ].join(" ");
}

function callHeader(
  theme: Theme,
  context: RenderContext,
  title: string,
  detail: string,
): Component {
  const text =
    (context.lastComponent as Text | undefined) ?? new Text("", 0, 0);
  const suffix = detail ? theme.fg("dim", `  ${detail}`) : "";
  text.setText(theme.fg("toolTitle", theme.bold(title)) + suffix);
  return text;
}

export function renderSubagentCall(
  args: { tasks?: readonly ({ agent?: unknown } | undefined)[] } | undefined,
  theme: Theme,
  context: RenderContext,
): Component {
  const tasks = Array.isArray(args?.tasks) ? args.tasks : [];
  const agents = strings(tasks.map((task) => task?.agent));
  const detail = [
    plural(tasks.length, "task"),
    agents.length ? listed(agents) : "",
  ]
    .filter(Boolean)
    .join("  ");
  return callHeader(theme, context, "subagent", detail);
}

export function renderIdsCall(title: string) {
  return (
    args: { ids?: unknown; id?: unknown } | undefined,
    theme: Theme,
    context: RenderContext,
  ): Component => {
    const ids = strings(args?.ids ?? (args?.id ? [args.id] : []));
    return callHeader(theme, context, title, ids.length ? listed(ids) : "");
  };
}

export function renderResult(
  result: AgentToolResult<SubagentDetails | undefined>,
  { expanded, isPartial }: ToolRenderResultOptions,
  theme: Theme,
): Component {
  const tasks = result.details?.tasks;
  if (!Array.isArray(tasks) || !tasks.length) {
    const fallback = result.content.find((part) => part.type === "text")?.text;
    return new Text(
      theme.fg("muted", fallback || (isPartial ? "starting…" : "no results")),
      0,
      0,
    );
  }

  const now = Date.now();
  const width = Math.min(
    MAX_ID_WIDTH,
    Math.max(4, ...tasks.map((task) => rowName(task).length)),
  );
  const summary = theme.fg(
    countStatuses(tasks).failed ? "error" : "muted",
    summarize(tasks),
  );

  if (!expanded) {
    const rows = tasks.map((task) => taskRow(task, width, theme, now, false));
    return new Text([...rows, summary].join("\n"), 0, 0);
  }

  const container = new Container();
  const markdownTheme = getMarkdownTheme();
  for (const task of tasks) {
    container.addChild(new Text(taskRow(task, width, theme, now, true), 0, 0));
    if (task.sessionFile) {
      container.addChild(
        new Text(theme.fg("dim", indent(task.sessionFile)), 0, 0),
      );
    }
    if (task.error) {
      container.addChild(new Text(theme.fg("error", indent(task.error)), 0, 0));
    }
    if (task.output) {
      container.addChild(new Markdown(task.output, 2, 0, markdownTheme));
    }
  }
  container.addChild(new Text(summary, 0, 0));
  return container;
}
