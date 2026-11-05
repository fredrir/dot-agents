import type { Usage } from "@earendil-works/pi-ai";

export function emptyUsage(): Usage {
  return {
    input: 0,
    output: 0,
    cacheRead: 0,
    cacheWrite: 0,
    totalTokens: 0,
    cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 },
  };
}

export function addUsage(into: Usage, from: Usage | undefined): Usage {
  if (!from) return into;
  into.input += from.input || 0;
  into.output += from.output || 0;
  into.cacheRead += from.cacheRead || 0;
  into.cacheWrite += from.cacheWrite || 0;
  into.totalTokens += from.totalTokens || 0;
  into.cost.input += from.cost?.input || 0;
  into.cost.output += from.cost?.output || 0;
  into.cost.cacheRead += from.cost?.cacheRead || 0;
  into.cost.cacheWrite += from.cost?.cacheWrite || 0;
  into.cost.total += from.cost?.total || 0;
  return into;
}
