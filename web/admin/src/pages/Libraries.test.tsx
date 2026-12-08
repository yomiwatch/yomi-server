import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { createRoot, createSignal } from "solid-js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { FolderListing, Item, Library, RatingSystem, Status, TmdbResult, UnmatchedItem } from "../api/types";
import { forgetServerInfo } from "../auth";
import { setLang } from "../i18n";
import { refreshStatus } from "../status";
import { createSettle, fetchPages, scanSettleMs } from "./Libraries";
import { meta } from "../test-meta";

type Reply = [number, unknown?];

let routes: Record<string, (body: unknown) => Reply | Promise<Reply>>;
let calls: string[];
let bodies: Record<string, unknown>;

const minutesAgo = (n: number) => new Date(Date.now() - n * 60_000).toISOString();

const idle: Status = {
  ok: true,
  problems: [],
  version: "1.2.3",
  counts: { movies: 412, series: 38, episodes: 1204 },
  watching: [],
  hardware: { kind: "cpu", h264: true, hevc: true, speed4K: 0, mode: "auto" },
  connect: null,
  scans: [{ libraryId: 3, phase: "probing", done: 16, total: 25 }],
  enrichment: { running: false, done: 0, total: 0 },
};

let libraries: Library[];

const unmatched: UnmatchedItem[] = [
  {
    id: 12,
    kind: "movie",
    title: "film 2019 final",
    year: null,
    libraryId: 1,
    path: "/media/films/film_2019_final.mkv",
    tmdbId: null,
    rating: null,
    ratingSource: null,
    status: "unrecognized",
    suggestedQuery: "film",
    suggestedYear: 2019,
  },
];

const unrated: Item[] = [
  {
    id: 20,
    kind: "movie",
    title: "De Noorderlingen",
    year: 1992,
    libraryId: 1,
    path: "/media/films/De Noorderlingen (1992).mkv",
    tmdbId: 9000,
    rating: null,
    ratingSource: null,
    status: "ok",
  },
];

const results: TmdbResult[] = [
  { tmdbId: 550, title: "Fight Club", year: 1999, overview: "An insomniac office worker…", posterUrl: "https://image.tmdb.org/t/p/w185/a.jpg" },
  { tmdbId: 551, title: "Film Two", year: 2019, overview: "Another film.", posterUrl: null },
];

beforeEach(() => {
  calls = [];
  bodies = {};
  libraries = [
    {
      id: 1,
      kind: "movies",
      path: "/media/films",
      itemCount: 412,
      scanning: false,
      progress: null,
      lastScanAt: minutesAgo(2),
      lastScanResult: { added: 1, updated: 0, removed: 0, problems: 0 },
    },
    {
      id: 2,
      kind: "movies",
      path: "/media/kids",
      itemCount: 7,
      scanning: false,
      progress: null,
      lastScanAt: minutesAgo(5),
      lastScanResult: { error: "scan_failed" },
    },
    { id: 3, kind: "series", path: "/media/series", itemCount: 38, scanning: true, progress: 0.64, lastScanAt: null, lastScanResult: null },
  ];
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }],
    "GET /settings": () => [200, { serverName: "Home server", customUrl: "", onboardingDone: true }],
    "GET /status": () => [200, idle],
    "GET /libraries": () => [200, libraries],
    "GET /unmatched": () => [200, unmatched],
    "GET /items?unrated=true&offset=0&limit=50": () => [200, { items: unrated, total: 1 }],
    "GET /tmdb/search?kind=movie&q=film&year=2019&item=12": () => [200, results],
    "POST /libraries/3/scan/stop": () => [204],
    "DELETE /libraries/1": () => [204],
    "POST /items/12/assign": () => [200, { itemId: 12 }],
    "PUT /items/12/rating": () => [200, { ...unmatched[0], tmdbId: 550, rating: 12, ratingSource: "manual", status: "ok" }],
    "GET /items/12": () => [200, { ...unmatched[0], tmdbId: 550, title: "Fight Club", year: 1999, status: "ok" }],
  };
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const path = url.replace("/admin/api/v1", "");
    const method = init.method ?? "GET";
    const key = `${method} ${path}`;
    calls.push(key);
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    if (body !== undefined) bodies[key] = body;
    const handler = routes[key];
    const [code, data] = handler ? await handler(body) : [404, { error: "not found", code: "not_found" }];
    return new Response(code === 204 ? null : JSON.stringify(data), { status: code, headers: { "Content-Type": "application/json" } });
  });
});

afterEach(() => {
  cleanup();
  forgetServerInfo();
  vi.unstubAllGlobals();
  setLang("en");
  localStorage.clear();
});

function start(path = "/admin/libraries") {
  window.history.replaceState(null, "", path);
  render(() => <App />);
}

function libraryCard(name: string) {
  return screen.getByRole("region", { name });
}

describe("Libraries", () => {
  it("lists the libraries with their last scan and a scanning one with Stop", async () => {
    start();
    expect(await screen.findByRole("heading", { level: 1, name: "Libraries" })).toBeTruthy();

    const films = await screen.findByRole("region", { name: "Movies (films)" });
    expect(within(films).getByText("/media/films")).toBeTruthy();
    expect(within(films).getByText(meta("412 movies", "last scanned 2 minutes ago"))).toBeTruthy();
    expect(within(films).getByRole("button", { name: "Scan now" })).toBeTruthy();
    expect(within(films).queryByRole("button", { name: "Stop" })).toBeNull();

    const kids = libraryCard("Movies (kids)");
    expect(within(kids).getByText(meta("7 movies", "Scan failed"))).toBeTruthy();

    const series = libraryCard("Series");
    // The list shows without waiting for GET /status; the scan follows with it.
    expect(await within(series).findByText(meta("Reading files", "16 of 25"))).toBeTruthy();
    expect((series.querySelector(".progress-bar") as HTMLElement).style.width).toBe("64%");
    expect(within(series).getByRole("button", { name: "Stop" })).toBeTruthy();
    expect(within(series).queryByRole("button", { name: "Scan now" })).toBeNull();
  });

  it("updates the last scan time when the server's clock arrives", async () => {
    // The server's clock is an hour behind; its status answers after the list.
    const serverNow = Date.now() - 3_600_000;
    libraries[0].lastScanAt = new Date(serverNow - 2 * 60_000).toISOString();
    let release!: () => void;
    const statusHeld = new Promise<void>((r) => (release = r));
    routes["GET /status"] = async () => {
      await statusHeld;
      return [200, { ...idle, now: new Date(serverNow).toISOString() }];
    };
    start();
    const films = await screen.findByRole("region", { name: "Movies (films)" });
    expect(within(films).getByText(meta("412 movies", "last scanned 1 hour ago"))).toBeTruthy();
    release();
    expect(await within(films).findByText(meta("412 movies", "last scanned 2 minutes ago"))).toBeTruthy();
  });

  it("stops a running scan", async () => {
    start();
    const series = await screen.findByRole("region", { name: "Series" });
    fireEvent.click(within(series).getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(calls).toContain("POST /libraries/3/scan/stop"));
  });

  it("deletes a library only after confirming", async () => {
    start();
    const films = await screen.findByRole("region", { name: "Movies (films)" });
    fireEvent.click(within(films).getByRole("button", { name: "Delete" }));

    const dialog = await screen.findByRole("dialog", { name: "Delete library?" });
    expect(within(dialog).getByText(/\/media\/films/)).toBeTruthy();
    expect(calls).not.toContain("DELETE /libraries/1");

    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(calls).toContain("DELETE /libraries/1"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.queryByRole("region", { name: "Movies (films)" })).toBeNull();
  });

  it("shows library_scanning when deleting a scanning library", async () => {
    routes["DELETE /libraries/3"] = () => [409, { error: "library is scanning", code: "library_scanning" }];
    start();
    const series = await screen.findByRole("region", { name: "Series" });
    fireEvent.click(within(series).getByRole("button", { name: "Delete" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete library?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    expect(await within(dialog).findByText("This library is being scanned right now. Try again when it's done.")).toBeTruthy();
  });

  it("lists unrecognised and unrated titles", async () => {
    start();
    const unrec = await screen.findByRole("region", { name: "Unrecognized" });
    expect(await within(unrec).findByText("/media/films/film_2019_final.mkv")).toBeTruthy();
    expect(within(unrec).getByRole("button", { name: "Match manually" })).toBeTruthy();

    const noRating = screen.getByRole("region", { name: "Without age rating" });
    expect(await within(noRating).findByText("De Noorderlingen (1992)")).toBeTruthy();
    expect(within(noRating).getByRole("button", { name: "Set rating" })).toBeTruthy();
    expect(within(noRating).queryByRole("button", { name: "Show more" })).toBeNull();
  });

  it("matches a title by hand and sets its rating", async () => {
    const user = userEvent.setup();
    start();
    const unrec = await screen.findByRole("region", { name: "Unrecognized" });
    await user.click(await within(unrec).findByRole("button", { name: "Match manually" }));

    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    expect((within(dialog).getByLabelText("Title") as HTMLInputElement).value).toBe("film");
    expect((within(dialog).getByLabelText("Year (optional)") as HTMLInputElement).value).toBe("2019");
    await waitFor(() => expect(calls).toContain("GET /tmdb/search?kind=movie&q=film&year=2019&item=12"));

    const pick = await within(dialog).findByRole("button", { name: /Fight Club/ });
    await user.click(pick);
    expect(pick.getAttribute("aria-pressed")).toBe("true");

    await user.selectOptions(within(dialog).getByLabelText("Age rating"), "12");
    const before = calls.filter((c) => c === "GET /unmatched").length;
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() => expect(calls).toContain("PUT /items/12/rating"));
    expect(bodies["POST /items/12/assign"]).toEqual({ tmdbId: 550 });
    expect(bodies["PUT /items/12/rating"]).toEqual({ rating: 12 });
    expect(calls.indexOf("POST /items/12/assign")).toBeLessThan(calls.indexOf("PUT /items/12/rating"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(calls.filter((c) => c === "GET /unmatched").length).toBeGreaterThan(before));
  });

  it("asks before a match makes the movie a version of another one, and rates the surviving movie", async () => {
    routes["GET /tmdb/search?kind=movie&q=film&year=2019&item=12"] = () => [
      200,
      [{ ...results[0], inLibrary: { itemId: 5, title: "Fight Club", year: 1999 } }, results[1]],
    ];
    routes["POST /items/12/assign"] = () => [200, { itemId: 5 }];
    routes["PUT /items/5/rating"] = () => [200, { ...unmatched[0], id: 5, tmdbId: 550, rating: 12, ratingSource: "manual", status: "ok" }];
    const user = userEvent.setup();
    start();
    const unrec = await screen.findByRole("region", { name: "Unrecognized" });
    await user.click(await within(unrec).findByRole("button", { name: "Match manually" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    await user.click(await within(dialog).findByRole("button", { name: /Fight Club/ }));
    await user.selectOptions(within(dialog).getByLabelText("Age rating"), "12");

    // Cancel: nothing is sent.
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    const confirm = await screen.findByRole("dialog", { name: "Extra version" });
    expect(within(confirm).getByText("This becomes an extra version of Fight Club (1999). Continue?")).toBeTruthy();
    await user.click(within(confirm).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Extra version" })).toBeNull());
    expect(calls).not.toContain("POST /items/12/assign");

    // Continue: the match, then the rating of the movie that holds it now.
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await user.click(within(await screen.findByRole("dialog", { name: "Extra version" })).getByRole("button", { name: "Continue" }));
    await waitFor(() => expect(bodies["PUT /items/5/rating"]).toEqual({ rating: 12 }));
    expect(bodies["POST /items/12/assign"]).toEqual({ tmdbId: 550 });
    expect(calls).not.toContain("PUT /items/12/rating");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("asks in Dutch too", async () => {
    setLang("nl");
    routes["GET /tmdb/search?kind=movie&q=film&year=2019&item=12"] = () => [200, [{ ...results[0], inLibrary: { itemId: 5, title: "Fight Club", year: 1999 } }]];
    const user = userEvent.setup();
    start();
    const unrec = await screen.findByRole("region", { name: "Niet herkend" });
    await user.click(await within(unrec).findByRole("button", { name: "Zelf koppelen" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(await within(dialog).findByRole("button", { name: /Fight Club/ }));
    await user.click(within(dialog).getByRole("button", { name: "Opslaan" }));
    expect(await screen.findByText("Dit wordt een extra versie van Fight Club (1999). Doorgaan?")).toBeTruthy();
  });

  it("shows tmdb_no_key with a link to Settings", async () => {
    routes["GET /tmdb/search?kind=movie&q=film&year=2019&item=12"] = () => [503, { error: "no TMDB key", code: "tmdb_no_key" }];
    start();
    const unrec = await screen.findByRole("region", { name: "Unrecognized" });
    fireEvent.click(await within(unrec).findByRole("button", { name: "Match manually" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    expect(await within(dialog).findByText("There's no TMDB key. Add one under Settings.")).toBeTruthy();
    const link = within(dialog).getByRole("link", { name: "Open Settings" });
    expect(link.getAttribute("href")).toBe("/admin/settings/metadata");
  });

  it("searches again 400 ms after typing", async () => {
    routes["GET /tmdb/search?kind=movie&q=fight&year=2019&item=12"] = () => [200, results.slice(0, 1)];
    const user = userEvent.setup();
    start();
    const unrec = await screen.findByRole("region", { name: "Unrecognized" });
    await user.click(await within(unrec).findByRole("button", { name: "Match manually" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    await within(dialog).findByRole("button", { name: /Film Two/ });

    const q = within(dialog).getByLabelText("Title");
    await user.clear(q);
    await user.type(q, "fight");
    expect(calls).not.toContain("GET /tmdb/search?kind=movie&q=fight&year=2019&item=12");
    await waitFor(() => expect(calls).toContain("GET /tmdb/search?kind=movie&q=fight&year=2019&item=12"));
    await waitFor(() => expect(within(dialog).queryByRole("button", { name: /Film Two/ })).toBeNull());
    // Only the full word was searched, not every keystroke.
    expect(calls.filter((c) => c.startsWith("GET /tmdb/search?kind=movie&q=f")).length).toBe(2);
  });

  it("sets the rating of an unrated title without matching", async () => {
    routes["PUT /items/20/rating"] = () => [200, { ...unrated[0], rating: 6, ratingSource: "manual" }];
    routes["GET /tmdb/search?kind=movie&q=De%20Noorderlingen&year=1992&item=20"] = () => [200, []];
    const user = userEvent.setup();
    start();
    const noRating = await screen.findByRole("region", { name: "Without age rating" });
    await user.click(await within(noRating).findByRole("button", { name: "Set rating" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    // A matched title opens without the search: TMDB is not asked.
    expect(within(dialog).queryByLabelText("Title")).toBeNull();
    // The rating has the focus (the title is matched already).
    expect(document.activeElement).toBe(within(dialog).getByLabelText("Age rating"));
    // "Search for another match" opens the search, filled in with its title and year.
    await user.click(within(dialog).getByRole("button", { name: "Search for another match" }));
    expect((within(dialog).getByLabelText("Title") as HTMLInputElement).value).toBe("De Noorderlingen");
    expect((within(dialog).getByLabelText("Year (optional)") as HTMLInputElement).value).toBe("1992");
    await waitFor(() => expect(calls).toContain("GET /tmdb/search?kind=movie&q=De%20Noorderlingen&year=1992&item=20"));
    await user.selectOptions(within(dialog).getByLabelText("Age rating"), "6");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /items/20/rating"]).toEqual({ rating: 6 }));
    expect(calls.some((c) => c.startsWith("POST /items/20/assign"))).toBe(false);
  });

  it("opens the title dialog from the Overview deep link", async () => {
    start("/admin/libraries?item=12#unmatched");
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    expect(within(dialog).getByText("/media/films/film_2019_final.mkv")).toBeTruthy();
  });

  it("fetches a deep-linked item that is not in the lists", async () => {
    routes["GET /items/99"] = () => [
      200,
      { ...unrated[0], id: 99, title: "Old Film", year: null, path: "/media/films/old.mkv", tmdbId: null, status: "unrecognized" },
    ];
    routes["GET /tmdb/search?kind=movie&q=Old%20Film&item=99"] = () => [200, []];
    start("/admin/libraries?item=99#unmatched");
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    expect(within(dialog).getByText("/media/films/old.mkv")).toBeTruthy();
    expect(calls).toContain("GET /items/99");
    expect(await within(dialog).findByText("Nothing found. Try a different title or leave out the year.")).toBeTruthy();
  });

  it("shows a notice and drops ?item when the deep-linked title is gone", async () => {
    routes["GET /items/99"] = () => [404, { error: "movie or series not found", code: "item_not_found" }];
    start("/admin/libraries?item=99#unmatched");
    expect(await screen.findByText("That title no longer exists or has already been matched.")).toBeTruthy();
    expect(calls).toContain("GET /items/99");
    expect(screen.queryByRole("dialog")).toBeNull();
    await waitFor(() => expect(window.location.search).not.toContain("item="));
    // Dropping ?item keeps the page (and the hash).
    await new Promise((r) => setTimeout(r, 50));
    expect(window.location.pathname).toBe("/admin/libraries");
    expect(window.location.hash).toBe("#unmatched");
    expect(screen.getByRole("heading", { level: 1, name: "Libraries" })).toBeTruthy();
  });

  it("drops ?item but stays on Libraries when the deep-linked dialog closes", async () => {
    const user = userEvent.setup();
    start("/admin/libraries?item=12#unmatched");
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(window.location.search).toBe(""));
    await new Promise((r) => setTimeout(r, 50));
    expect(window.location.pathname).toBe("/admin/libraries");
    expect(screen.getByRole("heading", { level: 1, name: "Libraries" })).toBeTruthy();
  });

  it("scrolls to the unrecognized files for a hash-only link", async () => {
    const scrolled: Element[] = [];
    const original = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (this: Element) {
      scrolled.push(this);
    };
    try {
      start("/admin/libraries#unmatched");
      const unrec = await screen.findByRole("region", { name: "Unrecognized" });
      await waitFor(() => expect(scrolled).toContain(unrec));
      expect(screen.queryByRole("dialog")).toBeNull();
    } finally {
      Element.prototype.scrollIntoView = original;
    }
  });

  it("keeps the dialog open when the match saved but the rating failed, and retries only the rating", async () => {
    let ratingReplies = 0;
    routes["PUT /items/12/rating"] = () => {
      ratingReplies++;
      return ratingReplies === 1
        ? [500, { error: "internal error", code: "internal_error" }]
        : [200, { ...unmatched[0], tmdbId: 550, rating: 12, ratingSource: "manual", status: "ok" }];
    };
    const user = userEvent.setup();
    start();
    const unrec = await screen.findByRole("region", { name: "Unrecognized" });
    await user.click(await within(unrec).findByRole("button", { name: "Match manually" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    await user.click(await within(dialog).findByRole("button", { name: /Fight Club/ }));
    await user.selectOptions(within(dialog).getByLabelText("Age rating"), "12");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    expect(await within(dialog).findByText(/^The match was saved, but the age rating could not be saved: /)).toBeTruthy();
    expect(screen.getByRole("dialog", { name: "Edit title" })).toBe(dialog);
    expect(within(dialog).getByText(/Matched with TMDB/)).toBeTruthy();

    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls.filter((c) => c === "POST /items/12/assign")).toHaveLength(1);
    expect(calls.filter((c) => c === "PUT /items/12/rating")).toHaveLength(2);
  });

  it("labels the age ratings with those of the rating country", async () => {
    const us: RatingSystem = {
      country: "US",
      name: "MPA",
      levels: [
        { label: "G", age: 0 },
        { label: "TV-G", age: 0 },
        { label: "PG", age: 10 },
        { label: "PG-13", age: 13 },
        { label: "R", age: 17 },
      ],
    };
    routes["GET /settings"] = () => [200, { serverName: "Home server", customUrl: "", onboardingDone: true, ratingCountry: "US" }];
    routes["GET /rating-systems"] = () => [200, [us]];
    routes["GET /items/99"] = () => [200, { ...unrated[0], id: 99, rating: 12, ratingSource: "manual", status: "ok" }];
    start("/admin/libraries?item=99");
    const noRating = await screen.findByRole("region", { name: "Without age rating" });
    expect(
      await within(noRating).findByText(
        "TMDB has no MPA rating for these. Profiles with an age limit don't see these titles until you set a rating yourself.",
      ),
    ).toBeTruthy();
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    const select = within(dialog).getByLabelText("Age rating") as HTMLSelectElement;
    // A stored age without a label of its own (12) gets the nearest lower one.
    expect(Array.from(select.options).map((o) => [o.value, o.textContent])).toEqual([
      ["", "None of my own (use TMDB's rating)"],
      ["0", "G / TV-G (all ages)"],
      ["10", "PG (10 years)"],
      ["12", "PG (12 years)"],
      ["13", "PG-13 (13 years)"],
      ["17", "R (17 years)"],
    ]);
    expect(select.value).toBe("12");
  });

  it("shows plain ages while the rating systems are unknown", async () => {
    routes["GET /items/99"] = () => [200, { ...unrated[0], id: 99, rating: null, ratingSource: null, status: "ok" }];
    start("/admin/libraries?item=99");
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    const select = within(dialog).getByLabelText("Age rating") as HTMLSelectElement;
    expect(Array.from(select.options).map((o) => o.textContent)).toEqual([
      "No rating (hidden from child profiles)",
      "All ages",
      "6 years",
      "9 years",
      "12 years",
      "14 years",
      "16 years",
      "18 years",
    ]);
    expect(screen.getByText(/^TMDB has no age rating for these/)).toBeTruthy();
  });

  it("clears a rating of your own", async () => {
    routes["GET /items/99"] = () => [200, { ...unrated[0], id: 99, rating: 12, ratingSource: "manual", status: "ok" }];
    routes["PUT /items/99/rating"] = () => [200, { ...unrated[0], id: 99, rating: null, ratingSource: null }];
    const user = userEvent.setup();
    start("/admin/libraries?item=99");
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    const select = within(dialog).getByLabelText("Age rating") as HTMLSelectElement;
    expect(select.value).toBe("12");
    await user.selectOptions(select, "");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /items/99/rating"]).toEqual({ rating: null }));
  });

  it("shows more titles without a rating", async () => {
    const second: Item = { ...unrated[0], id: 21, title: "Planet Earth II", year: null, kind: "series" };
    routes["GET /items?unrated=true&offset=0&limit=50"] = () => [200, { items: unrated, total: 2 }];
    routes["GET /items?unrated=true&offset=1&limit=50"] = () => [200, { items: [second], total: 2 }];
    start();
    const noRating = await screen.findByRole("region", { name: "Without age rating" });
    await within(noRating).findByText("De Noorderlingen (1992)");
    fireEvent.click(within(noRating).getByRole("button", { name: "Show more" }));
    expect(await within(noRating).findByText("Planet Earth II")).toBeTruthy();
    expect(within(noRating).getByText("De Noorderlingen (1992)")).toBeTruthy();
    await waitFor(() => expect(within(noRating).queryByRole("button", { name: "Show more" })).toBeNull());
  });

  it("speaks Dutch", async () => {
    setLang("nl");
    start();
    const films = await screen.findByRole("region", { name: "Films (films)" });
    expect(within(films).getByText(meta("412 films", "laatst gescand 2 minuten geleden"))).toBeTruthy();
    expect(screen.getByRole("heading", { name: "Niet herkend" })).toBeTruthy();
    expect(screen.getByRole("heading", { name: "Zonder leeftijdskeuring" })).toBeTruthy();
  });

  it("keeps the libraries and offers a retry when a reload fails", async () => {
    start();
    const series = await screen.findByRole("region", { name: "Series" });
    routes["GET /libraries"] = () => [500, { error: "boom", code: "internal_error" }];
    fireEvent.click(within(series).getByRole("button", { name: "Stop" }));
    expect(await screen.findByText(/^Couldn't refresh/)).toBeTruthy();
    expect(screen.getByRole("region", { name: "Movies (films)" })).toBeTruthy();
    libraries = libraries.filter((l) => l.id !== 1);
    routes["GET /libraries"] = () => [200, libraries];
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.queryByRole("region", { name: "Movies (films)" })).toBeNull());
    expect(screen.queryByText(/^Couldn't refresh/)).toBeNull();
  });

  it("keeps Scan now busy until the status shows the scan", async () => {
    let started = false;
    routes["POST /libraries/1/scan"] = () => [204];
    // The server reports the scan a little later than the POST returns.
    routes["GET /status"] = () => [
      200,
      started ? { ...idle, scans: [...idle.scans, { libraryId: 1, phase: "walking", done: 5, total: null }] } : idle,
    ];
    routes["GET /libraries"] = () => [200, libraries.map((l) => (l.id === 1 && started ? { ...l, scanning: true, progress: null } : l))];
    start();
    const films = await screen.findByRole("region", { name: "Movies (films)" });
    const before = calls.length;
    fireEvent.click(within(films).getByRole("button", { name: "Scan now" }));
    await waitFor(() => expect(calls.slice(before)).toContain("POST /libraries/1/scan"));
    // The status and the list after the POST still show no scan…
    await waitFor(() => expect(calls.slice(calls.indexOf("POST /libraries/1/scan"))).toContain("GET /status"));
    await waitFor(() => expect(calls.slice(calls.indexOf("POST /libraries/1/scan"))).toContain("GET /libraries"));
    await new Promise((r) => setTimeout(r, 20));
    // …so the button stays busy instead of flickering to Stop and back, and
    // the card shows the scan as queued meanwhile.
    const button = within(films).getByRole("button", { name: "Scan now" });
    expect(button.getAttribute("aria-busy")).toBe("true");
    expect(within(films).getByText("Queued")).toBeTruthy();
    expect(films.querySelector(".progress-indeterminate")).not.toBeNull();
    started = true;
    await waitFor(() => expect(within(films).getByRole("button", { name: "Stop" }).getAttribute("aria-busy")).toBeNull(), { timeout: 5000 });
    expect(within(films).getByRole("button", { name: "Stop" })).toBe(button);
    expect(within(films).getByText(meta("Looking for files", "5 found"))).toBeTruthy();
  });

  it("shows activity as soon as Scan now is clicked", async () => {
    let answer!: (r: Reply) => void;
    routes["POST /libraries/1/scan"] = () => new Promise<Reply>((resolve) => (answer = resolve));
    start();
    const films = await screen.findByRole("region", { name: "Movies (films)" });
    fireEvent.click(within(films).getByRole("button", { name: "Scan now" }));
    expect(await within(films).findByText("Queued")).toBeTruthy();
    expect(films.querySelector(".progress-indeterminate")).not.toBeNull();
    answer([202, { status: "started" }]);
  });

  it("keeps Stop busy until the status shows the scan has ended", async () => {
    let stopped = false;
    routes["GET /status"] = () => [200, stopped ? { ...idle, scans: [] } : idle];
    routes["GET /libraries"] = () => [200, libraries.map((l) => (l.id === 3 && stopped ? { ...l, scanning: false, progress: null } : l))];
    start();
    const series = await screen.findByRole("region", { name: "Series" });
    fireEvent.click(within(series).getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(calls).toContain("POST /libraries/3/scan/stop"));
    await waitFor(() => expect(calls.slice(calls.indexOf("POST /libraries/3/scan/stop"))).toContain("GET /status"));
    await new Promise((r) => setTimeout(r, 20));
    expect(within(series).getByRole("button", { name: "Stop" }).getAttribute("aria-busy")).toBe("true");
    stopped = true;
    await waitFor(() => expect(within(series).getByRole("button", { name: "Scan now" }).getAttribute("aria-busy")).toBeNull(), { timeout: 5000 });
  });

  it("reloads the titles without a rating when the re-fetch of age ratings ends", async () => {
    let refetching = true;
    routes["GET /status"] = () => [
      200,
      { ...idle, scans: [], ratingRefetch: { running: refetching, done: refetching ? 1 : 2, total: 2 } },
    ];
    start();
    const unratedList = await screen.findByRole("region", { name: "Without age rating" });
    expect(await within(unratedList).findByText(/De Noorderlingen/)).toBeTruthy();
    await waitFor(() => expect(calls).toContain("GET /status"));
    const loads = () => calls.filter((c) => c === "GET /items?unrated=true&offset=0&limit=50").length;
    const before = loads();
    routes["GET /items?unrated=true&offset=0&limit=50"] = () => [200, { items: [], total: 0 }];
    refetching = false;
    await refreshStatus();
    await waitFor(() => expect(loads()).toBe(before + 1));
    expect(await within(unratedList).findByText("Every title has an age rating.")).toBeTruthy();
    // Later statuses without a change don't reload it again.
    await refreshStatus();
    expect(loads()).toBe(before + 1);
  });

  it("reloads the title lists when the re-fetch of titles and descriptions ends", async () => {
    let refetching = true;
    routes["GET /status"] = () => [
      200,
      { ...idle, scans: [], metadataRefetch: { running: refetching, done: refetching ? 1 : 2, total: 2 } },
    ];
    start();
    const unratedList = await screen.findByRole("region", { name: "Without age rating" });
    expect(await within(unratedList).findByText(/De Noorderlingen/)).toBeTruthy();
    await waitFor(() => expect(calls).toContain("GET /status"));
    const loads = () => calls.filter((c) => c === "GET /items?unrated=true&offset=0&limit=50").length;
    const before = loads();
    routes["GET /items?unrated=true&offset=0&limit=50"] = () => [200, { items: [{ ...unrated[0], title: "Die Nordlichter" }], total: 1 }];
    refetching = false;
    await refreshStatus();
    expect(await within(unratedList).findByText(/Die Nordlichter/)).toBeTruthy();
    await refreshStatus();
    expect(loads()).toBe(before + 1);
  });

  it("keeps all shown titles without a rating when the list reloads", async () => {
    const many: Item[] = Array.from({ length: 80 }, (_, i) => ({ ...unrated[0], id: 1000 + i, title: `Title ${i}`, year: null }));
    const page = (offset: number, limit: number) => {
      routes[`GET /items?unrated=true&offset=${offset}&limit=${limit}`] = () => [200, { items: many.slice(offset, offset + limit), total: many.length }];
    };
    page(0, 50);
    page(50, 50);
    page(0, 80);
    start();
    const noRating = await screen.findByRole("region", { name: "Without age rating" });
    await within(noRating).findByText("Title 0");
    fireEvent.click(within(noRating).getByRole("button", { name: "Show more" }));
    await within(noRating).findByText("Title 79");
    expect(within(noRating).queryByRole("button", { name: "Show more" })).toBeNull();

    // Deleting a library reloads the list: all 80 stay, not just the first page.
    fireEvent.click(within(screen.getByRole("region", { name: "Movies (films)" })).getByRole("button", { name: "Delete" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete library?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(calls).toContain("GET /items?unrated=true&offset=0&limit=80"));
    await new Promise((r) => setTimeout(r, 20));
    expect(within(noRating).getByText("Title 79")).toBeTruthy();
    expect(within(noRating).getAllByRole("button", { name: "Set rating" })).toHaveLength(80);
    expect(within(noRating).queryByRole("button", { name: "Show more" })).toBeNull();
  });

  it("ignores the deep link when a title was opened while the unrecognized list was loading", async () => {
    let answer!: (r: Reply) => void;
    routes["GET /unmatched"] = () => new Promise<Reply>((r) => (answer = r));
    routes["GET /items/99"] = () => [200, { ...unrated[0], id: 99, title: "Old Film", path: "/media/films/old.mkv", status: "ok" }];
    const user = userEvent.setup();
    start("/admin/libraries?item=99#unmatched");
    const noRating = await screen.findByRole("region", { name: "Without age rating" });
    await user.click(await within(noRating).findByRole("button", { name: "Set rating" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    expect(within(dialog).getByText("/media/films/De Noorderlingen (1992).mkv")).toBeTruthy();
    answer([200, unmatched]);
    await new Promise((r) => setTimeout(r, 50));
    const shown = screen.getByRole("dialog", { name: "Edit title" });
    expect(within(shown).getByText("/media/films/De Noorderlingen (1992).mkv")).toBeTruthy();
    expect(within(shown).queryByText("/media/films/old.mkv")).toBeNull();
  });

  it("ignores a late deep-linked item when another title was opened meanwhile", async () => {
    let answer!: (r: Reply) => void;
    routes["GET /items/99"] = () => new Promise<Reply>((r) => (answer = r));
    const user = userEvent.setup();
    start("/admin/libraries?item=99#unmatched");
    const unrec = await screen.findByRole("region", { name: "Unrecognized" });
    await waitFor(() => expect(calls).toContain("GET /items/99"));
    await user.click(await within(unrec).findByRole("button", { name: "Match manually" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    expect(within(dialog).getByText("/media/films/film_2019_final.mkv")).toBeTruthy();
    answer([200, { ...unrated[0], id: 99, title: "Old Film", path: "/media/films/old.mkv", status: "ok" }]);
    await new Promise((r) => setTimeout(r, 50));
    const shown = screen.getByRole("dialog", { name: "Edit title" });
    expect(within(shown).getByText("/media/films/film_2019_final.mkv")).toBeTruthy();
    expect(within(shown).queryByText("/media/films/old.mkv")).toBeNull();
  });
});

describe("createSettle", () => {
  it("waits until the actual state matches, or gives up after the timeout", () => {
    vi.useFakeTimers();
    try {
      const { settle, setActual, dispose } = createRoot((dispose) => {
        const [actual, setActual] = createSignal<boolean | undefined>(false);
        return { settle: createSettle(actual), setActual, dispose };
      });
      expect(settle.waiting()).toBe(false);
      settle.expect(true);
      expect(settle.waiting()).toBe(true);
      setActual(undefined);
      expect(settle.waiting()).toBe(true);
      setActual(true);
      expect(settle.waiting()).toBe(false);

      settle.expect(false);
      expect(settle.waiting()).toBe(true);
      vi.advanceTimersByTime(scanSettleMs - 1);
      expect(settle.waiting()).toBe(true);
      vi.advanceTimersByTime(1);
      expect(settle.waiting()).toBe(false);
      dispose();
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("Libraries unsaved changes", () => {
  it("asks before discarding a picked match", async () => {
    const user = userEvent.setup();
    start();
    const unrec = await screen.findByRole("region", { name: "Unrecognized" });
    await user.click(await within(unrec).findByRole("button", { name: "Match manually" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    await user.click(await within(dialog).findByRole("button", { name: /Fight Club/ }));
    await user.keyboard("{Escape}");
    const ask = await screen.findByRole("dialog", { name: "Discard changes?" });
    await user.click(within(ask).getByRole("button", { name: "Discard" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls).not.toContain("POST /items/12/assign");
  });

  it("drops ?item after discarding a picked match of a deep-linked title", async () => {
    const user = userEvent.setup();
    start("/admin/libraries?item=12#unmatched");
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    await user.click(await within(dialog).findByRole("button", { name: /Fight Club/ }));
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    const ask = await screen.findByRole("dialog", { name: "Discard changes?" });
    await user.click(within(ask).getByRole("button", { name: "Discard" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(window.location.search).toBe(""));
    expect(window.location.pathname).toBe("/admin/libraries");
  });

  it("closes the title dialog at once when nothing changed", async () => {
    const user = userEvent.setup();
    start();
    const unrec = await screen.findByRole("region", { name: "Unrecognized" });
    await user.click(await within(unrec).findByRole("button", { name: "Match manually" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("asks before discarding a changed library folder", async () => {
    start();
    const films = await screen.findByRole("region", { name: "Movies (films)" });
    fireEvent.click(within(films).getByRole("button", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit library" });
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Folder" }), { target: { value: "/media/other" } });
    fireEvent.keyDown(dialog, { key: "Escape" });
    const ask = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(ask).getByRole("button", { name: "Keep editing" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Discard changes?" })).toBeNull());
    expect((within(dialog).getByRole("textbox", { name: "Folder" }) as HTMLInputElement).value).toBe("/media/other");
  });

  it("Escape in the folder picker closes only the picker, and Use this folder keeps an unchanged path", async () => {
    const films: FolderListing = { path: "/media/films", parent: "/media", folders: [], videoFiles: 412, subfolders: 0, truncated: false };
    routes["GET /folders"] = () => [200, { path: "/media", parent: null, folders: [], videoFiles: 0, subfolders: 3, truncated: false }];
    routes["GET /folders?path=%2Fmedia%2Ffilms"] = () => [200, films];
    const user = userEvent.setup();
    start();
    const card = await screen.findByRole("region", { name: "Movies (films)" });
    await user.click(within(card).getByRole("button", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit library" });
    const browse = within(dialog).getByRole("button", { name: "Browse" });
    await user.click(browse);
    // Browse moves the focus into the picker.
    const box = await within(dialog).findByRole("searchbox", { name: "Filter folders" });
    expect(document.activeElement).toBe(box);
    await user.keyboard("{Escape}");
    expect(within(dialog).queryByRole("searchbox", { name: "Filter folders" })).toBeNull();
    expect(screen.getByRole("dialog", { name: "Edit library" })).toBe(dialog);
    expect(screen.queryByRole("dialog", { name: "Discard changes?" })).toBeNull();
    expect(document.activeElement).toBe(browse);

    // The picker starts at the library's own folder; choosing it again
    // confirms it without changing anything.
    await user.click(browse);
    await within(dialog).findByText("0 folders, 412 video files here");
    await user.click(within(dialog).getByRole("button", { name: "Use this folder" }));
    expect((within(dialog).getByRole("textbox", { name: "Folder" }) as HTMLInputElement).value).toBe("/media/films");
    expect(within(dialog).getByText("Chosen: /media/films")).toBeTruthy();
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Save and scan" }));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("closes the library dialog at once when nothing changed", async () => {
    start();
    const films = await screen.findByRole("region", { name: "Movies (films)" });
    fireEvent.click(within(films).getByRole("button", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit library" });
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});

describe("fetchPages", () => {
  const all: Item[] = Array.from({ length: 230 }, (_, i) => ({ ...unrated[0], id: 1000 + i, title: `Title ${i}`, year: null }));
  const server = (items: Item[], asked: string[]) => async (offset: number, limit: number) => {
    asked.push(`${offset}+${limit}`);
    return { items: items.slice(offset, offset + limit), total: items.length };
  };

  it("fetches what was shown in pages of at most the maximum", async () => {
    const asked: string[] = [];
    const result = await fetchPages(230, 200, server(all, asked));
    expect(asked).toEqual(["0+200", "200+30"]);
    expect(result?.items).toHaveLength(230);
    expect(result?.total).toBe(230);
  });

  it("stops at a short page when the list shrank", async () => {
    const asked: string[] = [];
    const result = await fetchPages(230, 200, server(all.slice(0, 150), asked));
    expect(asked).toEqual(["0+200"]);
    expect(result?.items).toHaveLength(150);
    expect(result?.total).toBe(150);
  });

  it("drops duplicates that shift between pages", async () => {
    const pages = [
      { items: all.slice(0, 2), total: 4 },
      { items: [all[1], all[2]], total: 4 },
    ];
    let n = 0;
    const result = await fetchPages(4, 2, async () => pages[n++]);
    expect(n).toBe(2);
    expect(result?.items.map((i) => i.id)).toEqual([1000, 1001, 1002]);
  });

  it("gives up when a newer load started", async () => {
    let stale = false;
    const result = await fetchPages(230, 200, async (offset, limit) => {
      stale = true;
      return { items: all.slice(offset, offset + limit), total: all.length };
    }, () => stale);
    expect(result).toBeUndefined();
  });
});

describe("Add library: households", () => {
  const households = [
    { id: 1, name: "Home", profileCount: 1, deviceCount: 1, libraryIds: [1, 2, 3] },
    { id: 2, name: "Grandma", profileCount: 1, deviceCount: 0, libraryIds: [] },
  ];

  async function openAdd(): Promise<HTMLElement> {
    start();
    fireEvent.click(await screen.findByRole("button", { name: "Add library" }));
    return screen.findByRole("dialog", { name: "Add library" });
  }

  it("asks which households see a new library, all checked", async () => {
    routes["GET /households"] = () => [200, households];
    routes["POST /libraries"] = () => [201, { id: 4, kind: "movies", path: "/media/more", itemCount: 0, scanning: false, progress: null, lastScanAt: null, lastScanResult: null }];
    routes["POST /libraries/4/scan"] = () => [204];
    const dialog = await openAdd();
    const grandma = (await within(dialog).findByRole("checkbox", { name: "Grandma" })) as HTMLInputElement;
    expect((within(dialog).getByRole("checkbox", { name: "Home" }) as HTMLInputElement).checked).toBe(true);
    expect(grandma.checked).toBe(true);
    fireEvent.click(grandma);
    fireEvent.input(within(dialog).getByLabelText("Folder"), { target: { value: "/media/more" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add and scan" }));
    await waitFor(() => expect(bodies["POST /libraries"]).toEqual({ kind: "movies", path: "/media/more", householdIds: [1] }));
  });

  it("doesn't ask with a single household", async () => {
    routes["GET /households"] = () => [200, [households[0]]];
    const dialog = await openAdd();
    await waitFor(() => expect(calls).toContain("GET /households"));
    expect(within(dialog).queryByRole("checkbox")).toBeNull();
  });
});
