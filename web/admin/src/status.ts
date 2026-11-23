// The shared GET /status poller. Every screen that shows status calls
// useStatus(); one poller serves them all. It polls every 2 s while a scan
// or the TMDB enrichment runs, else every 15 s, only while at least one
// component uses it and the tab is visible.
import { createSignal, getOwner, onCleanup, type Accessor } from "solid-js";
import { api, toApiError, type ApiError } from "./api/client";
import type { Status } from "./api/types";

/** Poll interval while scans or enrichment run. */
export const busyIntervalMs = 2_000;
/** Poll interval otherwise. */
export const idleIntervalMs = 15_000;

const [status, setStatus] = createSignal<Status>();
const [error, setError] = createSignal<ApiError>();
let users = 0;
let timer: ReturnType<typeof setTimeout> | undefined;
let inFlight = false;
// A poll was asked for while one was running: poll again when it ends.
let again = false;
// Bumped by resetStatus (sign-out): an answer to a poll started before that
// belongs to the previous session and is dropped.
let generation = 0;

function busy(s: Status | undefined): boolean {
  return (s?.scans?.length ?? 0) > 0 || s?.enrichment?.running === true;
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
  timer = setTimeout(() => void poll(), busy(status()) ? busyIntervalMs : idleIntervalMs);
}

async function poll(): Promise<void> {
  if (users === 0 || hidden()) return;
  if (inFlight) {
    again = true;
    return;
  }
  stop();
  inFlight = true;
  const gen = generation;
  try {
    const s = await api<Status>("GET", "/status");
    if (gen === generation) {
      setStatus(s);
      setError(undefined);
    }
  } catch (e) {
    // Keep the last status; the next poll tries again. Auth errors are
    // handled by the API client (sign-in / password screen).
    if (gen === generation) setError(toApiError(e));
  } finally {
    inFlight = false;
  }
  if (again) {
    again = false;
    return poll();
  }
  schedule();
}

function onVisibilityChange(): void {
  if (hidden()) stop();
  else void poll();
}

/**
 * The latest GET /status (undefined until the first answer). Polls while the
 * calling component is mounted; call it inside a component.
 */
export function useStatus(): Accessor<Status | undefined> {
  users++;
  if (users === 1) {
    document.addEventListener("visibilitychange", onVisibilityChange);
    void poll();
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
  return poll();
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
  setStatus(undefined);
  setError(undefined);
}
