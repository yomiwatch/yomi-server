import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { Event, Library, Status } from "../api/types";
import { setLang } from "../i18n";
import { forgetServerInfo } from "../auth";
import { busyIntervalMs, idleIntervalMs, refreshStatus } from "../status";
import { recentRefreshMs } from "./Overview";
import { meta } from "../test-meta";

type Reply = [number, unknown?];

let routes: Record<string, () => Reply>;
let calls: string[];

const idle: Status = {
  ok: true,
  problems: [],
  version: "1.2.3",
  counts: { movies: 412, series: 38, episodes: 1204 },
  watching: [{ deviceId: 4, deviceName: "Living room", profileName: "Anna", itemId: 7, title: "MobLand S1 E4", method: "remux", remote: false, quality: null }],
  hardware: { kind: "qsv", h264: true, hevc: true, speed4K: 2.5, mode: "auto" },
  connect: {
    registered: true,
    address: "192.168.1.20:8096",
    hostname: "abc.yomi.direct",
    certificateExpiresAt: "2027-02-21T10:00:00Z",
    lastError: "",
    lastErrorDetail: null,
  },
  scans: [],
  enrichment: { running: false, done: 0, total: 0 },
};

const scanning: Status = {
  ...idle,
  scans: [{ libraryId: 2, phase: "matching", done: 16, total: 25 }],
  enrichment: { running: true, done: 12, total: 40 },
};

const libraries: Library[] = [
  { id: 1, kind: "movies", path: "/media/films", itemCount: 412, scanning: false, progress: null, lastScanAt: null, lastScanResult: null },
  { id: 2, kind: "series", path: "/media/series", itemCount: 38, scanning: false, progress: null, lastScanAt: null, lastScanResult: null },
];

function event(id: number, kind: string, data: Record<string, unknown>, ids: Partial<Event> = {}): Event {
  return { id, at: new Date(Date.now() - 2 * 60_000).toISOString(), kind, itemId: null, libraryId: null, deviceId: null, data, ...ids };
}

const events: Event[] = [
  event(3, "items_added", { count: 2, title: "The Rings of Power" }, { libraryId: 2 }),
  event(2, "device_paired", { name: "Philips Living room" }, { deviceId: 4 }),
  event(1, "unrecognized", { path: "/media/films/film_2019_final.mkv", reason: "no_match" }, { itemId: 12, libraryId: 1 }),
];

let status: Status;

beforeEach(() => {
  calls = [];
  status = idle;
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }],
    "GET /settings": () => [200, { serverName: "Home server", customUrl: "", onboardingDone: true }],
    "GET /status": () => [200, status],
    "GET /libraries": () => [200, libraries],
    "GET /events?limit=20": () => [200, events],
  };
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const path = url.replace("/admin/api/v1", "");
    const method = init.method ?? "GET";
    calls.push(`${method} ${path}`);
    const handler = routes[`${method} ${path}`];
    const [code, data] = handler ? await handler() : [404, { error: "not found", code: "not_found" }];
    return new Response(JSON.stringify(data), { status: code, headers: { "Content-Type": "application/json" } });
  });
});

afterEach(() => {
  cleanup();
  forgetServerInfo();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  setLang("en");
  localStorage.clear();
});

function start() {
  window.history.replaceState(null, "", "/admin/");
  render(() => <App />);
}

function card(name: string) {
  return screen.getByRole("region", { name });
}

describe("Overview", () => {
  it("points to Libraries while there are none", async () => {
    routes["GET /libraries"] = () => [200, []];
    start();
    const link = (await screen.findByRole("link", { name: "Add a library" })) as HTMLAnchorElement;
    expect(link.getAttribute("href")).toBe("/admin/libraries");
    expect(screen.getByText(/No libraries yet\./)).toBeTruthy();
  });

  it("shows no library hint with a library", async () => {
    start();
    await screen.findByRole("region", { name: "Movies" });
    await waitFor(() => expect(calls).toContain("GET /libraries"));
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByRole("link", { name: "Add a library" })).toBeNull();
  });

  it("shows no library hint when /libraries fails", async () => {
    routes["GET /libraries"] = () => [500, { error: "boom", code: "internal" }];
    start();
    await screen.findByRole("region", { name: "Movies" });
    await waitFor(() => expect(calls).toContain("GET /libraries"));
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByRole("link", { name: "Add a library" })).toBeNull();
  });

  it("marks a remote viewer with its quality", async () => {
    status = { ...idle, watching: [{ ...idle.watching[0], method: "video", remote: true, quality: { height: 720, kbps: 4192 } }] };
    start();
    expect(await screen.findByText("Everything works")).toBeTruthy();
    const watching = card("Now watching");
    expect(within(watching).getByText(meta("Living room", "MobLand S1 E4", "converting video", "away from home", "720p"))).toBeTruthy();
  });

  it("shows the status pill and the four cards", async () => {
    start();
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeTruthy();
    expect(await screen.findByText("Everything works")).toBeTruthy();

    expect(within(card("Movies")).getByText("412")).toBeTruthy();
    const series = card("Series");
    expect(within(series).getByText("38")).toBeTruthy();
    expect(within(series).getByText("1,204 episodes")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Transcoding" })).toBeNull();

    const watching = card("Now watching");
    expect(within(watching).getByText("1 device")).toBeTruthy();
    expect(within(watching).getByText(meta("Living room", "MobLand S1 E4", "remuxing"))).toBeTruthy();

    const connect = card("Pairing service");
    expect(within(connect).getByText("Connected")).toBeTruthy();
    expect(within(connect).getByText("abc.yomi.direct")).toBeTruthy();
    expect(within(connect).getByText("Certificate valid until February 21, 2027")).toBeTruthy();
  });

  it("shows the first problem translated with a count of the rest", async () => {
    status = { ...idle, ok: false, problems: ["no_tmdb_key", "connect_not_registered", "transcode_dir_full"] };
    start();
    expect(await screen.findByText("No TMDB key: titles aren't recognised")).toBeTruthy();
    expect(screen.getByText("+2 more")).toBeTruthy();
    expect(screen.queryByText("Everything works")).toBeNull();
  });

  it("shows the custom URL in effect with its host when Yomi Connect is off", async () => {
    status = { ...idle, connect: null };
    routes["GET /settings"] = () => [
      200,
      { serverName: "Home server", customUrl: "", customUrlEffective: "https://yomi.example.org/", customUrlSource: "env", onboardingDone: true },
    ];
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    expect(await within(connect).findByText("Not used (own address)")).toBeTruthy();
    expect(await within(connect).findByText("yomi.example.org")).toBeTruthy();
  });

  it("ignores a stored custom URL that is not in effect yet", async () => {
    status = { ...idle, connect: null };
    routes["GET /settings"] = () => [
      200,
      { serverName: "Home server", customUrl: "https://yomi.example.org/", customUrlEffective: "", customUrlSource: "", onboardingDone: true },
    ];
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    await waitFor(() => expect(calls).toContain("GET /settings"));
    expect(await within(connect).findByText("Not used")).toBeTruthy();
    expect(within(connect).queryByText("yomi.example.org")).toBeNull();
  });

  it("does not show a missing registration as a problem while an own address is in effect", async () => {
    status = { ...idle, connect: { ...idle.connect!, registered: false, hostname: "", lastError: "register_failed" } };
    routes["GET /settings"] = () => [
      200,
      { serverName: "Home server", customUrl: "https://yomi.example.org/", customUrlEffective: "https://yomi.example.org/", customUrlSource: "setting", onboardingDone: true },
    ];
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    expect(await within(connect).findByText("Not used (own address)")).toBeTruthy();
    expect(within(connect).getByText("yomi.example.org")).toBeTruthy();
    expect(within(connect).queryByText("Connection problem")).toBeNull();
  });

  it("shows the own address and no certificate while Yomi Connect only handles pairing", async () => {
    status = { ...idle, connect: { ...idle.connect!, certificateExpiresAt: null } };
    routes["GET /settings"] = () => [
      200,
      { serverName: "Home server", customUrl: "https://yomi.example.org/", customUrlEffective: "https://yomi.example.org/", customUrlSource: "setting", onboardingDone: true },
    ];
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    expect(await within(connect).findByText("yomi.example.org")).toBeTruthy();
    expect(within(connect).queryByText("abc.yomi.direct")).toBeNull();
    expect(within(connect).queryByText(/certificate/i)).toBeNull();
  });

  it("shows Not used without Yomi Connect and without a custom URL", async () => {
    status = { ...idle, connect: null };
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    expect(await within(connect).findByText("Not used")).toBeTruthy();
  });

  it("lists recent events with relative times and the Match manually link", async () => {
    start();
    const recent = await screen.findByRole("region", { name: "Recent" });
    expect(await within(recent).findByText("2 new files added to The Rings of Power")).toBeTruthy();
    expect(within(recent).getByText("TV paired: Philips Living room")).toBeTruthy();
    expect(within(recent).getByText("No match found for film_2019_final.mkv")).toBeTruthy();
    expect(within(recent).getAllByText("2 minutes ago")).toHaveLength(3);
    const link = within(recent).getByRole("link", { name: "Match manually" });
    expect(link.getAttribute("href")).toBe("/admin/titles/12");
  });

  it("computes the relative times against the server's clock", async () => {
    // The server's clock is an hour behind: its events and its now both are.
    const serverNow = Date.now() - 3_600_000;
    status = { ...idle, now: new Date(serverNow).toISOString() };
    const at = (minutes: number) => new Date(serverNow - minutes * 60_000).toISOString();
    routes["GET /events?limit=20"] = () => [
      200,
      { now: new Date(serverNow).toISOString(), events: [{ ...events[0], at: at(2) }, { ...events[1], at: at(-10) }] },
    ];
    start();
    const recent = await screen.findByRole("region", { name: "Recent" });
    expect(await within(recent).findByText("2 minutes ago")).toBeTruthy();
    // Ahead of the server's clock: just now, never "in 10 minutes".
    expect(within(recent).getByText("now")).toBeTruthy();
    expect(within(recent).queryByText(/hour/)).toBeNull();
  });

  it("asks GET /status and GET /settings once on a full load", async () => {
    status = { ...idle, connect: null };
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    expect(await within(connect).findByText("Not used")).toBeTruthy();
    expect(await screen.findByText("Version 1.2.3")).toBeTruthy();
    expect(await screen.findByText("Home server")).toBeTruthy();
    expect(calls.filter((c) => c === "GET /status")).toHaveLength(1);
    expect(calls.filter((c) => c === "GET /settings")).toHaveLength(1);
  });

  it("shows an empty Recent list", async () => {
    routes["GET /events?limit=20"] = () => [200, []];
    start();
    const recent = await screen.findByRole("region", { name: "Recent" });
    expect(await within(recent).findByText("Nothing has happened yet.")).toBeTruthy();
  });

  it("shows Busy only while scanning, switching the poll interval (fake timers)", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    start();
    await screen.findByText("Everything works");
    expect(screen.queryByRole("region", { name: "Busy" })).toBeNull();
    const polls = () => calls.filter((c) => c === "GET /status").length;

    // The idle poll comes after 15 s and finds a scan.
    status = scanning;
    const before = polls();
    await vi.advanceTimersByTimeAsync(idleIntervalMs);
    expect(polls()).toBe(before + 1);
    const busy = await screen.findByRole("region", { name: "Busy" });
    expect(within(busy).getByText(meta("Matching with TMDB", "16 of 25"))).toBeTruthy();
    expect((busy.querySelector(".progress-bar") as HTMLElement).style.width).toBe("64%");
    expect(within(busy).getByText(/Scanning/).textContent).toBe("Scanning Series");
    // The scan's matching phase is that enrichment: no second row for it.
    expect(within(busy).queryByText("Fetching covers and descriptions from TMDB")).toBeNull();
    expect(within(busy).getAllByRole("listitem")).toHaveLength(1);

    // While busy it polls every 2 s; the scan ends and Busy goes away.
    status = idle;
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    expect(polls()).toBe(before + 2);
    await waitFor(() => expect(screen.queryByRole("region", { name: "Busy" })).toBeNull());
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    expect(polls()).toBe(before + 2);

    // The scan finishing refreshes Recent.
    expect(calls.filter((c) => c === "GET /events?limit=20").length).toBeGreaterThanOrEqual(2);
  });

  it("updates a library name in Busy when the library changes during a scan (fake timers)", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    status = scanning;
    start();
    const busy = await screen.findByRole("region", { name: "Busy" });
    await waitFor(() => expect(within(busy).getByText(/Scanning/).textContent).toBe("Scanning Series"));

    // Renamed elsewhere (now a second movie library): the next status shows it.
    routes["GET /libraries"] = () => [200, libraries.map((l) => (l.id === 2 ? { ...l, kind: "movies" } : l))];
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    await waitFor(() => expect(within(busy).getByText(/Scanning/).textContent).toBe("Scanning Movies (series)"));
  });

  it("names a library that appears in a scan without waiting for Recent (fake timers)", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    status = scanning;
    start();
    const busy = await screen.findByRole("region", { name: "Busy" });
    await waitFor(() => expect(within(busy).getByText(/Scanning/).textContent).toBe("Scanning Series"));

    // A library added elsewhere starts scanning 2 s later, well within the
    // 15 s between Recent reloads.
    const added: Library = { ...libraries[1], id: 3, kind: "movies", path: "/media/kids" };
    routes["GET /libraries"] = () => [200, [...libraries, added]];
    status = { ...scanning, scans: [...scanning.scans, { libraryId: 3, phase: "queued", done: 0, total: null }] };
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    await waitFor(() => expect(within(busy).getAllByText(/Scanning/).map((e) => e.textContent)).toContain("Scanning Movies (kids)"));
    // A queued scan shows as such, with a bar that has no total.
    const queued = within(busy)
      .getAllByText(/Scanning/)
      .find((e) => e.textContent === "Scanning Movies (kids)")!
      .closest("li")!;
    expect(within(queued).getByText("Queued")).toBeTruthy();
    expect(queued.querySelector(".progress-indeterminate")).not.toBeNull();
  });

  it("shows the enrichment of the scan loop (no scan matching) as its own Busy row", async () => {
    status = { ...idle, enrichment: { running: true, done: 12, total: 40 } };
    start();
    const busy = await screen.findByRole("region", { name: "Busy" });
    expect(within(busy).getByText("Fetching covers and descriptions from TMDB")).toBeTruthy();
    expect(within(busy).getByText("12/40")).toBeTruthy();
  });

  it("shows the re-fetch of age ratings in Busy and polls every 2 s while it runs (fake timers)", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    status = { ...idle, ratingRefetch: { running: true, done: 120, total: 400 } };
    start();
    const busy = await screen.findByRole("region", { name: "Busy" });
    const row = within(busy).getByText("Fetching age ratings again").closest("li")!;
    expect(within(row).getByText("120 of 400")).toBeTruthy();
    expect((row.querySelector(".progress-bar") as HTMLElement).style.width).toBe("30%");
    const polls = () => calls.filter((c) => c === "GET /status").length;
    const before = polls();
    // Total not known yet: an indeterminate bar.
    status = { ...idle, ratingRefetch: { running: true, done: 0, total: 0 } };
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    expect(polls()).toBe(before + 1);
    await waitFor(() => expect(within(busy).getByText("Fetching age ratings again").closest("li")!.querySelector(".progress-indeterminate")).not.toBeNull());
    const loads = () => calls.filter((c) => c === "GET /events?limit=20").length;
    const recentBefore = loads();
    // It ends: Busy goes away and Recent reloads.
    status = idle;
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    await waitFor(() => expect(screen.queryByRole("region", { name: "Busy" })).toBeNull());
    await vi.advanceTimersByTimeAsync(15_000);
    await waitFor(() => expect(loads()).toBeGreaterThan(recentBefore));
  });

  it("speaks Dutch about the re-fetch of age ratings", async () => {
    setLang("nl");
    status = { ...idle, ratingRefetch: { running: true, done: 1200, total: 4000 } };
    start();
    expect(await screen.findByText("Leeftijdskeuringen opnieuw ophalen")).toBeTruthy();
    expect(screen.getByText("1.200 van 4.000")).toBeTruthy();
  });

  it("shows the re-fetch of titles and descriptions in Busy and polls while it runs (fake timers)", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    status = { ...idle, metadataRefetch: { running: true, done: 30, total: 120 } };
    start();
    const busy = await screen.findByRole("region", { name: "Busy" });
    const row = within(busy).getByText("Fetching titles and descriptions again").closest("li")!;
    expect(within(row).getByText("30 of 120")).toBeTruthy();
    expect((row.querySelector(".progress-bar") as HTMLElement).style.width).toBe("25%");
    // Next to the re-fetch of age ratings, each with its own numbers.
    status = { ...idle, ratingRefetch: { running: true, done: 1, total: 4 }, metadataRefetch: { running: true, done: 0, total: 0 } };
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    await waitFor(() => expect(within(busy).getByText("1 of 4")).toBeTruthy());
    expect(within(busy).getByText("Fetching titles and descriptions again").closest("li")!.querySelector(".progress-indeterminate")).not.toBeNull();
    status = idle;
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    await waitFor(() => expect(screen.queryByRole("region", { name: "Busy" })).toBeNull());
  });

  it("speaks Dutch about the re-fetch of titles and descriptions", async () => {
    setLang("nl");
    status = { ...idle, metadataRefetch: { running: true, done: 1200, total: 4000 } };
    start();
    expect(await screen.findByText("Titels en beschrijvingen opnieuw ophalen")).toBeTruthy();
    expect(screen.getByText("1.200 van 4.000")).toBeTruthy();
  });

  it("shows the phase of each scan in Busy", async () => {
    status = { ...idle, scans: [{ libraryId: 2, phase: "walking", done: 1204, total: null }] };
    start();
    const busy = await screen.findByRole("region", { name: "Busy" });
    const row = async () => (await within(busy).findByText(meta("Looking for files", "1,204 found"))).closest("li")!;
    await waitFor(async () => expect((await row()).textContent).toContain("Scanning Series"));
    expect((await row()).querySelector(".progress-indeterminate")).not.toBeNull();
    status = { ...idle, scans: [{ libraryId: 2, phase: "probing", done: 300, total: 1204 }] };
    await refreshStatus();
    expect(await within(busy).findByText(meta("Reading files", "300 of 1,204"))).toBeTruthy();
    expect(busy.querySelector(".progress-indeterminate")).toBeNull();
  });

  it("puts the status pill in a live region", async () => {
    start();
    await screen.findByText("Everything works");
    const live = screen.getAllByRole("status").find((el) => el.textContent?.includes("Everything works"));
    expect(live).toBeTruthy();
  });

  it("reloads Recent every minute while the tab is visible (fake timers)", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    start();
    await screen.findByText("2 new files added to The Rings of Power");
    const loads = () => calls.filter((c) => c === "GET /events?limit=20").length;
    const before = loads();
    await vi.advanceTimersByTimeAsync(recentRefreshMs);
    await waitFor(() => expect(loads()).toBe(before + 1));

    // Hidden tab: no reloads.
    let visibility = "hidden";
    vi.spyOn(document, "visibilityState", "get").mockImplementation(() => visibility as DocumentVisibilityState);
    document.dispatchEvent(new Event("visibilitychange"));
    await vi.advanceTimersByTimeAsync(recentRefreshMs * 2);
    expect(loads()).toBe(before + 1);

    // Visible again after a while: reloads right away.
    visibility = "visible";
    document.dispatchEvent(new Event("visibilitychange"));
    await waitFor(() => expect(loads()).toBe(before + 2));
  });

  it("asks for the settings again when they failed to load for the pairing card (fake timers)", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    status = { ...idle, connect: null };
    let settingsOk = false;
    routes["GET /settings"] = () =>
      settingsOk
        ? [200, { serverName: "Home server", customUrl: "", customUrlEffective: "https://yomi.example.org/", customUrlSource: "env", onboardingDone: true }]
        : [500, { error: "boom", code: "internal_error" }];
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    expect(await within(connect).findByText("Not used")).toBeTruthy();
    await waitFor(() => expect(calls.filter((c) => c === "GET /settings").length).toBeGreaterThanOrEqual(1));
    settingsOk = true;
    await vi.advanceTimersByTimeAsync(idleIntervalMs);
    expect(await within(connect).findByText("yomi.example.org")).toBeTruthy();
  });

  it("speaks Dutch", async () => {
    setLang("nl");
    status = { ...idle, ok: false, problems: ["no_tmdb_key"] };
    start();
    expect(await screen.findByText("Geen TMDB-sleutel: titels worden niet herkend")).toBeTruthy();
    expect(card("Films")).toBeTruthy();
    expect(within(card("Series")).getByText("1.204 afleveringen")).toBeTruthy();
    expect(within(card("Nu aan het kijken")).getByText(meta("Living room", "MobLand S1 E4", "ompakken"))).toBeTruthy();
    expect(await screen.findAllByText("2 minuten geleden")).toHaveLength(3);
  });
});

describe("Overview pairing card", () => {
  const notSetUp: Status = {
    ...idle,
    connect: { state: "not_set_up", registered: false, address: "", hostname: "", certificateExpiresAt: null, lastError: "", lastErrorDetail: null },
  };

  it("says Not set up with a link to Settings when no address is chosen", async () => {
    status = notSetUp;
    routes["GET /settings"] = () => [200, { serverName: "Home server", customUrl: "", customUrlEffective: "", customUrlSource: "", addressMode: "unset", onboardingDone: true }];
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    expect(await within(connect).findByText("Not set up")).toBeTruthy();
    const link = within(connect).getByRole("link", { name: "Set up an address in Settings" });
    expect(link.getAttribute("href")).toBe("/admin/settings/network");
    expect(within(connect).queryByText("Not registered")).toBeNull();
    expect(within(connect).queryByText("Waiting for the certificate")).toBeNull();
  });

  it("says Not set up from the settings when the status has no Yomi Connect", async () => {
    status = { ...idle, connect: null };
    routes["GET /settings"] = () => [200, { serverName: "Home server", customUrl: "", customUrlEffective: "", customUrlSource: "", addressMode: "unset", onboardingDone: true }];
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    expect(await within(connect).findByText("Not set up")).toBeTruthy();
    expect(within(connect).queryByText("Not used")).toBeNull();
  });

  it("shows the progress while Yomi Connect starts", async () => {
    status = { ...notSetUp, connect: { ...notSetUp.connect!, state: "starting" } };
    routes["GET /settings"] = () => [200, { serverName: "Home server", customUrl: "", customUrlEffective: "", customUrlSource: "", addressMode: "connect", onboardingDone: true }];
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    expect(await within(connect).findByText("Setting up…")).toBeTruthy();
    expect(within(connect).getByText("Requesting certificate…")).toBeTruthy();
    expect(within(connect).queryByRole("link")).toBeNull();
  });

  it("shows a Yomi Connect error by state", async () => {
    status = { ...notSetUp, connect: { ...notSetUp.connect!, state: "error", lastError: "register_failed" } };
    routes["GET /settings"] = () => [200, { serverName: "Home server", customUrl: "", customUrlEffective: "", customUrlSource: "", addressMode: "connect", onboardingDone: true }];
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    expect(await within(connect).findByText("Connection problem")).toBeTruthy();
    expect(within(connect).getByText("Registering with Yomi Connect failed")).toBeTruthy();
  });

  it("goes by the state, not by an older settings answer", async () => {
    status = { ...notSetUp, connect: { ...notSetUp.connect!, state: "starting" } };
    // The settings still say unset (read before the address was chosen).
    routes["GET /settings"] = () => [200, { serverName: "Home server", customUrl: "", customUrlEffective: "", customUrlSource: "", addressMode: "unset", onboardingDone: true }];
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    expect(await within(connect).findByText("Setting up…")).toBeTruthy();
    await waitFor(() => expect(calls).toContain("GET /settings"));
    await new Promise((r) => setTimeout(r, 20));
    expect(within(connect).queryByText("Not set up")).toBeNull();
  });

  it("doesn't flash Not registered on an older server before the settings answer", async () => {
    status = { ...idle, connect: { ...idle.connect!, registered: false, hostname: "", certificateExpiresAt: null } };
    let answer!: (r: Reply) => void;
    const pending = new Promise<Reply>((resolve) => (answer = resolve));
    routes["GET /settings"] = () => pending as unknown as Reply;
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    await waitFor(() => expect(calls).toContain("GET /settings"));
    expect(within(connect).queryByText("Not registered")).toBeNull();
    answer([200, { serverName: "Home server", customUrl: "", customUrlEffective: "https://yomi.example.org/", customUrlSource: "env", onboardingDone: true }]);
    expect(await within(connect).findByText("Not used (own address)")).toBeTruthy();
    expect(within(connect).queryByText("Not registered")).toBeNull();
  });

  it("shows Connected by state", async () => {
    status = { ...idle, connect: { ...idle.connect!, state: "registered" } };
    start();
    const connect = await screen.findByRole("region", { name: "Pairing service" });
    expect(await within(connect).findByText("Connected")).toBeTruthy();
  });

  describe("update banner", () => {
    const update = { version: "1.3.0", date: "2026-12-01", notes: "https://yomi.watch/notes/1.3.0", highlights: ["Faster scans", "New TV app"] };

    it.each([
      ["unraid", "Open the Docker tab in Unraid, click Check for updates, then Apply update for Yomi."],
      ["synology", "Stop the project in Container Manager (Project, select Yomi), choose Action → Build (this downloads the new version) and start it again."],
    ])("shows the update banner with the step for this install: %s", async (install, step) => {
      status = { ...idle, install, update } as Status;
      start();
      const banner = await screen.findByRole("region", { name: "Yomi 1.3.0 is available" });
      expect(banner.textContent).toContain(step);
      expect(within(banner).getByText("Faster scans")).toBeTruthy();
      expect(within(banner).getByRole("link", { name: "What's new" }).getAttribute("href")).toBe(update.notes);
      expect(within(banner).getByRole("link", { name: "How to update" }).getAttribute("href")).toBe("https://yomi.watch/docs/updating");
    });

    it.each([
      ["docker", "docker compose pull && docker compose up -d"],
      ["linux", "sudo yomi-server update"],
    ])("shows the command for %s and the copy button copies it", async (install, cmd) => {
      const writeText = vi.fn(async () => {});
      vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
      status = { ...idle, install, update } as Status;
      start();
      const banner = await screen.findByRole("region", { name: "Yomi 1.3.0 is available" });
      expect(within(banner).getByText(cmd)).toBeTruthy();
      fireEvent.click(within(banner).getByRole("button", { name: "Copy" }));
      await waitFor(() => expect(writeText).toHaveBeenCalledWith(cmd));
    });

    it("shows at most five highlights", async () => {
      status = { ...idle, install: "linux", update: { ...update, highlights: ["a1", "a2", "a3", "a4", "a5", "a6"] } } as Status;
      start();
      const banner = await screen.findByRole("region", { name: "Yomi 1.3.0 is available" });
      expect(within(banner).getAllByRole("listitem")).toHaveLength(5);
    });

    it("links the release notes only when they are https", async () => {
      status = { ...idle, install: "linux", update: { ...update, notes: "javascript:alert(1)" } } as Status;
      start();
      const banner = await screen.findByRole("region", { name: "Yomi 1.3.0 is available" });
      expect(within(banner).queryByRole("link", { name: "What's new" })).toBeNull();
      expect(within(banner).getByRole("link", { name: "How to update" })).toBeTruthy();
    });

    it("shows the server_too_old problem with the step for this install", async () => {
      status = {
        ...idle,
        ok: false,
        problems: ["connect_server_too_old"],
        install: "linux",
        connect: { ...idle.connect!, lastError: "server_too_old", lastErrorDetail: "server_too_old" },
      } as Status;
      start();
      const notice = await screen.findByRole("region", { name: "Yomi Connect needs a newer Yomi. Update Yomi to keep pairing and your address working." });
      expect(within(notice).getByText("sudo yomi-server update")).toBeTruthy();
      expect(within(notice).getByRole("link", { name: "How to update" }).getAttribute("href")).toBe("https://yomi.watch/docs/updating");
    });

    it("shows connect_server_too_old once: in the notice, not again in the pill", async () => {
      status = {
        ...idle,
        ok: false,
        problems: ["connect_server_too_old"],
        install: "linux",
        connect: { ...idle.connect!, lastError: "server_too_old", lastErrorDetail: "server_too_old" },
      } as Status;
      start();
      await screen.findByRole("region", { name: "Yomi Connect needs a newer Yomi. Update Yomi to keep pairing and your address working." });
      const pill = screen.getAllByRole("status").find((e) => e.classList.contains("ov-pill-live"))!;
      expect(pill.textContent).not.toContain("Yomi Connect needs a newer Yomi");
      expect(pill.textContent).not.toContain("Everything works");
      expect(pill.querySelector(".dot-problem")).toBeTruthy();
    });

    it("leaves connect_server_too_old out of the pill's first problem and count", async () => {
      status = { ...idle, ok: false, problems: ["connect_server_too_old", "no_tmdb_key"], install: "linux" } as Status;
      start();
      expect(await screen.findByText("No TMDB key: titles aren't recognised")).toBeTruthy();
      expect(screen.queryByText("+1 more")).toBeNull();
    });

    it.each([
      ["docker", "docker compose pull && docker compose up -d"],
      ["unraid", "Check for updates"],
      ["synology", "Container Manager"],
    ])("a test version on %s: set the image tag instead of the normal step", async (install, normal) => {
      status = { ...idle, install, update: { ...update, version: "1.3.0-rc.1" } } as Status;
      start();
      const banner = await screen.findByRole("region", { name: "Yomi 1.3.0-rc.1 is available" });
      expect(banner.textContent).toContain("This is a test version. Set the image tag to 1.3.0-rc.1 (instead of latest) and update.");
      expect(within(banner).getByText("1.3.0-rc.1", { selector: "code" })).toBeTruthy();
      expect(banner.textContent).not.toContain(normal);
    });

    it("a test version on linux keeps the update command", async () => {
      status = { ...idle, install: "linux", update: { ...update, version: "1.3.0-rc.1" } } as Status;
      start();
      const banner = await screen.findByRole("region", { name: "Yomi 1.3.0-rc.1 is available" });
      expect(within(banner).getByText("sudo yomi-server update")).toBeTruthy();
      expect(banner.textContent).not.toContain("test version");
    });

    it("no banner without an update", async () => {
      status = { ...idle, install: "docker", update: null } as Status;
      start();
      await screen.findByText("Everything works");
      expect(screen.queryByText(/is available/)).toBeNull();
    });

    it("shows the compatibility notice", async () => {
      status = { ...idle, compatNotice: { component: "tv", date: "2027-01-15" } } as Status;
      start();
      expect(await screen.findByText("From January 15, 2027 the TV app needs a newer Yomi. Update before then.")).toBeTruthy();
    });

    it("names Yomi Connect in the compatibility notice", async () => {
      status = { ...idle, compatNotice: { component: "connect", date: "2027-01-15" } } as Status;
      start();
      expect(await screen.findByText("From January 15, 2027 Yomi Connect needs a newer Yomi. Update before then.")).toBeTruthy();
    });

    it("shows a renamed setting", async () => {
      status = { ...idle, deprecatedEnv: [{ old: "YOMI_OLD", new: "YOMI_NEW" }] } as Status;
      start();
      expect(await screen.findByText("The setting YOMI_OLD has a new name: YOMI_NEW. Rename it in your container or service settings.")).toBeTruthy();
    });
  });
});
