import { type Static, Type } from "typebox";
import { Value } from "typebox/value";

const Thinking = Type.Enum([
  "off",
  "minimal",
  "low",
  "medium",
  "high",
  "xhigh",
  "max",
]);
const Names = Type.Array(Type.String({ minLength: 1 }));

const RoleOverride = Type.Object({
  model: Type.Optional(Type.String({ minLength: 1 })),
  thinking: Type.Optional(Thinking),
  tools: Type.Optional(Names),
  extensions: Type.Optional(Names),
});

export const SettingsSchema = Type.Object({
  concurrency: Type.Integer({ minimum: 1, maximum: 16, default: 8 }),
  agentScope: Type.Enum(["user", "project", "both"], { default: "user" }),
  piBinary: Type.Union([Type.String({ minLength: 1 }), Type.Null()], {
    default: null,
  }),
  defaultModel: Type.Optional(Type.String({ minLength: 1 })),
  defaultThinking: Type.Optional(Thinking),
  defaultExtensions: Type.Optional(Names),
  agentOverrides: Type.Record(Type.String(), RoleOverride, { default: {} }),
});

export type Settings = Static<typeof SettingsSchema>;
export type AgentScope = Settings["agentScope"];

export function parseSettings(raw: unknown): {
  settings: Settings;
  error?: string;
} {
  const defaults = Value.Default(SettingsSchema, {}) as Settings;
  if (raw === undefined) return { settings: defaults };
  const settings = Value.Default(SettingsSchema, structuredClone(raw));
  if (Value.Check(SettingsSchema, settings)) return { settings };
  const [first] = Value.Errors(SettingsSchema, settings);
  const where = first ? `${first.instancePath || "/"} ${first.message}` : "";
  return { settings: defaults, error: `subagents${where}` };
}
