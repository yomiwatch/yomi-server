// The requests each page makes on a full page load: every GET once, the
// page's lists asked for together with GET /session (not after it), a list
// shown without waiting for GET /status, and a page visited again showing
// its list at once while it is refreshed.
import { cleanup, fireEvent, render, screen, waitFor } from "@solidjs/testing-library";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { Status } from "../api/types";
import { resetAuth } from "../auth";

const status: Status = {
  ok: true,
  problems: [],
  version: "1.2.3",
  counts: { movies: 0, series: 0, episodes: 0 },
  watching: [],
  hardware: { kind: "cpu", h264: true, hevc: false, speed4K: 0, mode: "auto" },
  connect: null,
  scans: [],
  enrichment: { running: false, done: 0, total: 0 },
};

const answers: Record<string, unknown> = {
  "GET /session": {
    setUp: true,
    onboardingDone: true,
    user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false },
  },
  "GET /settings": { serverName: "Home server", customUrl: "", addressMode: "connect", ratingCountry: "NL", onboardingDone: true },
  "GET /status": status,
  "GET /libraries": [],
  "GET /unmatched": [],
  "GET /items?unrated=true&offset=0&limit=50": { items: [], total: 0 },
  "GET /events?limit=20": [],
  "GET /rating-systems": [],
  "GET /households": [{ id: 1, name: "Home", profileCount: 0, deviceCount: 1 }],
  "GET /profiles": [],
  "GET /devices": [
    { id: 7, name: "Living room", householdId: 1, createdAt: "2026-01-02T10:00:00Z", lastSeen: "2026-01-02T10:00:00Z", capabilities: null, activeFailures: 0, lastFailedAt: null },
  ],
  "GET /users": { users: [] },
  "GET /invitations": { invitations: [] },
  "GET /subtitles/providers": [],
  "GET /subtitles/status": { enabled: false, downloadedToday: 0, remaining: null, nextRun: 0, running: false },
};

let calls: string[];
// Requests to these paths answer only once released.
let gates: Record<string, Promise<void> | undefined>;

beforeEach(() => {
  calls = [];
  gates = {};
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const key = `${init.method ?? "GET"} ${url.replace("/admin/api/v1", "")}`;
    calls.push(key);
    if (gates[key]) await gates[key];
    const data = answers[key];
    return new Response(JSON.stringify(data ?? { error: "not found", code: "not_found" }), {
      status: data === undefined ? 404 : 200,
      headers: { "Content-Type": "application/json" },
    });
  });
});

afterEach(() => {
  cleanup();
  resetAuth();
  vi.unstubAllGlobals();
  localStorage.clear();
});

function start(path: string) {
  window.history.replaceState(null, "", `/admin${path}`);
  render(() => <App />);
}

/** Waits until no new request was made for a while, then returns them sorted. */
async function settled(): Promise<string[]> {
  let seen = -1;
  while (seen !== calls.length) {
    seen = calls.length;
    await new Promise((r) => setTimeout(r, 150));
  }
  return [...calls].sort();
}

const base = ["GET /session", "GET /settings", "GET /status"];

const pages: [string, string, string[]][] = [
  ["Overview", "/", ["GET /events?limit=20", "GET /libraries"]],
  ["Libraries", "/libraries", ["GET /items?unrated=true&offset=0&limit=50", "GET /libraries", "GET /rating-systems", "GET /unmatched"]],
  ["Profiles", "/profiles", ["GET /households", "GET /profiles", "GET /rating-systems"]],
  ["Devices", "/devices", ["GET /devices", "GET /households", "GET /profiles"]],
  ["Settings: General", "/settings/general", ["GET /internet", "GET /rating-systems"]],
  ["Settings: Metadata", "/settings/metadata", []],
  ["Settings: Subtitles", "/settings/subtitles", ["GET /subtitles/providers", "GET /subtitles/status"]],
  ["Settings: Transcoding", "/settings/transcoding", []],
  ["Settings: Network", "/settings/network", ["GET /internet"]],
  ["Users", "/users", ["GET /households", "GET /invitations", "GET /libraries", "GET /profiles", "GET /users"]],
];

describe("requests per page load", () => {
  for (const [name, path, own] of pages) {
    it(`${name}: every GET once`, async () => {
      start(path);
      await screen.findByRole("heading", { level: 1 });
      expect(await settled()).toEqual([...base, ...own].sort());
    });
  }

  for (const [name, path, own] of [
    ["first start, libraries", "/setup/library", ["GET /libraries", "GET /status"]],
    ["first start, address", "/setup/address", ["GET /internet", "GET /settings"]],
  ] as [string, string, string[]][]) {
    it(`${name}: every GET once`, async () => {
      const done = answers["GET /session"];
      answers["GET /session"] = { ...(done as object), onboardingDone: false };
      try {
        start(path);
        await screen.findByRole("heading", { level: 1 });
        expect(await settled()).toEqual(["GET /session", ...own].sort());
      } finally {
        answers["GET /session"] = done;
      }
    });
  }

  it("asks for the page's lists together with GET /session, not after it", async () => {
    let release!: () => void;
    gates["GET /session"] = new Promise((r) => (release = r));
    start("/devices");
    await waitFor(() => expect(calls).toContain("GET /households"));
    expect(calls).toEqual(["GET /devices", "GET /households", "GET /profiles", "GET /session"]);
    release();
    expect(await screen.findByText("Living room")).toBeTruthy();
    expect(await settled()).toEqual([...base, "GET /devices", "GET /households", "GET /profiles"].sort());
  });

  it("keeps loading, not showing sign-in, while a prefetch is refused before GET /session answers", async () => {
    let release!: () => void;
    gates["GET /session"] = new Promise((r) => (release = r));
    const session = answers["GET /session"];
    answers["GET /session"] = { setUp: false, onboardingDone: false, admin: null, mustChangePassword: false };
    const refused = vi.fn();
    const inner = globalThis.fetch;
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      if (url.endsWith("/devices") || url.endsWith("/households")) {
        refused();
        calls.push(`GET ${url.replace("/admin/api/v1", "")}`);
        return new Response(JSON.stringify({ error: "x", code: "admin_unauthorized" }), { status: 401 });
      }
      return inner(url, init);
    });
    try {
      start("/devices");
      await waitFor(() => expect(refused).toHaveBeenCalledTimes(2));
      await new Promise((r) => setTimeout(r, 50));
      expect(window.location.pathname).toBe("/admin/devices");
      expect(screen.queryByRole("heading", { name: "Sign in" })).toBeNull();
      release();
      await waitFor(() => expect(window.location.pathname).toBe("/admin/setup"));
    } finally {
      answers["GET /session"] = session;
    }
  });

  it("shows a list without waiting for GET /status", async () => {
    gates["GET /status"] = new Promise(() => {});
    start("/devices");
    expect(await screen.findByText("Living room")).toBeTruthy();
  });

  it("shows the households' devices list without waiting for GET /households", async () => {
    gates["GET /households"] = new Promise(() => {});
    start("/devices");
    expect(await screen.findByText("Living room")).toBeTruthy();
  });

  it("shows a page visited again at once, refreshing it in the background", async () => {
    start("/devices");
    expect(await screen.findByText("Living room")).toBeTruthy();
    fireEvent.click(screen.getAllByRole("link", { name: "Profiles" })[0]);
    await screen.findByRole("heading", { level: 1, name: "Profiles" });
    await settled();
    calls = [];
    gates["GET /devices"] = new Promise(() => {});
    fireEvent.click(screen.getAllByRole("link", { name: "Devices" })[0]);
    await screen.findByRole("heading", { level: 1, name: "Devices" });
    // From the kept list: no spinner while GET /devices is on its way.
    expect(screen.getByText("Living room")).toBeTruthy();
    expect(calls).toContain("GET /devices");
  });
});

describe("settings known this session", () => {
  it("show at once on Settings, refreshed in the background", async () => {
    start("/devices");
    expect(await screen.findByText("Home server")).toBeTruthy();
    await settled();
    calls = [];
    gates["GET /settings"] = new Promise(() => {});
    fireEvent.click(screen.getAllByRole("link", { name: "Settings" })[0]);
    await screen.findByRole("heading", { level: 1, name: "General" });
    expect((screen.getByLabelText("Server name") as HTMLInputElement).value).toBe("Home server");
    expect(calls).toContain("GET /settings");
  });
});
