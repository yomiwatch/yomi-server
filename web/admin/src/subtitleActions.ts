// The subtitle actions of the detail page: search for a title, season or
// episode, and replace a downloaded subtitle by another one. Both are
// background work on the server (202 / 204): the page reloads when the
// worker is done. Without an OpenSubtitles key the server answers 409
// subtitles_off for GET /subtitles/status and the actions are hidden.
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

/** How long to wait between looks at the worker; tests shorten it. */
export const subtitlePoll = { ms: 1500, maxTries: 20 };

/** `onStarted` runs when a request was accepted, `onChanged` when the worker is idle again. */
export function createSubtitleActions(onStarted: () => void, onChanged: () => void) {
  const [enabled, setEnabled] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<ApiError>();
  let alive = true;
  onCleanup(() => (alive = false));
  void fetchQuery<SubtitleStatus>("/subtitles/status").then(
    () => alive && setEnabled(true),
    () => {}, // 409 subtitles_off or no worker: no buttons
  );

  async function run(request: () => Promise<unknown>) {
    setError(undefined);
    setBusy(true);
    try {
      await request();
    } catch (e) {
      setBusy(false);
      setError(toApiError(e));
      return;
    }
    onStarted();
    // The worker runs in the background: wait until it is idle, then reload.
    for (let i = 0; i < subtitlePoll.maxTries && alive; i++) {
      await new Promise((r) => setTimeout(r, subtitlePoll.ms));
      if (!alive) return;
      try {
        if (!(await api<SubtitleStatus>("GET", "/subtitles/status")).running) break;
      } catch {
        break;
      }
    }
    if (!alive) return;
    setBusy(false);
    onChanged();
  }

  const actions: SubtitleActions = {
    search: (id) => void run(() => api("POST", `/items/${id}/subtitles/search`)),
    reject: (id) => void run(() => api("POST", `/subtitles/${id}/reject`)),
  };
  return { actions: () => (enabled() ? actions : undefined), busy, error };
}
