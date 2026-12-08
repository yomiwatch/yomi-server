// The subtitle actions of the detail page: search for a title, season or
// episode, and replace a downloaded subtitle by another one. Both are
// background work on the server (202 / 204). The page follows GET
// /subtitles/status until the queued work has been seen running and has
// finished, then reloads. Without an active subtitle provider the server
// answers 409 subtitles_off and the actions are hidden; that is checked
// again when the window gets the focus back (a provider may have been
// switched on elsewhere) and when an action is refused with subtitles_off.
import { createSignal, onCleanup } from "solid-js";
import { api, toApiError, type ApiError } from "./api/client";
import type { SubtitleStatus } from "./api/types";
import { fetchQuery } from "./queries";

export interface SubtitleActions {
  /** Searches subtitles for a movie, series, season or episode. */
  search(itemId: number): void;
  /** Rejects a downloaded or corrected subtitle and looks for another. */
  reject(subtitleId: number): void;
}

/**
 * Between two looks at the worker, the number of looks to give a started job
 * time to show up as running or queued, and the most looks in all (after
 * those the page says it is still busy).
 */
export const subtitlePoll = { ms: 1500, graceTries: 3, maxTries: 80 };

/** Whether the worker has something to do. */
function busy(s: SubtitleStatus): boolean {
  return s.running || (s.queued ?? 0) > 0;
}

/** `onStarted` runs when a request was accepted, `onChanged` when the worker is idle again (or the wait ran out). */
export function createSubtitleActions(onStarted: () => void, onChanged: (stillBusy: boolean) => void) {
  const [enabled, setEnabled] = createSignal(false);
  const [working, setWorking] = createSignal(false);
  const [error, setError] = createSignal<ApiError>();
  let alive = true;
  onCleanup(() => {
    alive = false;
    window.removeEventListener("focus", check);
  });

  function check() {
    void api<SubtitleStatus>("GET", "/subtitles/status").then(
      () => alive && setEnabled(true),
      () => alive && setEnabled(false), // 409 subtitles_off or no worker: no buttons
    );
  }
  void fetchQuery<SubtitleStatus>("/subtitles/status").then(
    () => alive && setEnabled(true),
    () => {},
  );
  window.addEventListener("focus", check);

  async function run(request: () => Promise<unknown>) {
    if (working()) return;
    setError(undefined);
    setWorking(true);
    try {
      await request();
    } catch (e) {
      setWorking(false);
      const err = toApiError(e);
      if (err.code === "subtitles_off") setEnabled(false);
      setError(err);
      return;
    }
    onStarted();
    // A job shows up as running or queued; once seen, wait for it to end. A
    // job too quick to be seen ends after the grace looks.
    let seen = false;
    let timedOut = true;
    for (let i = 0; i < subtitlePoll.maxTries && alive; i++) {
      await new Promise((r) => setTimeout(r, subtitlePoll.ms));
      if (!alive) return;
      try {
        const b = busy(await api<SubtitleStatus>("GET", "/subtitles/status"));
        seen ||= b;
        if (!b && (seen || i + 1 >= subtitlePoll.graceTries)) {
          timedOut = false;
          break;
        }
      } catch {
        timedOut = false;
        break;
      }
    }
    if (!alive) return;
    setWorking(false);
    onChanged(timedOut);
  }

  const actions: SubtitleActions = {
    search: (id) => void run(() => api("POST", `/items/${id}/subtitles/search`)),
    reject: (id) => void run(() => api("POST", `/subtitles/${id}/reject`)),
  };
  return { actions: () => (enabled() ? actions : undefined), busy: working, error };
}
