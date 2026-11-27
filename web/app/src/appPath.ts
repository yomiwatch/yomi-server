import { useLocation } from "@solidjs/router";

/** The app lives under this path on the server (the router base, Vite's base without the slash). */
export const BASE = "/web";

/** The router location with the base taken off: "/web/account" is "/account", "/web" is "/". */
export function useAppLocation(): { readonly pathname: string; readonly search: string } {
  const location = useLocation();
  return {
    get pathname() {
      const p = location.pathname;
      const rel = p === BASE || p.startsWith(BASE + "/") ? p.slice(BASE.length) : p;
      return rel === "" ? "/" : rel;
    },
    get search() {
      return location.search;
    },
  };
}
