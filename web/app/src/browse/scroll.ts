// Remembers where each page was scrolled to, so Back (the app's button or the
// browser's) returns to the same spot: the page's height and how far each
// horizontal row was scrolled.
//
// Positions are kept per history entry (entryKey in back.ts), in memory and in
// sessionStorage, so a reload of the tab keeps them. They are written while
// scrolling and on every click or Enter, before it navigates: the router shows
// the new page before it pushes the history entry, so a push is too late. After a Back or Forward the page loads
// its data again, so the position is put back as soon as the page is tall (and
// the rows are there) enough, for at most RESTORE_MS, and not anymore once the
// user scrolls or types.
import { entryKey, trackHistory } from "./back";

export interface Position {
  /** window.scrollY */
  y: number;
  /** scrollLeft of every .row-list, in document order. */
  rows: number[];
}

const STORE = "yomi.scroll";
const LIMIT = 50;
export const RESTORE_MS = 3000;
const ROWS = ".row-list";

let saved = new Map<string, Position>();
let restoring: (() => void) | undefined;
let installed = false;

function load(): void {
  try {
    const raw = sessionStorage.getItem(STORE);
    if (raw) saved = new Map(JSON.parse(raw) as Array<[string, Position]>);
  } catch {
    saved = new Map();
  }
}

function persist(): void {
  try {
    sessionStorage.setItem(STORE, JSON.stringify([...saved].slice(-LIMIT)));
  } catch {
    // A full or blocked storage only costs the memory across reloads.
  }
}

function position(): Position {
  return {
    y: window.scrollY,
    rows: Array.from(document.querySelectorAll<HTMLElement>(ROWS), (el) => el.scrollLeft),
  };
}

/** Stores the shown page's position under the shown history entry. */
export function record(): void {
  if (restoring) return;
  const key = entryKey();
  saved.delete(key); // keeps the newest last, for the LIMIT
  saved.set(key, position());
  persist();
}

/** The remembered position of an entry. */
export function remembered(key: string): Position | undefined {
  return saved.get(key);
}

function stopRestoring(): void {
  restoring?.();
}

/**
 * Puts `target` back once the page can show it. Returns when done, the user
 * took over, or RESTORE_MS passed.
 */
export function restore(target: Position | undefined): void {
  stopRestoring();
  if (!target) {
    window.scrollTo(0, 0);
    return;
  }
  let yDone = false;
  let rowsDone = target.rows.every((x) => x === 0);
  let frame = 0;
  const started = Date.now();
  const inputs = ["wheel", "touchstart", "keydown", "pointerdown"] as const;
  const stop = () => {
    cancelAnimationFrame(frame);
    clearTimeout(timer);
    inputs.forEach((e) => window.removeEventListener(e, stop, true));
    restoring = undefined;
  };
  const step = () => {
    if (!yDone) {
      const max = document.documentElement.scrollHeight - window.innerHeight;
      if (max >= target.y) {
        window.scrollTo(0, target.y);
        yDone = true;
      } else if (max > 0) {
        window.scrollTo(0, max); // as far as it goes now; more follows when the rest loads
      }
    }
    if (!rowsDone) {
      const lists = document.querySelectorAll<HTMLElement>(ROWS);
      if (lists.length >= target.rows.length) {
        target.rows.forEach((x, i) => {
          if (x > 0) lists[i].scrollLeft = x;
        });
        rowsDone = true;
      }
    }
    if ((yDone && rowsDone) || Date.now() - started >= RESTORE_MS) stop();
    else frame = requestAnimationFrame(step);
  };
  const timer = setTimeout(stop, RESTORE_MS);
  inputs.forEach((e) => window.addEventListener(e, stop, true));
  restoring = stop;
  frame = requestAnimationFrame(step);
}

/** Starts remembering and restoring scroll positions. Safe to call more than once. */
export function trackScroll(): void {
  if (installed || typeof window === "undefined") return;
  installed = true;
  trackHistory();
  if ("scrollRestoration" in window.history) window.history.scrollRestoration = "manual";
  load();

  let pending = 0;
  // Capture: scroll does not bubble, and the rows scroll on their own.
  document.addEventListener(
    "scroll",
    () => {
      if (pending) return;
      pending = requestAnimationFrame(() => {
        pending = 0;
        record();
      });
    },
    { capture: true, passive: true },
  );
  const now = () => {
    stopRestoring();
    cancelAnimationFrame(pending);
    pending = 0;
    record();
  };
  document.addEventListener("click", now, true);
  document.addEventListener("keydown", (e) => e.key === "Enter" && record(), true);
  window.addEventListener("popstate", () => {
    cancelAnimationFrame(pending);
    pending = 0;
    restore(saved.get(entryKey()));
  });
}
