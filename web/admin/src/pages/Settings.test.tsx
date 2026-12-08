import { cleanup, fireEvent, render, screen, waitFor } from "@solidjs/testing-library";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { Settings, Status } from "../api/types";
import { setLang } from "../i18n";
import { forgetServerInfo } from "../auth";

type Reply = [number, unknown?];

let routes: Record<string, (body: unknown) => Reply | Promise<Reply>>;
let calls: string[];
let bodies: Record<string, unknown>;
let settings: Settings;

const baseSettings: Settings = {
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

const status: Status = {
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

/** What the server does with a PUT /settings body (roughly). */
function applyChanges(b: Record<string, unknown>): Settings {
  const { tmdbKey, maxTranscodes, uploadMbps, ...rest } = b;
  settings = { ...settings, ...(rest as Partial<Settings>) };
  if (typeof tmdbKey === "string") {
    settings.hasOwnTmdbKey = tmdbKey !== "";
    settings.tmdbKeySource = tmdbKey !== "" ? "own" : "builtin";
  }
  if (maxTranscodes === null) settings = { ...settings, maxTranscodes: 2, maxTranscodesSource: "default" };
  else if (typeof maxTranscodes === "number") settings = { ...settings, maxTranscodes, maxTranscodesSource: "setting" };
  if (uploadMbps === null) settings = { ...settings, uploadMbps: 0 };
  else if (typeof uploadMbps === "number") settings = { ...settings, uploadMbps };
  return settings;
}

beforeEach(() => {
  calls = [];
  bodies = {};
  settings = { ...baseSettings };
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }],
    "GET /settings": () => [200, settings],
    "GET /status": () => [200, status],
    "PUT /settings": (b) => [200, applyChanges(b as Record<string, unknown>)],
  };
  // The router scrolls after navigating; jsdom does not implement it.
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const path = url.replace("/admin/api/v1", "");
    const method = init.method ?? "GET";
    const key = `${method} ${path}`;
    calls.push(key);
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    if (body !== undefined) bodies[key] = body;
    const handler = routes[key];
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

function start() {
  window.history.replaceState(null, "", "/admin/settings/subtitles");
  render(() => <App />);
}

async function loaded(): Promise<HTMLInputElement> {
  return (await screen.findByLabelText("OpenSubtitles API key")) as HTMLInputElement;
}

describe("Settings: subtitles", () => {
  const subs = { openSubtitlesKeySet: false, openSubtitlesUser: "", openSubtitlesPasswordSet: false, subtitleLanguages: [] as string[], subtitleTimes: ["03:00", "15:00"] };

  function withSubs(extra: Partial<Settings> = {}) {
    settings = { ...baseSettings, ...subs, ...extra };
    routes["PUT /settings"] = (b) => {
      const { openSubtitlesKey, openSubtitlesPassword, ...rest } = b as Record<string, unknown>;
      settings = { ...settings, ...(rest as Partial<Settings>) };
      if (typeof openSubtitlesKey === "string") settings.openSubtitlesKeySet = openSubtitlesKey !== "";
      if (typeof openSubtitlesPassword === "string") settings.openSubtitlesPasswordSet = openSubtitlesPassword !== "";
      return [200, settings];
    };
  }

  it("shows secrets as set or not set, never their value", async () => {
    withSubs({ openSubtitlesKeySet: true, openSubtitlesUser: "me", openSubtitlesPasswordSet: true, subtitleLanguages: ["nl"] });
    start();
    await loaded();
    const key = screen.getByLabelText("OpenSubtitles API key") as HTMLInputElement;
    expect(key.value).toBe("");
    expect(key.type).toBe("password");
    expect(screen.getAllByText("A key is saved. Leave empty to keep it.").length).toBeGreaterThan(0);
    expect((screen.getByLabelText("Username") as HTMLInputElement).value).toBe("me");
    expect(screen.getByText("Dutch")).toBeTruthy();
    expect(screen.getByText("03:00")).toBeTruthy();
    expect(screen.getByText("15:00")).toBeTruthy();
  });

  it("saves only the changed subtitle fields", async () => {
    withSubs();
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("OpenSubtitles API key"), { target: { value: " k3y " } });
    fireEvent.input(screen.getByLabelText("Username"), { target: { value: "me" } });
    fireEvent.input(screen.getByLabelText("Password"), { target: { value: "pw" } });
    fireEvent.change(screen.getByLabelText("Add a language"), { target: { value: "en" } });
    fireEvent.input(screen.getByLabelText("Add a time"), { target: { value: "22:30" } });
    fireEvent.click(screen.getByRole("button", { name: "Add time" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove 03:00" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(bodies["PUT /settings"]).toEqual({
        openSubtitlesKey: "k3y",
        openSubtitlesUser: "me",
        openSubtitlesPassword: "pw",
        subtitleLanguages: ["en"],
        subtitleTimes: ["15:00", "22:30"],
      }),
    );
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect((screen.getByLabelText("OpenSubtitles API key") as HTMLInputElement).value).toBe("");
  });

  it("removes a language", async () => {
    withSubs({ subtitleLanguages: ["nl", "en"] });
    start();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Remove Dutch" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ subtitleLanguages: ["en"] }));
  });

  it("shows the server's error at the key", async () => {
    withSubs();
    routes["PUT /settings"] = () => [400, { error: "bad", code: "invalid_opensubtitles_credentials" }];
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("OpenSubtitles API key"), { target: { value: "a b" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/key, user name or password isn't valid/)).toBeTruthy();
  });

  it("tests the login and shows the quota", async () => {
    withSubs({ openSubtitlesKeySet: true });
    routes["POST /subtitles/test"] = () => [200, { remaining: 17 }];
    routes["GET /subtitles/status"] = () => [200, { enabled: true, downloadedToday: 3, remaining: 17, nextRun: 0, running: false }];
    start();
    await loaded();
    expect(await screen.findByText("Downloaded today: 3 / 20")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Test" }));
    expect(await screen.findByText("Logged in. Downloads left today: 17.")).toBeTruthy();
  });

  it("shows a failed test", async () => {
    withSubs({ openSubtitlesKeySet: true });
    routes["POST /subtitles/test"] = () => [502, { error: "login refused", code: "subtitles_failed" }];
    start();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Test" }));
    expect(await screen.findByText(/OpenSubtitles refused the login/)).toBeTruthy();
  });

  it("clears the user name and removes the password", async () => {
    withSubs({ openSubtitlesUser: "me", openSubtitlesPasswordSet: true });
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("Username"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ openSubtitlesUser: "" }));
    fireEvent.click(await screen.findByRole("button", { name: "Remove password" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ openSubtitlesPassword: "" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Remove password" })).toBeNull());
  });

  it("adds a time with Enter, without saving the form", async () => {
    withSubs();
    start();
    await loaded();
    const input = screen.getByLabelText("Add a time");
    fireEvent.input(input, { target: { value: "22:30" } });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(screen.getByText("22:30")).toBeTruthy();
    expect(calls).not.toContain("PUT /settings");
    expect(screen.getByRole("group", { name: "Search at" })).toBeTruthy();
    expect(screen.getByRole("group", { name: "Languages" })).toBeTruthy();
  });

  it("loads the status once a key is saved", async () => {
    withSubs();
    routes["GET /subtitles/status"] = () => [200, { enabled: true, downloadedToday: 1, remaining: 4, nextRun: 0, running: false }];
    start();
    await loaded();
    expect(calls).not.toContain("GET /subtitles/status");
    fireEvent.input(screen.getByLabelText("OpenSubtitles API key"), { target: { value: "k" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Downloaded today: 1 / 5")).toBeTruthy();
  });

  it("does not ask for the status without a key", async () => {
    withSubs();
    start();
    await loaded();
    expect(calls).not.toContain("GET /subtitles/status");
    expect((screen.getByRole("button", { name: "Test" }) as HTMLButtonElement).disabled).toBe(true);
  });
});
