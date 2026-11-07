import {
  Code,
  ConnectError,
  createClient,
  type Client,
  type Interceptor,
} from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-node";
import { KernelService } from "./gen/dotagents/v1/kernel_pb.ts";

export type KernelClient = Client<typeof KernelService>;

// The kernel accepts exactly one root attach, authenticated by this header.
export const ROOT_TOKEN_HEADER = "X-Dot-Agents-Root-Token";

export interface Caller {
  agentId: string;
  leaseEpoch: bigint;
  dialogId: bigint;
}

export function connect(socketPath: string, rootToken?: string): KernelClient {
  // A root session presents the kernel token on every call, so the token never
  // has to be threaded through individual request options. The kernel requires
  // it for team-wide RPCs and for any caller that claims the root agent id.
  const interceptors: Interceptor[] = rootToken
    ? [
        (next) => async (request) => {
          request.header.set(ROOT_TOKEN_HEADER, rootToken);
          return next(request);
        },
      ]
    : [];
  const transport = createConnectTransport({
    baseUrl: "http://dot-agents",
    httpVersion: "1.1",
    nodeOptions: { socketPath },
    interceptors,
  });
  return createClient(KernelService, transport);
}

// Another process now holds this agent's lease or the team's kernel lease.
export function isFenced(error: unknown): boolean {
  return ConnectError.from(error).code === Code.FailedPrecondition;
}

export function isUnavailable(error: unknown): boolean {
  return ConnectError.from(error).code === Code.Unavailable;
}

export function isCanceled(error: unknown): boolean {
  return ConnectError.from(error).code === Code.Canceled;
}

export function errorText(error: unknown): string {
  return error instanceof ConnectError
    ? error.rawMessage
    : error instanceof Error
      ? error.message
      : String(error);
}
