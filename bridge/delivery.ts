import { setTimeout as sleep } from "node:timers/promises";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { backoffDelay, MAX_UNAVAILABLE } from "./backoff.ts";
import { isFenced, isUnavailable } from "./client.ts";
import type { AgentView } from "./gen/dotagents/v1/kernel_pb.ts";
import { markLost, type Session } from "./session.ts";
import { sanitizeParts, sanitizeText } from "./sanitize.ts";

export const MESSAGE_TYPE = "dot-agents";

export interface Delivered {
  kind: string;
  sender: string;
}

export function startDelivery(
  pi: ExtensionAPI,
  session: Session,
  onViews: () => void,
): void {
  // Inbox seqs are global and sparse (tasks are filtered out of pulls), so a
  // running max watermark is the only bounded dedupe set. Anything at or below
  // `ackedThrough` was acknowledged and can never be returned again; the small
  // set only holds messages sent to pi but not yet acked, so it stays bounded
  // by one pull batch instead of growing for the life of the session.
  let ackedThrough = 0n;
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
        let highWater = ackedThrough;
        for (const message of messages) {
          if (message.seq > highWater) highWater = message.seq;
          if (message.seq <= ackedThrough || delivered.has(message.seq))
            continue;
          pi.sendMessage<Delivered>(
            {
              customType: MESSAGE_TYPE,
              content: sanitizeParts(message.parts).map((text) => ({
                type: "text" as const,
                text,
              })),
              display: true,
              details: {
                kind: sanitizeText(message.kind),
                sender: sanitizeText(message.sender),
              },
            },
            { deliverAs: "steer", triggerTurn: true },
          );
          delivered.add(message.seq);
        }
        if (messages.length) {
          // Ack every returned message, including ones resent after a failed
          // ack: they are already in pi and must not block the watermark.
          await session.client.ackInbox({
            caller: session.caller,
            seqs: messages.map((message) => message.seq),
          });
          ackedThrough = highWater;
          for (const seq of delivered) {
            if (seq <= ackedThrough) delivered.delete(seq);
          }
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
          // A received event proves the kernel is reachable.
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
        // A cleanly ended stream is not a connection failure.
        unavailable = 0;
      } catch (error) {
        if (session.closed.signal.aborted) return;
        unavailable = isUnavailable(error) ? unavailable + 1 : 0;
        if (isFenced(error) || unavailable >= MAX_UNAVAILABLE) {
          markLost(session);
          return;
        }
      }
      const delay = backoffDelay(unavailable);
      await sleep(delay, undefined, {
        signal: session.closed.signal,
      }).catch(() => {});
    }
  })();
}
