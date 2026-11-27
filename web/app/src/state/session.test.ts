import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "@core/api/errors";
import type { TokenSource, TvApi } from "@core/api/tv";
import type { Capabilities, Profile, ServerInfo } from "@core/api/types";
import type { KeyValueStore } from "@core/storage";
import type { Me } from "../api/types";
import type { WebApi } from "../api/web";
import { createWebSession, type SessionDeps } from "./session";

const anna: Profile = { id: 1, name: "Anna", color: "#f00", hasPin: false };
const bob: Profile = { id: 2, name: "Bob", color: "#0f0", hasPin: true };
const caps: Capabilities = { video: ["h264"], audio: ["aac"], hdr10: false, hlg: false, dolbyVision: false, maxWidth: 1920 };

function meFor(userId: number, profile: Profile | null = null): Me {
  return {
    user: { id: userId, username: "u", householdId: 1, profileId: profile?.id ?? null, canManage: false, isAdmin: false, mustChangePassword: false },
    household: { id: 1, name: "Home" },
    profile,
  };
}

function memoryStore(): KeyValueStore & { data: Map<string, string> } {
  const data = new Map<string, string>();
  return {
    data,
    get: (k) => data.get(k) ?? null,
    set: (k, v) => void data.set(k, v),
    remove: (k) => void data.delete(k),
  };
}

interface Setup {
  me?: () => Promise<Me>;
  server?: () => Promise<ServerInfo>;
  profiles?: Profile[];
  select?: (id: number, pin?: string) => Promise<{ sessionToken: string }>;
  stored?: unknown;
  navigate?: boolean;
  pending?: boolean;
}

function setup(o: Setup = {}) {
  const tabStore = memoryStore();
  if (o.stored !== undefined) tabStore.set("profileSession", JSON.stringify(o.stored));
  const web = {
    me: vi.fn(o.me ?? (async () => meFor(8))),
    login: vi.fn(async () => ({ user: meFor(8).user })),
    logout: vi.fn(async () => undefined),
    serverName: vi.fn(async () => ({ name: "Home", rememberUrl: "https://connect.yomi.watch/remember" })),
  };
  // Every TV call records the profile token it would have sent.
  const sentTokens: (string | null)[] = [];
  let tokens: TokenSource | undefined;
  const record = () => sentTokens.push(tokens!.session());
  const tv = {
    server: vi.fn(o.server ?? (async () => ({ name: "Yomi", version: "1", profiles: o.profiles ?? [anna, bob] }))),
    selectProfile: vi.fn(o.select ?? (async (id: number) => ({ sessionToken: `ys_new${id}` }))),
    putCapabilities: vi.fn(async () => undefined),
    home: vi.fn(async () => {
      record();
      return { continueWatching: [], recentlyAdded: [] };
    }),
  };
  const makeTv = vi.fn((base: string, t: TokenSource) => {
    expect(base).toBe("");
    tokens = t;
    return tv as unknown as TvApi;
  });
  if (o.pending) tabStore.set("freshLoginPending", "1");
  const navigate = vi.fn();
  const deps: SessionDeps = {
    ...(o.navigate ? { navigate } : {}),
    web: web as unknown as WebApi,
    makeTv: makeTv as unknown as SessionDeps["makeTv"],
    tabStore,
    detectCaps: async () => caps,
  };
  const s = createWebSession(deps);
  return { s, web, tv, tabStore, navigate, sentTokens, tokens: () => tokens! };
}

const unauthorizedUser = () => new ApiError(401, "user_unauthorized");
const unauthorized = () => new ApiError(401, "unauthorized");

describe("createWebSession", () => {
  it("starts signed out when me answers user_unauthorized", async () => {
    const { s, tv } = setup({ me: async () => Promise.reject(unauthorizedUser()) });
    await s.start();
    expect(s.status()).toBe("signedOut");
    expect(s.me()).toBeNull();
    expect(tv.server).not.toHaveBeenCalled();
  });

  it("selects the only profile without PIN", async () => {
    const { s, tv, tokens } = setup({ profiles: [anna] });
    await s.start();
    expect(tv.selectProfile).toHaveBeenCalledWith(1);
    expect(s.status()).toBe("ready");
    expect(s.profile()?.id).toBe(1);
    expect(tokens().session()).toBe("ys_new1");
    expect(tokens().device()).toBeNull();
  });

  it("asks the PIN for the only profile with PIN", async () => {
    const { s, tv } = setup({ profiles: [bob] });
    await s.start();
    expect(s.status()).toBe("pin");
    expect(s.pinFor()?.id).toBe(2);
    expect(tv.selectProfile).not.toHaveBeenCalled();
  });

  it("asks the PIN for the only profile with PIN also for a profile-only user", async () => {
    const { s, tv } = setup({ me: async () => meFor(8, bob), profiles: [bob] });
    await s.start();
    expect(s.status()).toBe("pin");
    expect(s.pinFor()?.id).toBe(2);
    expect(tv.selectProfile).not.toHaveBeenCalled();
  });

  it("chooses among several profiles", async () => {
    const { s } = setup();
    await s.start();
    expect(s.status()).toBe("chooseProfile");
    expect(s.server()?.profiles).toHaveLength(2);
  });

  it("reuses the stored session of the same user", async () => {
    const { s, tv, tokens } = setup({ stored: { userId: 8, profile: bob, token: "ys_old" } });
    await s.start();
    expect(tv.selectProfile).not.toHaveBeenCalled();
    expect(s.status()).toBe("ready");
    expect(s.profile()?.id).toBe(2);
    expect(tokens().session()).toBe("ys_old");
  });

  it("discards a stored session of another user", async () => {
    const { s, tv, tabStore, sentTokens } = setup({ stored: { userId: 7, profile: anna, token: "ys_old" } });
    await s.start();
    expect(s.status()).toBe("chooseProfile");
    expect(tabStore.get("profileSession")).toBeNull();
    await s.tv.home();
    expect(sentTokens).toEqual([null]);
    expect(tv.selectProfile).not.toHaveBeenCalled();
  });

  it("discards a stored session whose profile is gone", async () => {
    const gone: Profile = { id: 9, name: "Weg", color: "#000", hasPin: false };
    const { s, tabStore } = setup({ stored: { userId: 8, profile: gone, token: "ys_old" } });
    await s.start();
    expect(s.status()).toBe("chooseProfile");
    expect(tabStore.get("profileSession")).toBeNull();
  });

  it("stores the profile token only in the tab store", async () => {
    const setItem = vi.spyOn(Storage.prototype, "setItem");
    try {
      const { s, tv, tabStore } = setup();
      await s.start();
      await s.choose(bob);
      expect(s.status()).toBe("pin");
      await s.enterPin("1234");
      expect(tv.selectProfile).toHaveBeenCalledWith(2, "1234");
      expect(s.status()).toBe("ready");
      expect(JSON.parse(tabStore.get("profileSession")!)).toEqual({ userId: 8, profile: bob, token: "ys_new2" });
      const leaked = setItem.mock.calls.filter(([, v]) => String(v).includes("ys_"));
      expect(leaked).toEqual([]);
      expect((setItem.mock.instances as unknown[]).filter((i) => i === localStorage)).toEqual([]);
    } finally {
      setItem.mockRestore();
    }
  });

  it("selects a profile without PIN directly", async () => {
    const { s, tv } = setup();
    await s.start();
    await s.choose(anna);
    expect(tv.selectProfile).toHaveBeenCalledWith(1);
    expect(s.status()).toBe("ready");
  });

  it("a wrong PIN keeps the pin status", async () => {
    const { s } = setup({
      select: async () => Promise.reject(new ApiError(403, "wrong_pin")),
    });
    await s.start();
    await s.choose(bob);
    await expect(s.enterPin("0000")).rejects.toMatchObject({ code: "wrong_pin" });
    expect(s.status()).toBe("pin");
    expect(s.pinFor()?.id).toBe(2);
  });

  it("unauthorized on a session request drops the session and re-checks me", async () => {
    const { s, web, tabStore } = setup({ stored: { userId: 8, profile: bob, token: "ys_old" } });
    await s.start();
    expect(s.status()).toBe("ready");
    expect(s.handleAuthError(unauthorized())).toBe(true);
    expect(tabStore.get("profileSession")).toBeNull();
    await vi.waitFor(() => expect(s.status()).toBe("chooseProfile"));
    expect(web.me).toHaveBeenCalledTimes(2);
    expect(s.profile()).toBeNull();
  });

  it("unauthorized on a session request signs out when me fails too", async () => {
    const { s, web } = setup({ stored: { userId: 8, profile: bob, token: "ys_old" } });
    await s.start();
    web.me.mockRejectedValueOnce(unauthorizedUser());
    expect(s.handleAuthError(unauthorized())).toBe(true);
    await vi.waitFor(() => expect(s.status()).toBe("signedOut"));
  });

  it("user_unauthorized means signed out", async () => {
    const { s, tabStore } = setup({ stored: { userId: 8, profile: bob, token: "ys_old" } });
    await s.start();
    expect(s.handleAuthError(unauthorizedUser())).toBe(true);
    expect(s.status()).toBe("signedOut");
    expect(s.me()).toBeNull();
    expect(tabStore.get("profileSession")).toBeNull();
  });

  it("unauthorized from server() means signed out", async () => {
    const { s } = setup({ server: async () => Promise.reject(unauthorized()) });
    await s.start();
    expect(s.status()).toBe("signedOut");
  });

  it("unauthorized from a later server() call means signed out", async () => {
    const { s, tv, web } = setup();
    await s.start();
    tv.server.mockRejectedValueOnce(unauthorized());
    const e = await s.tv.server().catch((x: unknown) => x);
    expect(s.handleAuthError(e)).toBe(true);
    expect(s.status()).toBe("signedOut");
    expect(web.me).toHaveBeenCalledTimes(1);
  });

  it("refreshProfiles reloads the server's profiles and keeps the status", async () => {
    const { s, tv } = setup({ profiles: [] });
    await s.start();
    expect(s.status()).toBe("chooseProfile");
    tv.server.mockResolvedValueOnce({ name: "Yomi", version: "1", profiles: [anna, bob] });
    await s.refreshProfiles();
    expect(s.server()?.profiles).toEqual([anna, bob]);
    expect(s.status()).toBe("chooseProfile");
  });

  it("refreshProfiles signs out on unauthorized and otherwise keeps the old list", async () => {
    const { s, tv } = setup();
    await s.start();
    tv.server.mockRejectedValueOnce(new ApiError(500, "internal_error"));
    await s.refreshProfiles();
    expect(s.server()?.profiles).toEqual([anna, bob]);
    expect(s.status()).toBe("chooseProfile");
    tv.server.mockRejectedValueOnce(unauthorized());
    await s.refreshProfiles();
    expect(s.status()).toBe("signedOut");
  });

  it("invalid_credentials is not a sign-out", async () => {
    const { s } = setup();
    await s.start();
    for (const code of ["invalid_credentials", "wrong_pin", "too_many_pin_attempts", "rate_limited"]) {
      expect(s.handleAuthError(new ApiError(400, code))).toBe(false);
    }
    expect(s.handleAuthError(new Error("boom"))).toBe(false);
    expect(s.status()).toBe("chooseProfile");
  });

  it("other start failures are an error", async () => {
    const boom = new ApiError(500, "internal_error");
    const { s } = setup({ server: async () => Promise.reject(boom) });
    await s.start();
    expect(s.status()).toBe("error");
    expect(s.error()).toBe(boom);
  });

  it("reports capabilities after server()", async () => {
    const { s, tv } = setup();
    await s.start();
    await vi.waitFor(() => expect(tv.putCapabilities).toHaveBeenCalledWith(caps));
  });

  it("signIn logs in, starts and marks a fresh login", async () => {
    const { s, web } = setup({ me: async () => Promise.reject(unauthorizedUser()) });
    await s.start();
    expect(s.freshLogin()).toBe(false);
    web.me.mockResolvedValue(meFor(8));
    await s.signIn("u", "p", true);
    expect(web.login).toHaveBeenCalledWith("u", "p", true);
    expect(s.status()).toBe("chooseProfile");
    expect(s.freshLogin()).toBe(true);
  });

  it("signIn rejects with the server's error and stays signed out", async () => {
    const { s, web } = setup({ me: async () => Promise.reject(unauthorizedUser()) });
    await s.start();
    web.login.mockRejectedValueOnce(new ApiError(401, "invalid_credentials"));
    await expect(s.signIn("u", "x", false)).rejects.toMatchObject({ code: "invalid_credentials" });
    expect(s.status()).toBe("signedOut");
    expect(s.freshLogin()).toBe(false);
  });

  it("afterAccountCreated starts and marks a fresh login", async () => {
    const { s } = setup();
    await s.afterAccountCreated();
    expect(s.status()).toBe("chooseProfile");
    expect(s.freshLogin()).toBe(true);
  });

  it("consumeFreshLogin returns the mark once and clears it", async () => {
    const { s } = setup();
    await s.afterAccountCreated();
    expect(s.consumeFreshLogin()).toBe(true);
    expect(s.freshLogin()).toBe(false);
    expect(s.consumeFreshLogin()).toBe(false);
  });

  it("switchProfile drops the profile session", async () => {
    const { s, tabStore, sentTokens } = setup({ stored: { userId: 8, profile: bob, token: "ys_old" } });
    await s.start();
    s.switchProfile();
    expect(s.status()).toBe("chooseProfile");
    expect(s.profile()).toBeNull();
    expect(tabStore.get("profileSession")).toBeNull();
    await s.tv.home();
    expect(sentTokens).toEqual([null]);
  });

  it("signOut posts logout and clears the tab store", async () => {
    const { s, web, tabStore } = setup({ stored: { userId: 8, profile: bob, token: "ys_old" } });
    await s.start();
    tabStore.set("afterLogin", "/movies");
    await s.signOut();
    expect(web.logout).toHaveBeenCalledTimes(1);
    expect(tabStore.data.size).toBe(0);
    expect(s.status()).toBe("signedOut");
    expect(s.me()).toBeNull();
    expect(s.profile()).toBeNull();
  });
});

describe("remembering the server at Yomi Connect", () => {
  // Connect only takes https origins; jsdom's is http.
  beforeEach(() => {
    vi.stubGlobal("location", { origin: "https://abc.s.yomi.watch:8098" });
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("passes through Connect once after signing in", async () => {
    const { s, navigate, tabStore } = setup({ navigate: true, profiles: [anna] });
    await s.signIn("a", "b", false);
    expect(navigate).toHaveBeenCalledTimes(1);
    expect(navigate).toHaveBeenCalledWith(
      `https://connect.yomi.watch/remember?server=${encodeURIComponent(location.origin)}&back=${encodeURIComponent(location.origin + "/web/")}#name=Home`,
    );
    expect(tabStore.get("freshLoginPending")).toBe("1");
  });

  it("keeps the fresh login across the round trip", async () => {
    const { s, tabStore } = setup({ pending: true, profiles: [anna] });
    await s.start();
    expect(s.consumeFreshLogin()).toBe(true);
    expect(tabStore.get("freshLoginPending")).toBeNull();
  });

  it("returns to /pair after the pass", async () => {
    const { s, navigate, tabStore } = setup({ navigate: true, profiles: [anna] });
    tabStore.set("afterLogin", "/pair?code=K7MQ2F");
    await s.signIn("a", "b", false);
    expect(navigate.mock.calls[0][0]).toContain("%2Fweb%2Fpair%3Fcode%3DK7MQ2F#");
  });

  it("returns to / when the remembered page needs a profile", async () => {
    const { s, navigate, tabStore } = setup({ navigate: true, profiles: [anna] });
    tabStore.set("afterLogin", "/title/3");
    await s.afterAccountCreated();
    expect(navigate.mock.calls[0][0]).toContain(`back=${encodeURIComponent(location.origin + "/web/")}#`);
  });

  it("does not pass through on a reload", async () => {
    const { s, navigate } = setup({ navigate: true, profiles: [anna] });
    await s.start();
    expect(navigate).not.toHaveBeenCalled();
  });

  it("skips the pass when not registered at Connect", async () => {
    const { s, navigate, web, tabStore } = setup({ navigate: true, profiles: [anna] });
    web.serverName.mockResolvedValue({ name: "Home", rememberUrl: "" });
    await s.signIn("a", "b", false);
    expect(navigate).not.toHaveBeenCalled();
    expect(tabStore.get("freshLoginPending")).toBeNull();
  });
});
