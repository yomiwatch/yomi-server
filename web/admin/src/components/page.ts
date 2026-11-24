// What every screen does when it appears: set the document title to
// "<page> – Yomi" and, after a client-side page change (not on the first
// page of a load), move focus to the page's main heading so screen reader
// and keyboard users start at the new content. Layout and AuthFrame call it.
import { createEffect, onMount } from "solid-js";

// Whether a page has been shown since the app loaded.
let shownBefore = false;

/** "<page> – Yomi". The product name is not translated. */
export function documentTitle(page: string): string {
  return page ? `${page} – Yomi` : "Yomi";
}

/**
 * Keeps document.title on `title` and, on mount after an earlier page,
 * focuses the element `heading` returns (made focusable with tabindex=-1).
 * Call inside a component.
 */
export function usePage(title: () => string, heading: () => HTMLElement | null | undefined): void {
  createEffect(() => {
    document.title = documentTitle(title());
  });
  onMount(() => {
    const first = !shownBefore;
    shownBefore = true;
    if (first) return;
    const h = heading();
    if (!h) return;
    if (!h.hasAttribute("tabindex")) h.setAttribute("tabindex", "-1");
    h.focus();
  });
}

/** Forgets that a page was shown (tests start a fresh load). */
export function resetPageFocus(): void {
  shownBefore = false;
}
