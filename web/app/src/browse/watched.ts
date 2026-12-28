// Watched state: what the "mark as (un)watched" controls show and do. Which
// episodes are spoilers is the SDK's spoilerHidden (api/items).
import { createSignal } from "solid-js";
import type { Item } from "@yomiwatch/sdk/api/types";
import type { TvApi } from "@yomiwatch/sdk/api/tv";
import { useSession } from "../state/session";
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
export async function markWatched(tv: TvApi, id: number, watched: boolean): Promise<void> {
  await tv.setWatched(id, watched);
  // The loads on screen start their reloads synchronously here.
  setVersion((v) => v + 1);
}

/** Takes `id` off Continue watching (an episode takes its series off), then has the pages reload. */
export async function removeFromContinue(tv: TvApi, id: number): Promise<void> {
  await tv.removeFromContinue(id);
  setVersion((v) => v + 1);
}

/**
 * One (un)watched request at a time. `set` resolves true on success; a failure
 * goes to the session first (sign-out, profile choice), else to `fail` (or the
 * call's own `onFail`, for a page with messages in more than one place) as a short text.
 * `run` does the same for another change of `id` (removing it from Continue watching).
 */
export function createWatchedAction(fail: (message: string) => void) {
  const session = useSession();
  const [busy, setBusy] = createSignal<number | null>(null);
  function set(id: number, watched: boolean, onFail: (message: string) => void = fail): Promise<boolean> {
    return run(id, () => markWatched(session.tv, id, watched), onFail);
  }
  async function run(id: number, change: () => Promise<void>, onFail: (message: string) => void = fail): Promise<boolean> {
    if (busy() !== null) return false;
    setBusy(id);
    fail("");
    if (onFail !== fail) onFail("");
    try {
      await change();
      return true;
    } catch (e) {
      if (!session.handleAuthError(e)) onFail(failureText(e));
      return false;
    } finally {
      setBusy(null);
    }
  }
  return { busy, set, run };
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
