// Focus helpers shared by Dialog and the phone menu in Layout.

const focusableSelector = [
  "a[href]",
  "button:not([disabled])",
  "input:not([disabled]):not([type=hidden])",
  "select:not([disabled])",
  "textarea:not([disabled])",
  "[tabindex]:not([tabindex='-1'])",
].join(",");

/** The keyboard-focusable elements inside root (tabindex=-1 left out), in DOM order. */
export function focusables(root: Element): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>(focusableSelector)].filter((el) => el.tabIndex >= 0);
}

/**
 * Keeps Tab / Shift+Tab cycling through `list`. Call from a keydown handler;
 * it prevents the default only when it moves focus itself. Returns whether
 * the event was handled.
 */
export function trapTab(e: KeyboardEvent, list: HTMLElement[]): boolean {
  if (e.key !== "Tab") return false;
  if (list.length === 0) {
    e.preventDefault();
    return true;
  }
  const first = list[0];
  const last = list[list.length - 1];
  const active = document.activeElement as HTMLElement | null;
  const inside = active !== null && list.some((el) => el === active || el.contains(active));
  if (e.shiftKey && (active === first || !inside)) {
    e.preventDefault();
    last.focus();
  } else if (!e.shiftKey && (active === last || !inside)) {
    e.preventDefault();
    first.focus();
  }
  return true;
}
