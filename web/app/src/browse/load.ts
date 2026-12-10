// Loading helpers for the browse pages.
import { createEffect, createSignal, on, onCleanup, untrack } from "solid-js";
import { createStore, reconcile } from "solid-js/store";
import type { Item } from "@yomiwatch/sdk/api/types";
import { useSession } from "../state/session";
import { reloadStarted, watchedVersion } from "./watched";

export interface Load<T> {
  /** The answer; undefined while loading or after a failure. */
  data(): T | undefined;
  /** The failure; undefined while loading or after an answer. */
  error(): unknown;
  /** Asks again. */
  retry(): void;
  /** Why the last quiet reload (after a watched change) failed; undefined after a success. The old answer stays in data(). */
  staleError(): unknown;
}

/**
 * Runs `fetch` now and again whenever a signal it reads synchronously changes
 * (the route id, a search term) or `retry()` is called. A run that is
 * replaced or cleaned up is aborted and its answer dropped. A failure goes to
 * the session's `handleAuthError` first (sign-out, profile choice); only a
 * failure it did not handle shows up in `error()`.
 *
 * After something was marked (un)watched it fetches again but keeps showing
 * the old answer until the new one is there (no spinner, no lost scroll); if
 * that fetch fails, the old answer stays and the failure is in staleError().
 * The new answer is merged into the old one by id (reconcile): an item that is
 * still there keeps its object, so a list's cards stay in place and only
 * change what changed. Replacing all cards at once shortened the page for a
 * moment, and the browser then lost the scroll position.
 */
export function createLoad<T>(fetch: (signal: AbortSignal) => Promise<T>): Load<T> {
  const session = useSession();
  const [store, setStore] = createStore<{ v?: T }>({});
  const data = () => store.v;
  const setData = (v: T | undefined, merge = false) =>
    merge ? setStore("v", reconcile(v, { key: "id" }) as never) : setStore({ v });
  const [error, setError] = createSignal<unknown>();
  const [attempt, setAttempt] = createSignal(0);
  const [staleError, setStaleError] = createSignal<unknown>();
  let keep = false;

  createEffect(() => {
    attempt();
    const ctl = new AbortController();
    onCleanup(() => ctl.abort());
    const quiet = keep && untrack(data) !== undefined;
    keep = false;
    const ended = quiet ? reloadStarted() : () => {};
    onCleanup(ended);
    if (!quiet) {
      setData(undefined);
      setError(undefined);
    }
    let p: Promise<T>;
    try {
      p = fetch(ctl.signal);
    } catch (e) {
      p = Promise.reject(e);
    }
    p.then(
      (v) => {
        if (ctl.signal.aborted) return;
        setStaleError(undefined);
        setData(v, quiet);
        ended();
      },
      (e: unknown) => {
        ended();
        if (ctl.signal.aborted || session.handleAuthError(e)) return;
        if (quiet) {
          setStaleError(() => e ?? new Error("load failed"));
          return;
        }
        setError(() => e ?? new Error("load failed"));
      },
    );
  });
  createEffect(
    on(
      watchedVersion,
      () => {
        keep = true;
        setAttempt((n) => n + 1);
      },
      { defer: true },
    ),
  );

  return { data, error, staleError, retry: () => setAttempt((n) => n + 1) };
}

/** Where the player for `item` starts at `startSeconds`. */
export function playHref(item: Item, startSeconds: number): string {
  return `/watch/${item.id}?t=${Math.floor(startSeconds)}`;
}
