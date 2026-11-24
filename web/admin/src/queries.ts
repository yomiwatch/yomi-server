// Shared GET requests for the lists on the pages (libraries, devices,
// households…), with what they answered kept for the session.
//
// - A request on its way is shared: two components that need the same list
//   on one page (Devices and its pairing form both need the households) make
//   one request. A request asked for before a change (any successful
//   POST/PUT/DELETE) is not joined: its answer may be outdated.
// - The last answer per path is kept (cachedQuery), so a page visited again
//   shows its list at once while fetchQuery refreshes it in the background.
//   A successful change anywhere forgets all kept answers (the page that
//   made it reloads what it shows), so no page shows a list from before it.
// - prefetchPage starts a page's requests on a full page load together with
//   GET /session, instead of after it; the page then takes those answers
//   instead of asking again.
import { api, onApiSuccess } from "./api/client";

interface Entry {
  /** The last answer, if any. */
  value?: unknown;
  has: boolean;
  /** Answered by a prefetch and not taken by a page yet. */
  unclaimed: boolean;
  /** A page took the prefetched answer; it stays for its other components in the same pass. */
  claiming: boolean;
  /** The request on its way and the number of changes when it was asked. */
  current?: Promise<unknown>;
  currentWrites: number;
  /** Whether a page asked for the request on its way (not only a prefetch). */
  currentClaimed: boolean;
  /** Numbers the requests; an older answer never replaces a newer one. */
  seq: number;
  storedSeq: number;
}

const entries = new Map<string, Entry>();
// Successful changes so far.
let writes = 0;
// Bumped by forgetQueries (sign-out): older answers are dropped.
let generation = 0;

function entry(path: string): Entry {
  let e = entries.get(path);
  if (!e) {
    e = { has: false, unclaimed: false, claiming: false, currentWrites: 0, currentClaimed: false, seq: 0, storedSeq: 0 };
    entries.set(path, e);
  }
  return e;
}

onApiSuccess((method) => {
  if (method === "GET") return;
  writes++;
  for (const e of entries.values()) {
    e.has = false;
    e.unclaimed = false;
    e.value = undefined;
  }
});

/**
 * GET `path` (relative to the API base): joins the request on its way (when
 * asked for after the last change), takes an answer a prefetch got for this
 * page, or asks. Rejects with the ApiError.
 */
export function fetchQuery<T>(path: string): Promise<T> {
  return query<T>(path, false);
}

function query<T>(path: string, prefetch: boolean): Promise<T> {
  const e = entry(path);
  if (e.current && e.currentWrites === writes) {
    // A page joined the prefetch: its answer is taken.
    if (!prefetch) e.currentClaimed = true;
    return e.current as Promise<T>;
  }
  if (e.unclaimed && e.has && !prefetch) {
    // Every component of the page being shown takes it (Devices and its
    // pairing form, mounted in the same pass); a later refresh asks again.
    if (!e.claiming) {
      e.claiming = true;
      void Promise.resolve().then(() => {
        e.claiming = false;
        e.unclaimed = false;
      });
    }
    return Promise.resolve(e.value as T);
  }
  const gen = generation;
  const seq = ++e.seq;
  const p = api<T>("GET", path).then(
    (v) => {
      done();
      if (gen === generation && seq > e.storedSeq) {
        e.storedSeq = seq;
        e.value = v;
        e.has = true;
        e.unclaimed = prefetch && !joined;
      }
      return v;
    },
    (err: unknown) => {
      done();
      throw err;
    },
  );
  // Whether a page joined this request (set by done()).
  let joined = false;
  function done() {
    if (e.current === p) {
      joined = e.currentClaimed;
      e.current = undefined;
    }
  }
  e.current = p;
  e.currentWrites = writes;
  e.currentClaimed = !prefetch;
  return p;
}

/** The last answer to GET `path` this session (undefined if none, or forgotten after a change). */
export function cachedQuery<T>(path: string): T | undefined {
  const e = entries.get(path);
  return e?.has ? (e.value as T) : undefined;
}

const pageQueries = new Map<string, string[]>();

/** The GET paths the page at `pagePath` (relative to /admin) loads first. */
export function registerPrefetch(pagePath: string, paths: string[]): void {
  pageQueries.set(pagePath, paths);
}

/**
 * Starts the requests of the page at `pagePath` (relative to /admin), if it
 * has any. Failures are ignored here: the page asks again and shows them.
 */
export function prefetchPage(pagePath: string): void {
  for (const path of pageQueries.get(pagePath) ?? []) {
    const e = entry(path);
    if (e.current) continue;
    query(path, true).catch(() => {});
  }
}

/** Forgets every kept answer (on sign-out; tests); answers on their way are dropped. */
export function forgetQueries(): void {
  generation++;
  entries.clear();
}
