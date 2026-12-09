// Watched state and spoilers: what the "mark as (un)watched" controls show and
// do, and which episodes hide their still and description.
import { createSignal } from "solid-js";
import type { Item, Profile } from "@yomiwatch/sdk/api/types";
import { useSession, type WebTv } from "../state/session";
import { failureText } from "../ui/ErrorText";

/**
 * A movie or episode by its progress; a series or season when all of its
 * episodes are watched (the server leaves watchedCount out when it is 0).
 */
export function isWatched(item: Item): boolean {
  if (item.kind === "series" || item.kind === "season") {
    const total = item.episodeCount ?? 0;
    return total > 0 && (item.watchedCount ?? 0) >= total;
  }
  return item.progress?.watched === true;
}

/** The profile's "hide spoilers" setting (newer than the SDK's Profile type). */
export function hidesSpoilers(p: Profile | null): boolean {
  return (p as (Profile & { hideSpoilers?: boolean }) | null)?.hideSpoilers === true;
}

/** With the setting on, an episode not watched and not started shows no still and no description. */
export function spoilerHidden(ep: Item, hide: boolean): boolean {
  if (!hide) return false;
  const p = ep.progress;
  return !p || (!p.watched && p.positionS <= 0);
}

// Bumped after every change, so the browse pages' loads fetch again (see load.ts).
const [version, setVersion] = createSignal(0);
export const watchedVersion = version;

// The quiet reloads (load.ts) that a change started and that have not ended yet,
// and who waits for them all to end (answered, failed or aborted).
let reloading = 0;
let waiting: (() => void)[] = [];

/** load.ts: a quiet reload starts; call the result when it ends (more calls are ignored). */
export function reloadStarted(): () => void {
  reloading++;
  let ended = false;
  return () => {
    if (ended) return;
    ended = true;
    reloading--;
    if (reloading === 0) {
      const all = waiting;
      waiting = [];
      for (const f of all) f();
    }
  };
}

/** Runs `f` once the reloads after the last change have ended; now if there are none. */
export function whenReloadsEnd(f: () => void): void {
  if (reloading === 0) f();
  else waiting.push(f);
}

/** Marks `id` (a movie, episode, season or series) watched or not, then has the pages reload. */
export async function markWatched(tv: WebTv, id: number, watched: boolean): Promise<void> {
  await tv.setWatched(id, watched);
  // The loads on screen start their reloads synchronously here.
  setVersion((v) => v + 1);
}

/**
 * One (un)watched request at a time. `set` resolves true on success; a failure
 * goes to the session first (sign-out, profile choice), else to `fail` (or the
 * call's own `onFail`, for a page with messages in more than one place) as a short text.
 */
export function createWatchedAction(fail: (message: string) => void) {
  const session = useSession();
  const [busy, setBusy] = createSignal<number | null>(null);
  async function set(id: number, watched: boolean, onFail: (message: string) => void = fail): Promise<boolean> {
    if (busy() !== null) return false;
    setBusy(id);
    fail("");
    if (onFail !== fail) onFail("");
    try {
      await markWatched(session.tv, id, watched);
      return true;
    } catch (e) {
      if (!session.handleAuthError(e)) onFail(failureText(e));
      return false;
    } finally {
      setBusy(null);
    }
  }
  return { busy, set };
}

/**
 * The backdrop of an item on Home; an episode without one falls back to its still. Home shows
 * everything, also with "hide spoilers" on (as on the TV): an episode there is the one you are
 * watching or the next one to watch. Spoilers stay hidden in a series' episode list.
 */
export function homeBackdropPath(item: Item): string {
  if (item.images.backdrop || item.kind !== "episode") return item.images.backdrop;
  return item.images.still;
}
