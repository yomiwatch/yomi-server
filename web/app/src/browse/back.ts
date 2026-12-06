// The back button of the title page: one step back when the previous history
// entry is a page of this app, else the list the title belongs to.
//
// Every history entry the app creates carries its position in history.state
// ("yomiIdx"): a push is the previous entry's index + 1, a replace keeps it.
// An explicit index in the given state wins. The entry the app was opened on (or a bookmark) has none, so index 0.
// Reading the current entry's index tells whether there is an in-app page
// before it, also after the browser's own Back and Forward buttons.

const KEY = "yomiIdx";

function indexOf(state: unknown): number {
  const v = state && typeof state === "object" ? (state as Record<string, unknown>)[KEY] : undefined;
  return typeof v === "number" ? v : 0;
}

let installed = false;

/** Tags the entries that pushState and replaceState create. Safe to call more than once. */
export function trackHistory(): void {
  if (installed || typeof window === "undefined") return;
  installed = true;
  const h = window.history;
  const push = h.pushState.bind(h);
  const replace = h.replaceState.bind(h);
  const tag = (state: unknown, idx: number) =>
    state === null || state === undefined || typeof state === "object" ? { [KEY]: idx, ...(state as object | null) } : state;
  h.pushState = (state, unused, url) => push(tag(state, indexOf(h.state) + 1), unused, url);
  h.replaceState = (state, unused, url) => replace(tag(state, indexOf(h.state)), unused, url);
}

/** Whether the previous history entry is inside the app. */
export function canGoBack(): boolean {
  return indexOf(window.history.state) > 0;
}

/** Where "Back" goes when there is no previous page in the app. */
export function backFallback(kind: string): string {
  if (kind === "movie") return "/movies";
  if (kind === "series") return "/series";
  return "/";
}
