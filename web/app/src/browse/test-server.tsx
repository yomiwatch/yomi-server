// Test helper: mounts the app signed in with a chosen profile (token ys_1) and
// answers the browse routes from `handler`. Used by shell.test and browse.test.
import { render } from "@solidjs/testing-library";
import { vi } from "vitest";
import { createTvApi } from "@yomiwatch/sdk/api/tv";
import type { Item, Profile } from "@yomiwatch/sdk/api/types";
import { createStorage } from "@yomiwatch/sdk/storage";
import App from "../App";
import { createWebApi } from "../api/web";
import { createWebSession } from "../state/session";
import { askPassword } from "../ui/PasswordPrompt";

export const anna: Profile = { id: 1, name: "Anna", color: "green", hasPin: false };
export const bob: Profile = { id: 2, name: "Bob", color: "blue", hasPin: false };

export interface Call {
  path: string;
  method: string;
  /** The parsed JSON request body, if any. */
  body?: unknown;
  authorization: string | null;
  signal: AbortSignal | null | undefined;
}

export type Handler = (call: Call) => unknown | Promise<unknown>;

export function json(status: number, body: unknown): Response {
  return new Response(body === null ? null : JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

export function item(id: number, over: Partial<Item> = {}): Item {
  return {
    id,
    kind: "movie",
    title: `Title ${id}`,
    addedAt: 0,
    images: { poster: `/img/${id}/poster`, backdrop: `/img/${id}/backdrop`, logo: "", still: "" },
    favorite: false,
    ...over,
  };
}

/** `handler` returns a Response, or any value (sent as 200 JSON); undefined answers 404. */
export interface MountOpts {
  profiles?: Profile[];
  canManage?: boolean;
  stored?: Profile;
  /** The user's own profile (a profile-only user); default none. */
  ownProfile?: Profile;
  householdName?: string;
  /** Starts signed out; POST /web/login with password "secret12" signs in. */
  signedOut?: boolean;
  /** Server administrator. */
  isAdmin?: boolean;
  /** Starts with a temporary password: only me, PUT me/password and logout work until it is changed. */
  mustChangePassword?: boolean;
}

export function mountApp(path: string, handler: Handler, opts: MountOpts = {}) {
  sessionStorage.clear();
  // A profile chosen earlier in this tab: the session starts ready.
  if (opts.stored)
    sessionStorage.setItem("yomi.profileSession", JSON.stringify({ userId: 8, profile: opts.stored, token: `ys_${opts.stored.id}` }));
  // A fresh first entry (index 0): an earlier test's in-app navigation must not make Back think there is a page before it.
  window.history.replaceState({ yomiIdx: 0 }, "", "/web" + path);
  const profiles = opts.profiles ?? [anna];
  const calls: Call[] = [];
  let signedIn = !opts.signedOut;
  let mustChange = opts.mustChangePassword ?? false;
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", async (input: string, init?: RequestInit) => {
    const url = String(input);
    const headers = new Headers(init?.headers);
    const call: Call = {
      path: url,
      method: init?.method ?? "GET",
      body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined,
      authorization: headers.get("Authorization"),
      signal: init?.signal,
    };
    calls.push(call);
    if (url === "/api/v1/web/login" && opts.signedOut) {
      if ((call.body as { password?: string })?.password !== "secret12") return json(401, { code: "invalid_credentials" });
      signedIn = true;
      return json(200, { user: { id: 8, username: "family", householdId: 1, profileId: null, canManage: false, isAdmin: opts.isAdmin ?? false, mustChangePassword: false } });
    }
    if (url === "/api/v1/web/server" && opts.signedOut) return json(200, { name: "Home server" });
    if (url === "/api/v1/web/me") {
      if (!signedIn) return json(401, { code: "unauthorized" });
      return json(200, {
        user: { id: 8, username: "family", householdId: 1, profileId: opts.ownProfile?.id ?? null, canManage: opts.canManage ?? false, isAdmin: opts.isAdmin ?? false, mustChangePassword: mustChange },
        household: { id: 1, name: opts.householdName ?? "Jansen" },
        profile: opts.ownProfile ?? null,
      });
    }
    if (mustChange && url === "/api/v1/web/me/password" && call.method === "PUT") {
      mustChange = false;
      return json(204, null);
    }
    if (mustChange && url !== "/api/v1/web/logout") return json(403, { code: "password_change_required" });
    if (url === "/api/v1/server") return json(200, { name: "Home server", version: "1", profiles });
    if (url === "/api/v1/capabilities") return json(204, null);
    const select = /^\/api\/v1\/profiles\/(\d+)\/select$/.exec(url);
    if (select) return json(200, { sessionToken: `ys_${select[1]}` });
    const out = await handler(call);
    if (out instanceof Response) return out;
    return out === undefined ? json(404, { code: "not_found" }) : json(200, out);
  });
  const session = createWebSession({
    web: createWebApi({ askPassword }),
    makeTv: createTvApi,
    tabStore: createStorage(() => sessionStorage),
    detectCaps: async () => ({ video: ["h264"], audio: ["aac"], hdr10: false, hlg: false, dolbyVision: false, maxWidth: 1920 }),
  });
  void session.start();
  render(() => <App session={session} />);
  return calls;
}
