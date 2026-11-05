import type PQueue from "p-queue";
import { type ChildSpec, type Launcher, Subagent } from "./child.ts";

export class Registry {
  private readonly children = new Map<string, Subagent>();
  private readonly counters = new Map<string, number>();
  private readonly listeners = new Set<() => void>();

  create(
    agent: string,
    spec: ChildSpec,
    launcher: Launcher,
    env: NodeJS.ProcessEnv,
    queue: PQueue,
  ): Subagent {
    const count = (this.counters.get(agent) ?? 0) + 1;
    this.counters.set(agent, count);
    const child = new Subagent(
      `${agent}-${count}`,
      agent,
      spec,
      launcher,
      env,
      queue,
    );
    this.children.set(child.state.id, child);
    child.subscribe(() => {
      for (const listener of this.listeners) listener();
    });
    return child;
  }

  get(id: string): Subagent | undefined {
    return this.children.get(id);
  }

  active(): Subagent[] {
    return [...this.children.values()].filter((child) => !child.finished);
  }

  unreported(): Subagent[] {
    return [...this.children.values()].filter((child) => !child.delivered);
  }

  onChange(listener: () => void): void {
    this.listeners.add(listener);
  }

  async killAll(): Promise<void> {
    const active = this.active();
    for (const child of active) child.kill();
    await Promise.all(active.map((child) => child.done));
    this.children.clear();
    this.counters.clear();
  }
}
