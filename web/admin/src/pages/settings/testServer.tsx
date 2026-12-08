// The fake server of the settings page tests: answers per route (srv.routes),
// the requests made (srv.calls) and their bodies (srv.bodies), and settings
// that PUT /settings changes (srv.settings). useFakeServer() installs it
// around every test of the file; open() renders the app at a settings page.
import { cleanup, render } from "@solidjs/testing-library";
import { afterEach, beforeEach, vi } from "vitest";
import App from "../../App";
import type { RatingSystem, Settings, Status } from "../../api/types";
import { forgetServerInfo } from "../../auth";
import { setLang } from "../../i18n";

export type Reply = [number, unknown?];

export const baseSettings: Settings = {
  serverName: "Home server",
  hasOwnTmdbKey: false,
  tmdbKeySource: "builtin",
  customUrl: "",
  customUrlEffective: "",
  customUrlSource: "",
  addressMode: "connect",
  ratingCountry: "NL",
  metadataLanguage: "nl-NL",
  hardwareMode: "auto",
  maxTranscodes: 2,
  maxTranscodesSource: "default",
  uploadMbps: 0,
  transcodeDir: "/transcode",
  onboardingDone: true,
};

export const status: Status = {
  ok: true,
  problems: [],
  version: "1.2.3",
  counts: { movies: 1, series: 1, episodes: 1 },
  watching: [],
  hardware: { kind: "cpu", h264: true, hevc: false, speed4K: 0.5, mode: "auto" },
  connect: {
    state: "registered",
    registered: true,
    address: "192.168.1.20:8443",
    hostname: "abc.yomi.direct",
    certificateExpiresAt: "2027-02-21T10:00:00Z",
    lastError: "",
    lastErrorDetail: null,
  },
  scans: [],
  enrichment: { running: false, done: 0, total: 0 },
};

export const ratingSystems: RatingSystem[] = [
  { country: "NL", name: "Kijkwijzer", levels: [{ label: "AL", age: 0 }, { label: "6", age: 6 }] },
  { country: "US", name: "MPA", levels: [{ label: "G", age: 0 }, { label: "PG-13", age: 13 }] },
];

export const srv = {
  routes: {} as Record<string, (body: unknown) => Reply | Promise<Reply>>,
  calls: [] as string[],
  bodies: {} as Record<string, unknown>,
  settings: baseSettings,
  signals: {} as Record<string, AbortSignal | undefined>,
};

/** What the server does with a PUT /settings body (roughly). */
function applyChanges(b: Record<string, unknown>): Settings {
  const { tmdbKey, maxTranscodes, uploadMbps, ...rest } = b;
  srv.settings = { ...srv.settings, ...(rest as Partial<Settings>) };
  if (typeof tmdbKey === "string") {
    srv.settings.hasOwnTmdbKey = tmdbKey !== "";
    srv.settings.tmdbKeySource = tmdbKey !== "" ? "own" : "builtin";
  }
  if (maxTranscodes === null) srv.settings = { ...srv.settings, maxTranscodes: 2, maxTranscodesSource: "default" };
  else if (typeof maxTranscodes === "number") srv.settings = { ...srv.settings, maxTranscodes, maxTranscodesSource: "setting" };
  if (uploadMbps === null) srv.settings = { ...srv.settings, uploadMbps: 0 };
  else if (typeof uploadMbps === "number") srv.settings = { ...srv.settings, uploadMbps };
  return srv.settings;
}

/** Installs the fake server before, and removes it after, every test of the file. */
export function useFakeServer() {
  beforeEach(() => {
    srv.calls = [];
    srv.bodies = {};
    srv.signals = {};
    srv.settings = { ...baseSettings };
    srv.routes = {
      "GET /session": () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }],
      "GET /settings": () => [200, srv.settings],
      "GET /status": () => [200, status],
      "PUT /settings": (b) => [200, applyChanges(b as Record<string, unknown>)],
      "GET /rating-systems": () => [200, ratingSystems],
    };
    // The router scrolls after navigating; jsdom does not implement it.
    vi.stubGlobal("scrollTo", () => {});
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      const path = url.replace("/admin/api/v1", "");
      const method = init.method ?? "GET";
      const key = `${method} ${path}`;
      srv.calls.push(key);
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      if (body !== undefined) srv.bodies[key] = body;
      const handler = srv.routes[key];
      srv.signals[key] = init.signal ?? undefined;
      const reply = handler ? handler(body) : ([404, { error: "not found", code: "not_found" }] as Reply);
      // Like fetch: an abort rejects the call.
      const aborted = new Promise<never>((_res, rej) =>
        init.signal?.addEventListener("abort", () => rej(new DOMException("aborted", "AbortError"))),
      );
      const [code, data] = await Promise.race([reply, aborted]);
      return new Response(code === 204 ? null : JSON.stringify(data), { status: code, headers: { "Content-Type": "application/json" } });
    });
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    forgetServerInfo();
    setLang("en");
    localStorage.clear();
  });
}

/** Renders the app at /admin/<path> (e.g. "settings/general"). */
export function open(path: string) {
  window.history.replaceState(null, "", `/admin/${path}`);
  render(() => <App />);
}
