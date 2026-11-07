/** Reconnect backoff shared by the bridge's subscription loops. */

export const RETRY_MIN_MS = 250;
export const RETRY_MAX_MS = 10_000;
/** Consecutive connection failures tolerated before the kernel counts as gone. */
export const MAX_UNAVAILABLE = 5;

/**
 * Exponential backoff capped at `max`, with full jitter in the upper half of
 * the interval so reconnecting agents do not stampede the kernel. `random`
 * returns a value in [0, 1); tests pass a fixed source.
 */
export function backoffDelay(
  attempt: number,
  min = RETRY_MIN_MS,
  max = RETRY_MAX_MS,
  random: () => number = Math.random,
): number {
  const lower = Math.max(1, min);
  const upper = Math.max(lower, max);
  let delay = lower;
  for (let i = 0; i < attempt && delay < upper; i++) {
    if (delay > upper / 2) {
      delay = upper;
      break;
    }
    delay *= 2;
  }
  delay = Math.min(delay, upper);
  const half = delay / 2;
  return half + random() * (delay - half);
}
