// Form helpers.
import { createSignal, type Accessor } from "solid-js";
import { ApiError, toApiError } from "./api/client";

export interface Action<A extends unknown[], R> {
  /**
   * Runs the action. Resolves undefined when it failed (see `error`), was
   * already running, or fn itself resolved undefined (a 204): check `error()`.
   */
  run: (...a: A) => Promise<R | undefined>;
  /** True while a run is in progress (bind to Button `busy`). */
  pending: Accessor<boolean>;
  /** The error of the last finished run; cleared when a run succeeds. */
  error: Accessor<ApiError | undefined>;
}

/**
 * Wraps an async call (usually `api(...)`) for a form or button: calls made
 * while one is pending are ignored (no double submit), and a failure is kept
 * in `error` as an ApiError (show it with `errorText`) instead of throwing,
 * so the form keeps its input.
 */
export function createAction<A extends unknown[], R>(fn: (...a: A) => Promise<R>): Action<A, R> {
  const [pending, setPending] = createSignal(false);
  const [error, setError] = createSignal<ApiError>();
  let running = false;

  async function run(...a: A): Promise<R | undefined> {
    if (running) return undefined;
    running = true;
    setPending(true);
    try {
      const result = await fn(...a);
      setError(undefined);
      return result;
    } catch (e) {
      setError(toApiError(e));
      return undefined;
    } finally {
      running = false;
      setPending(false);
    }
  }

  return { run, pending, error };
}
