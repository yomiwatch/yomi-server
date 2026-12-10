// The subtitle actions of the detail page: search for a title, season or
// episode, replace a downloaded subtitle by another one, and sync the
// subtitles of a movie or episode again. All are background work on the
// server (202 / 204). The page follows GET /subtitles/status until the
// queued work has been seen running and has finished, then reloads.
// Search and reject need an active subtitle provider (status `enabled`) and
// are hidden without one; that is checked again when the window gets the
// focus back (a provider may have been switched on elsewhere) and when an
// action is refused with subtitles_off. Sync downloads nothing: it is there
// whenever the server has a subtitle worker (the status answers).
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

/** Checks the subtitles of a movie or episode again. */
export type SyncSubtitles = (itemId: number) => void;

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
  const [reachable, setReachable] = createSignal(false);
  const [working, setWorking] = createSignal(false);
  const [error, setError] = createSignal<ApiError>();
  let alive = true;
  onCleanup(() => {
    alive = false;
    window.removeEventListener("focus", check);
  });

  function seen(s: SubtitleStatus) {
    if (!alive) return;
    setEnabled(s.enabled);
    setReachable(true);
  }
  function check() {
    void api<SubtitleStatus>("GET", "/subtitles/status").then(seen, () => {
      if (!alive) return;
      setEnabled(false); // 409 subtitles_off: no subtitle worker, no buttons
      setReachable(false);
    });
  }
  void fetchQuery<SubtitleStatus>("/subtitles/status").then(seen, () => {});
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
  const sync: SyncSubtitles = (id) => void run(() => api("POST", `/items/${id}/subtitles/sync`));
  return { actions: () => (enabled() ? actions : undefined), sync: () => (reachable() ? sync : undefined), busy: working, error };
}
