// The `?next=` of the sign-in and new-password pages: where to go afterwards.
// Only same-origin paths of this server's two apps are followed.
import { BASE } from "../appPath";

/** Indirection so tests can observe a full-page navigation (jsdom's location.assign cannot be spied on). */
export const nav = {
  assign: (url: string): void => location.assign(url),
};

const PREFIXES = ["/admin/", "/web/"];

/**
 * The path in `raw` when it is a safe place to continue to, else null: it starts
 * with /admin/ or /web/, has no `//`, backslash, control character or encoded
 * slash/backslash, and stays under that prefix once normalised (no `..` climbing).
 */
export function safeNext(raw: string | null): string | null {
  if (!raw) return null;
  const prefix = PREFIXES.find((p) => raw.startsWith(p));
  if (!prefix) return null;
  // eslint-disable-next-line no-control-regex
  if (raw.includes("//") || raw.includes("\\") || /[\u0000-\u001f\u007f]/.test(raw) || /%(2f|5c)/i.test(raw)) return null;
  let url: URL;
  try {
    url = new URL(raw, location.origin);
  } catch {
    return null;
  }
  if (url.origin !== location.origin || !url.pathname.startsWith(prefix)) return null;
  return url.pathname + url.search + url.hash;
}

/** The safe `next` of a path with a query ("/login?next=/admin/"), or null. */
export function nextOf(path: string): string | null {
  const q = path.indexOf("?");
  if (q < 0) return null;
  return safeNext(new URLSearchParams(path.slice(q).split("#")[0]).get("next"));
}

/**
 * The router destination for a safe next: a /web/ path with the base taken off,
 * an /admin/ path as it is (the caller opens it with a full page load).
 */
export function nextDestination(next: string): string {
  if (next.startsWith(BASE + "/")) return next.slice(BASE.length);
  return next;
}
