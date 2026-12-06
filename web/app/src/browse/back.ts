// The back button of the title page: one step back when the previous history
// entry is a page of this app, else the list the title belongs to.

let inAppNavigations = 0;

/** A new router instance starts a fresh history as far as the app can tell. */
export function resetNavigationCount(): void {
  inAppNavigations = 0;
}

/** Called on every in-app location change after the first. */
export function noteNavigation(): void {
  inAppNavigations++;
}

/** Whether the previous history entry is inside the app. */
export function canGoBack(): boolean {
  return inAppNavigations > 0;
}

/** Where "Back" goes when there is no previous page in the app. */
export function backFallback(kind: string): string {
  if (kind === "movie") return "/movies";
  if (kind === "series") return "/series";
  return "/";
}
