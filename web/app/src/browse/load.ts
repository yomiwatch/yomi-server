// Loading helpers for the browse pages.
import { createEffect, createSignal, onCleanup } from "solid-js";
import type { Item } from "@yomiwatch/sdk/api/types";
import { useSession } from "../state/session";

export interface Load<T> {
  /** The answer; undefined while loading or after a failure. */
  data(): T | undefined;
  /** The failure; undefined while loading or after an answer. */
  error(): unknown;
  /** Asks again. */
  retry(): void;
}

/**
 * Runs `fetch` now and again whenever a signal it reads synchronously changes
 * (the route id, a search term) or `retry()` is called. A run that is
 * replaced or cleaned up is aborted and its answer dropped. A failure goes to
 * the session's `handleAuthError` first (sign-out, profile choice); only a
 * failure it did not handle shows up in `error()`.
 */
export function createLoad<T>(fetch: (signal: AbortSignal) => Promise<T>): Load<T> {
  const session = useSession();
  const [data, setData] = createSignal<T>();
  const [error, setError] = createSignal<unknown>();
  const [attempt, setAttempt] = createSignal(0);

  createEffect(() => {
    attempt();
    const ctl = new AbortController();
    onCleanup(() => ctl.abort());
    setData(undefined);
    setError(undefined);
    let p: Promise<T>;
    try {
      p = fetch(ctl.signal);
    } catch (e) {
      p = Promise.reject(e);
    }
    p.then(
      (v) => {
        if (!ctl.signal.aborted) setData(() => v);
      },
      (e: unknown) => {
        if (ctl.signal.aborted || session.handleAuthError(e)) return;
        setError(() => e ?? new Error("load failed"));
      },
    );
  });

  return { data, error, retry: () => setAttempt((n) => n + 1) };
}

/** Where the player for `item` starts at `startSeconds`. */
export function playHref(item: Item, startSeconds: number): string {
  return `/watch/${item.id}?t=${Math.floor(startSeconds)}`;
}
