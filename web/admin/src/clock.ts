// The server's clock. Times in the API ("2 minutes ago", last scan, last
// sign-in) are the server's; a server whose clock is off (an hour on a home
// server is common) would make them read wrong against the browser's
// clock. GET /status and GET /events send `now`; relative times are
// computed against that.
import { createSignal } from "solid-js";

// Server time minus browser time, in ms (0 until the server said).
const [offset, setOffset] = createSignal(0);

/** Ignore differences below this: request latency, not a wrong clock. */
const jitterMs = 2_000;

/** Notes the server's `now` (RFC 3339) from a response; ignores anything else. */
export function noteServerTime(now: unknown): void {
  if (typeof now !== "string") return;
  const at = Date.parse(now);
  if (Number.isNaN(at)) return;
  const next = at - Date.now();
  if (Math.abs(next - offset()) >= jitterMs) setOffset(next);
}

/** The current time on the server's clock, in ms since the epoch (reactive). */
export function serverNow(): number {
  return Date.now() + offset();
}

/**
 * `browserMs` (Date.now() taken by a screen's own ticking clock) on the
 * server's clock. Reactive: re-renders when the server's clock first
 * arrives, not only on the screen's next tick.
 */
export function toServerTime(browserMs: number): number {
  return browserMs + offset();
}

/** Back to the browser's clock (sign-out; tests). */
export function resetServerTime(): void {
  setOffset(0);
}
