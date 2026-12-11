// The web app's pages the admin screen leaves for: signing in, choosing a new
// password, the account (password, sessions) and signing out all live there
// (one account, one sign-in page). These are full page loads, not routes.

/** Indirection so tests can observe a full-page navigation (jsdom's location.assign cannot be spied on). */
export const nav = {
  assign: (url: string): void => location.assign(url),
  /** The host (and port) this page was loaded from. */
  host: (): string => location.host,
};

/** The web app's home. */
export const webHome = "/web/";
/** The web app's account page (password, where you are signed in, sign-out). */
export const webAccount = "/web/account";
/** The web app's sign-in page, without a return path. */
export const webSignIn = "/web/login";

/** The web app's sign-in page that returns to `next` (a path starting with /admin/). */
export function signInURL(next: string): string {
  return `${webSignIn}?next=${encodeURIComponent(next)}`;
}

/** The web app's forced password change that returns to `next`. */
export function newPasswordURL(next: string): string {
  return `/web/new-password?next=${encodeURIComponent(next)}`;
}

/**
 * The page shown now as a return path for the web app: /admin/… with its
 * query ("/admin" alone becomes "/admin/", the web app only follows paths
 * under /admin/).
 */
export function currentAdminPath(): string {
  let p = location.pathname;
  if (p === "/admin" || !p.startsWith("/admin/")) p = "/admin/";
  return p + location.search;
}

/**
 * POST /api/v1/web/logout (the one session of the web app and the admin
 * screen), then the web app's sign-in page, also when the call fails: the
 * user wants out.
 */
export async function webSignOut(): Promise<void> {
  try {
    await fetch("/api/v1/web/logout", {
      method: "POST",
      headers: { Accept: "application/json", "Content-Type": "application/json" },
      credentials: "same-origin",
    });
  } catch {
    // Leaving anyway; an expired session is already gone.
  }
  nav.assign(webSignIn);
}
