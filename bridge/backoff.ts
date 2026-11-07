export const RETRY_MIN_MS = 250;
export const RETRY_MAX_MS = 10_000;
export const MAX_UNAVAILABLE = 5;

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
