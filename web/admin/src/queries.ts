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
//   An answer to a GET asked before such a change is not kept either. At
//   most maxKeptAnswers answers are kept (least recently used go first), so
//   paged lists can't grow the cache without bound.
// - prefetchPage starts a page's requests on a full page load together with
//   GET /session, instead of after it; the page then takes those answers
//   instead of asking again, if it does so within prefetchTtlMs.
import { api, onApiSuccess } from "./api/client";

/** How many answers are kept at most. */
export const maxKeptAnswers = 50;
/** How long a prefetched answer waits for its page; after that the page asks again. */
export const prefetchTtlMs = 10_000;

interface Entry {
  /** The last answer, if any. */
  value?: unknown;
  has: boolean;
  /** Answered by a prefetch and not taken by a page yet (since unclaimedAt). */
  unclaimed: boolean;
  unclaimedAt: number;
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
    e = { has: false, unclaimed: false, unclaimedAt: 0, claiming: false, currentWrites: 0, currentClaimed: false, seq: 0, storedSeq: 0 };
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
  if (e.unclaimed && Date.now() - e.unclaimedAt > prefetchTtlMs) e.unclaimed = false;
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
  const asked = writes;
  const seq = ++e.seq;
  const p = api<T>("GET", path).then(
    (v) => {
      done();
      // Not kept when a change succeeded meanwhile: it may be outdated.
      if (gen === generation && seq > e.storedSeq && asked === writes) {
        e.storedSeq = seq;
        e.value = v;
        e.has = true;
        e.unclaimed = prefetch && !joined;
        e.unclaimedAt = Date.now();
        keep(path, e);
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

/** Marks `path` as the most recently used answer and forgets the oldest beyond maxKeptAnswers. */
function keep(path: string, e: Entry): void {
  entries.delete(path);
  entries.set(path, e);
  let kept = 0;
  for (const x of entries.values()) if (x.has) kept++;
  for (const [p, x] of entries) {
    if (kept <= maxKeptAnswers) break;
    if (!x.has) continue;
    kept--;
    x.has = false;
    x.unclaimed = false;
    x.value = undefined;
    if (!x.current) entries.delete(p);
  }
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
