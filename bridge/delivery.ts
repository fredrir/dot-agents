import { setTimeout as sleep } from "node:timers/promises";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { isFenced, isUnavailable } from "./client.ts";
import type { AgentView } from "./gen/dotagents/v1/kernel_pb.ts";
import { markLost, type Session } from "./session.ts";

export const MESSAGE_TYPE = "dot-agents";
const RETRY_MS = 1000;
const MAX_UNAVAILABLE = 3;

export interface Delivered {
  kind: string;
  sender: string;
}

export function startDelivery(
  pi: ExtensionAPI,
  session: Session,
  onViews: () => void,
): void {
  const delivered = new Set<bigint>();
  let pulling = false;
  let again = false;

  const pull = async (): Promise<void> => {
    if (pulling) {
      again = true;
      return;
    }
    pulling = true;
    try {
      do {
        again = false;
        const { messages } = await session.client.pullInbox({
          caller: session.caller,
        });
        const fresh = messages.filter((message) => !delivered.has(message.seq));
        for (const message of fresh) {
          pi.sendMessage<Delivered>(
            {
              customType: MESSAGE_TYPE,
              content: message.parts.map((part) => ({
                type: "text" as const,
                text: part,
              })),
              display: true,
              details: { kind: message.kind, sender: message.sender },
            },
            { deliverAs: "steer", triggerTurn: true },
          );
          delivered.add(message.seq);
        }
        if (fresh.length) {
          await session.client.ackInbox({
            caller: session.caller,
            seqs: fresh.map((message) => message.seq),
          });
        }
      } while (again && !session.closed.signal.aborted);
    } finally {
      pulling = false;
    }
  };

  const apply = (agents: readonly AgentView[], replace: boolean) => {
    if (replace) session.views.clear();
    for (const agent of agents) session.views.set(agent.id, agent);
    onViews();
  };

  void (async () => {
    let unavailable = 0;
    while (!session.closed.signal.aborted && !session.dead) {
      try {
        const stream = session.client.subscribe(
          { caller: session.caller, team: session.root },
          { signal: session.closed.signal },
        );
        for await (const event of stream) {
          unavailable = 0;
          switch (event.kind.case) {
            case "resync":
              if (session.root) apply(event.kind.value.agents, true);
              await pull();
              break;
            case "inboxReady":
              await pull();
              break;
            case "agentChanged":
              if (event.kind.value.agent)
                apply([event.kind.value.agent], false);
              break;
          }
        }
      } catch (error) {
        if (session.closed.signal.aborted) return;
        unavailable = isUnavailable(error) ? unavailable + 1 : 0;
        if (isFenced(error) || unavailable >= MAX_UNAVAILABLE) {
          markLost(session);
          return;
        }
      }
      await sleep(RETRY_MS, undefined, { signal: session.closed.signal }).catch(
        () => {},
      );
    }
  })();
}
