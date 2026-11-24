// The shared GET /status poller. Every screen that shows status calls
// useStatus(); one poller serves them all. It polls every 2 s while a scan,
// the TMDB enrichment or the re-fetch of age ratings runs, else every 15 s,
// only while at least one component uses it and the tab is visible. A
// request on its way is shared: whoever asks meanwhile (another screen, the
// navigation's version) gets its answer instead of a second request. Each answer's `now` sets the
// server clock (clock.ts).
import { createSignal, getOwner, onCleanup, type Accessor } from "solid-js";
import { api, toApiError, type ApiError } from "./api/client";
import type { Status } from "./api/types";
import { noteServerTime } from "./clock";

/** Poll interval while scans, enrichment or the re-fetch of ratings run. */
export const busyIntervalMs = 2_000;
/** Poll interval otherwise. */
export const idleIntervalMs = 15_000;

const [status, setStatus] = createSignal<Status>();
const [error, setError] = createSignal<ApiError>();
let users = 0;
let timer: ReturnType<typeof setTimeout> | undefined;
// The request on its way, if any.
let current: Promise<void> | undefined;
// A fresh poll was asked for while one was running: poll again when it ends.
let again = false;
// Bumped by resetStatus (sign-out): an answer to a poll started before that
// belongs to the previous session and is dropped.
let generation = 0;

function busy(s: Status | undefined): boolean {
  return (
    (s?.scans?.length ?? 0) > 0 ||
    s?.enrichment?.running === true ||
    s?.ratingRefetch?.running === true ||
    s?.metadataRefetch?.running === true
  );
}

function hidden(): boolean {
  return typeof document !== "undefined" && document.visibilityState === "hidden";
}

function stop(): void {
  if (timer !== undefined) clearTimeout(timer);
  timer = undefined;
}

function schedule(): void {
  stop();
  if (users === 0 || hidden()) return;
  timer = setTimeout(() => void poll(true), busy(status()) ? busyIntervalMs : idleIntervalMs);
}

/** One GET /status; afterwards the next poll is scheduled (or run at once when asked for meanwhile). */
function request(): Promise<void> {
  stop();
  const gen = generation;
  const p = (async () => {
    try {
      const s = await api<Status>("GET", "/status");
      if (gen === generation) {
        setStatus(s);
        setError(undefined);
        noteServerTime(s.now);
      }
    } catch (e) {
      // Keep the last status; the next poll tries again. Auth errors are
      // handled by the API client (sign-in / password screen).
      if (gen === generation) setError(toApiError(e));
    }
  })();
  current = p;
  return p.then(() => {
    // After a sign-out this request is no longer the current one.
    if (current !== p) return;
    current = undefined;
    if (again) {
      again = false;
      return poll(true);
    }
    schedule();
  });
}

/**
 * Polls now. `fresh`: the answer must be asked for after this call (after a
 * scan started, say); otherwise a request on its way will do.
 */
function poll(fresh: boolean): Promise<void> {
  if (users === 0 || hidden()) return Promise.resolve();
  if (current) {
    if (fresh) again = true;
    return current;
  }
  return request();
}

function onVisibilityChange(): void {
  if (hidden()) stop();
  else void poll(false);
}

/**
 * The latest GET /status (undefined until the first answer). Polls while the
 * calling component is mounted; call it inside a component.
 */
export function useStatus(): Accessor<Status | undefined> {
  users++;
  if (users === 1) {
    document.addEventListener("visibilitychange", onVisibilityChange);
    void poll(false);
  }
  if (getOwner()) {
    onCleanup(() => {
      users--;
      if (users === 0) {
        stop();
        document.removeEventListener("visibilitychange", onVisibilityChange);
      }
    });
  }
  return status;
}

/** Polls now (e.g. right after starting a scan), then on the usual schedule. */
export function refreshStatus(): Promise<void> {
  return poll(true);
}

/**
 * Makes sure a status is known, also without a screen that polls (the
 * navigation's version on any page): resolves at once when one is, joins
 * the request on its way, or asks once. Never rejects (see statusError).
 */
export function ensureStatus(): Promise<void> {
  if (status()) return Promise.resolve();
  return current ?? request();
}

/**
 * The latest GET /status without polling: for following the polls that
 * other components run (e.g. to retry something after each one).
 */
export const latestStatus: Accessor<Status | undefined> = status;

/** The error of the last poll, cleared by the next successful one (reactive). */
export const statusError: Accessor<ApiError | undefined> = error;

/**
 * Forgets the last status (on sign-out, so the next admin starts empty); a
 * poll still on its way is dropped when it answers.
 */
export function resetStatus(): void {
  generation++;
  current = undefined;
  again = false;
  // The dropped request would have scheduled the next poll: do that here
  // (nothing happens without a screen that uses the status).
  schedule();
  setStatus(undefined);
  setError(undefined);
}
