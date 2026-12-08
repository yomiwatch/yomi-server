import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { BrowseItem, Library } from "../api/types";
import { forgetServerInfo } from "../auth";
import { setLang } from "../i18n";
import { forgetQueries } from "../queries";
import { browsePath, titleScanText } from "./MediaGrid";

type Reply = [number, unknown?];

let routes: Record<string, (body: unknown) => Reply | Promise<Reply>>;
let calls: string[];

function item(id: number, over: Partial<BrowseItem> = {}): BrowseItem {
  return {
    id,
    kind: "movie",
    title: `Film ${id}`,
    year: 2000 + id,
    libraryId: 3,
    path: `/media/films/${id}.mkv`,
    tmdbId: id,
    rating: null,
    ratingSource: null,
    status: "ok",
    poster: "",
    addedAt: 0,
    episodeCount: 0,
    durationS: 0,
    quality: null,
    subtitleLanguages: [],
    seasonCount: 0,
    ...over,
  };
}

const lib = (id: number, kind: "movies" | "series", path: string): Library => ({
  id,
  kind,
  path,
  itemCount: 1,
  scanning: false,
  progress: null,
  lastScanAt: null,
  lastScanResult: null,
});

const counts = { all: 1, unrecognized: 0, unrated: 0, kindTotal: 1 };
const first = "GET /items?kind=movie&sort=recent&offset=0&limit=60";

beforeEach(() => {
  // The poster grid unless a test says otherwise (the list view is the default).
  localStorage.setItem("yomi.admin.mediaView", "grid");
  calls = [];
  forgetQueries();
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }],
    "GET /settings": () => [200, { serverName: "Home server", customUrl: "", onboardingDone: true }],
    "GET /status": () => [200, { ok: true, problems: [], version: "1", counts: { movies: 1, series: 0, episodes: 0 }, watching: [], hardware: { kind: "cpu", h264: true, hevc: true, speed4K: 0, mode: "auto" }, connect: null, scans: [], enrichment: { running: false, done: 0, total: 0, counts } }],
    "GET /libraries": () => [200, [lib(3, "movies", "/media/films")]],
    [first]: () => [200, { items: [item(7)], total: 1, counts }],
  };
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const key = `${init.method ?? "GET"} ${url.replace("/admin/api/v1", "")}`;
    calls.push(key);
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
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

function start(path = "/admin/movies") {
  window.history.replaceState(null, "", path);
  render(() => <App />);
}

describe("browsePath", () => {
  it("builds the list path and encodes the search", () => {
    expect(browsePath("movie", "", "recent", 0, 60)).toBe("/items?kind=movie&sort=recent&offset=0&limit=60");
    expect(browsePath("series", "100% Wolf", "title", 60, 60).endsWith("&q=100%25%20Wolf")).toBe(true);
    expect(browsePath("movie", "", "recent", 0, 60, 3)).toBe("/items?kind=movie&sort=recent&offset=0&limit=60&library=3");
  });
});

describe("MediaGrid", () => {
  it("shows posters with title and year, linking to the detail page", async () => {
    routes[first] = () => [200, { items: [item(7, { title: "Dune", year: 2021, poster: "/api/v1/images/p1" })], total: 1, counts }];
    start();
    const link = await screen.findByRole("link", { name: /Dune/ });
    expect(link.getAttribute("href")).toBe("/admin/titles/7");
    expect(link.querySelector("img")?.getAttribute("src")).toBe("/api/v1/images/p1?w=300");
    expect(screen.getByText("Dune")).toBeTruthy();
    expect(screen.getByText("2021")).toBeTruthy();
  });

  it("shows a fallback tile and a badge for an unrecognized item without poster", async () => {
    routes[first] = () => [200, { items: [item(8, { title: "film 2019 final", year: null, status: "unrecognized" })], total: 1, counts }];
    start();
    const link = await screen.findByRole("link", { name: /film 2019 final/ });
    expect(link.querySelector("img")).toBeNull();
    expect(link.querySelector(".media-poster-file")?.textContent).toBe("8.mkv");
    expect(link.querySelector(".media-poster-sub")?.textContent).toBe("Not recognized");
    expect(within(link).getAllByText("Not recognized")).toHaveLength(2);
  });

  it("shows the episode count for series", async () => {
    routes["GET /items?kind=series&sort=recent&offset=0&limit=60"] = () => [200, { items: [item(9, { kind: "series", episodeCount: 1 }), item(10, { kind: "series", episodeCount: 12 })], total: 2, counts }];
    routes["GET /libraries"] = () => [200, [lib(3, "series", "/media/series")]];
    start("/admin/series");
    expect(await screen.findByText(/· 1 episode$/)).toBeTruthy();
    expect(screen.getByText(/· 12 episodes$/)).toBeTruthy();
  });

  it("searches after typing stops", async () => {
    routes["GET /items?kind=movie&sort=recent&offset=0&limit=60&q=dune"] = () => [200, { items: [item(7, { title: "Dune" })], total: 1, counts }];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.type(screen.getByRole("searchbox", { name: "Search movies" }), "dune");
    await waitFor(() => expect(calls.filter((c) => c.includes("q=dune")).length).toBe(1));
    expect(calls.filter((c) => c.includes("&q="))).toEqual(["GET /items?kind=movie&sort=recent&offset=0&limit=60&q=dune"]);
    expect(await screen.findByRole("link", { name: /Dune/ })).toBeTruthy();
  });

  it("changes the sort", async () => {
    routes["GET /items?kind=movie&sort=title&offset=0&limit=60"] = () => [200, { items: [item(5, { title: "Alien" })], total: 1, counts }];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Sort" }), "Title");
    expect(await screen.findByRole("link", { name: /Alien/ })).toBeTruthy();
    expect(calls).toContain("GET /items?kind=movie&sort=title&offset=0&limit=60");
  });

  it("offers a library filter only with more than one library of the kind", async () => {
    routes["GET /libraries"] = () => [200, [lib(3, "movies", "/media/films"), lib(4, "movies", "/media/kids"), lib(5, "series", "/media/tv")]];
    routes["GET /items?kind=movie&sort=recent&offset=0&limit=60&library=4"] = () => [200, { items: [item(6, { title: "Kid film" })], total: 1, counts }];
    start();
    const select = await screen.findByRole("combobox", { name: "Library" });
    await userEvent.selectOptions(select, "Movies (kids)");
    expect(await screen.findByRole("link", { name: /Kid film/ })).toBeTruthy();
  });

  it("loads the next page", async () => {
    routes[first] = () => [200, { items: Array.from({ length: 60 }, (_, i) => item(i + 100)).concat(item(7)).slice(-60), total: 61, counts }];
    routes["GET /items?kind=movie&sort=recent&offset=60&limit=60"] = () => [200, { items: [item(70, { title: "Page two" })], total: 61, counts }];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByRole("link", { name: /Page two/ })).toBeTruthy();
    expect(screen.getByRole("link", { name: /Film 7/ })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Load more" })).toBeNull();
  });

  it("opens Edit title from the options menu without navigating", async () => {
    routes["GET /tmdb/search?kind=movie&q=Film%207&year=2007&item=7"] = () => [200, []];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.click(screen.getByRole("button", { name: "Options for Film 7" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Edit title" }));
    expect(await screen.findByRole("dialog")).toBeTruthy();
    expect(window.location.pathname).toBe("/admin/movies");
  });

  it("scans one title from the options menu and patches it into the list", async () => {
    routes["POST /items/7/scan"] = () => [200, { added: 0, updated: 0, removed: 0, problems: 0, gone: false }];
    routes["GET /items/7"] = () => [200, { ...item(7, { title: "Film 7 (rescanned)" }), files: [], seasons: [] }];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.click(screen.getByRole("button", { name: "Options for Film 7" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Scan title" }));
    expect((await screen.findByRole("status")).textContent).toBe("Film 7 scanned: nothing changed");
    expect(await screen.findByRole("link", { name: /Film 7 \(rescanned\)/ })).toBeTruthy();
  });

  it("shows the current poster in Edit title until a result is picked", async () => {
    routes[first] = () => [200, { items: [item(7, { poster: "/api/v1/images/p7" })], total: 1, counts }];
    routes["GET /tmdb/search?kind=movie&q=Film%207&year=2007&item=7"] = () => [200, []];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.click(screen.getByRole("button", { name: "Options for Film 7" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Edit title" }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog.querySelector(".title-head .poster img")?.getAttribute("src")).toBe("/api/v1/images/p7?w=120");
  });

  it("pre-fills the TMDB search of an unrecognized item with its suggestion", async () => {
    routes[first] = () => [
      200,
      { items: [item(8, { title: "Some.Movie.2019.1080p", year: null, status: "unrecognized", suggestedQuery: "Some Movie", suggestedYear: 2019 })], total: 1, counts },
    ];
    routes["GET /tmdb/search?kind=movie&q=Some%20Movie&year=2019&item=8"] = () => [200, []];
    start();
    await screen.findByRole("link", { name: /Some.Movie.2019.1080p/ });
    await userEvent.click(screen.getByRole("button", { name: "Options for Some.Movie.2019.1080p" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Edit title" }));
    await waitFor(() => expect(calls).toContain("GET /tmdb/search?kind=movie&q=Some%20Movie&year=2019&item=8"));
    expect((screen.getByRole("dialog").querySelector("input[type=search], input") as HTMLInputElement).value).toBe("Some Movie");
  });

  it("drops a movie that became a version of another one and refreshes that one", async () => {
    routes[first] = () => [200, { items: [item(7), item(5)], total: 2, counts }];
    routes["GET /tmdb/search?kind=movie&q=Film%207&year=2007&item=7"] = () => [
      200,
      [{ tmdbId: 5, title: "Film 5", year: 2005, overview: "", posterUrl: null, inLibrary: { itemId: 5, title: "Film 5", year: 2005 } }],
    ];
    routes["POST /items/7/assign"] = () => [200, { itemId: 5 }];
    routes["GET /items/5"] = () => [200, { ...item(5, { title: "Film 5 merged" }), overview: "", poster: "", backdrop: "" }];
    routes["GET /items?kind=movie&sort=recent&offset=0&limit=1"] = () => [200, { items: [], total: 1, counts }];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.click(screen.getByRole("button", { name: "Options for Film 7" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Edit title" }));
    const dialog = await screen.findByRole("dialog");
    await userEvent.click(await within(dialog).findByRole("button", { name: /Film 5/ }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await userEvent.click(within(await screen.findByRole("dialog", { name: "Extra version" })).getByRole("button", { name: "Continue" }));
    await waitFor(() => expect(screen.queryByRole("link", { name: /Film 7/ })).toBeNull());
    expect(await screen.findByRole("link", { name: /Film 5 merged/ })).toBeTruthy();
    expect(screen.getByText("1 of 1")).toBeTruthy();
  });

  it("patches an edited item in place without resetting the list", async () => {
    routes[first] = () => [200, { items: Array.from({ length: 60 }, (_, i) => item(i + 100)).concat(item(7)).slice(-60), total: 61, counts }];
    routes["GET /items?kind=movie&sort=recent&offset=60&limit=60"] = () => [200, { items: [item(70, { title: "Page two" })], total: 61, counts }];
    routes["GET /tmdb/search?kind=movie&q=Film%207&year=2007&item=7"] = () => [200, []];
    routes["PUT /items/7/rating"] = () => [200, item(7)];
    routes["GET /items/7"] = () => [200, { ...item(7, { title: "Renamed" }), overview: "", poster: "", backdrop: "" }];
    routes["GET /items?kind=movie&sort=recent&offset=0&limit=1"] = () => [200, { items: [], total: 61, counts: { ...counts, unrated: 4 } }];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    await screen.findByRole("link", { name: /Page two/ });
    await userEvent.click(screen.getByRole("button", { name: "Options for Film 7" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Edit title" }));
    await screen.findByRole("dialog");
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Age rating" }), "12 years");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByRole("link", { name: /Renamed/ })).toBeTruthy();
    // The loaded second page is still there and the list was not fetched again.
    expect(screen.getByRole("link", { name: /Page two/ })).toBeTruthy();
    expect(calls.filter((c) => c === first)).toHaveLength(1);
    // The chip counts were refreshed.
    expect(await screen.findByRole("button", { name: "Without age rating 4" })).toBeTruthy();
  });

  it("starts a library scan from the options menu", async () => {
    routes["POST /libraries/3/scan"] = () => [204];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.click(screen.getByRole("button", { name: "Options for Film 7" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Scan library" }));
    await waitFor(() => expect(calls).toContain("POST /libraries/3/scan"));
    expect(await screen.findByText("Scanning Movies")).toBeTruthy();
    expect(window.location.pathname).toBe("/admin/movies");
  });

  it("shows the empty state and the no-results state", async () => {
    routes[first] = () => [200, { items: [], total: 0, counts }];
    routes["GET /items?kind=movie&sort=recent&offset=0&limit=60&q=zzz"] = () => [200, { items: [], total: 0, counts }];
    start();
    expect(await screen.findByText("No movies yet. Add a library to get started.")).toBeTruthy();
    fireEvent.input(screen.getByRole("searchbox", { name: "Search movies" }), { target: { value: "zzz" } });
    expect(await screen.findByText("Nothing matches “zzz”.")).toBeTruthy();
  });
});

describe("MediaGrid, more", () => {
  it("keeps search, sort and library in the URL and restores them", async () => {
    routes["GET /libraries"] = () => [200, [lib(3, "movies", "/media/films"), lib(4, "movies", "/media/kids")]];
    routes["GET /items?kind=movie&sort=title&offset=0&limit=60&library=4&q=dune"] = () => [200, { items: [item(6, { title: "Dune kids" })], total: 1, counts }];
    start("/admin/movies?q=dune&sort=title&library=4");
    expect(await screen.findByRole("link", { name: /Dune kids/ })).toBeTruthy();
    expect((screen.getByRole("searchbox", { name: "Search movies" }) as HTMLInputElement).value).toBe("dune");
    expect((screen.getByRole("combobox", { name: "Sort" }) as HTMLSelectElement).value).toBe("title");
    expect((screen.getByRole("combobox", { name: "Library" }) as HTMLSelectElement).value).toBe("4");
  });

  it("writes a changed sort to the URL", async () => {
    routes["GET /items?kind=movie&sort=year&offset=0&limit=60"] = () => [200, { items: [item(5, { title: "Alien" })], total: 1, counts }];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Sort" }), "Year");
    await screen.findByRole("link", { name: /Alien/ });
    expect(window.location.search).toBe("?sort=year");
  });

  it("says nothing matches the filters when a library filter has no titles", async () => {
    routes["GET /libraries"] = () => [200, [lib(3, "movies", "/media/films"), lib(4, "movies", "/media/kids")]];
    routes["GET /items?kind=movie&sort=recent&offset=0&limit=60&library=4"] = () => [200, { items: [], total: 0, counts }];
    start("/admin/movies?library=4");
    expect(await screen.findByText("Nothing matches these filters.")).toBeTruthy();
  });

  it("includes the not-recognized badge in the link's name", async () => {
    routes[first] = () => [200, { items: [item(8, { title: "raw name", year: null, status: "unrecognized" })], total: 1, counts }];
    start();
    expect(await screen.findByRole("link", { name: /raw name.*Not recognized/ })).toBeTruthy();
  });
});

describe("MediaGrid page shell", () => {
  it("shows counts on the filter chips and filters", async () => {
    routes[first] = () => [200, { items: [item(7)], total: 412, counts: { all: 412, unrecognized: 3, unrated: 5, kindTotal: 412 } }];
    routes["GET /items?kind=movie&sort=recent&offset=0&limit=60&filter=unrecognized"] = () => [
      200,
      { items: [item(8, { title: "raw", status: "unrecognized" })], total: 3, counts: { all: 412, unrecognized: 3, unrated: 5, kindTotal: 412 } },
    ];
    start();
    const all = await screen.findByRole("button", { name: "All 412" });
    expect(all.getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByRole("button", { name: "Without age rating 5" })).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Not recognized 3" }));
    expect(await screen.findByRole("link", { name: /raw/ })).toBeTruthy();
    expect(calls).toContain("GET /items?kind=movie&sort=recent&offset=0&limit=60&filter=unrecognized");
    expect(window.location.search).toBe("?filter=unrecognized");
    expect(screen.getByRole("button", { name: "Not recognized 3" }).getAttribute("aria-pressed")).toBe("true");
  });

  it("offers a filter for titles without subtitles in the first wanted language", async () => {
    routes[first] = () => [200, { items: [item(7)], total: 5, counts: { all: 5, unrecognized: 0, unrated: 0, kindTotal: 5, noSubs: 2 }, subtitleLanguages: ["nl", "en"] }];
    routes["GET /items?kind=movie&sort=recent&offset=0&limit=60&filter=nosubs"] = () => [
      200,
      { items: [item(9, { title: "Stil" })], total: 2, counts: { all: 5, unrecognized: 0, unrated: 0, kindTotal: 5, noSubs: 2 }, subtitleLanguages: ["nl", "en"] },
    ];
    start();
    await userEvent.click(await screen.findByRole("button", { name: "Without NL subtitles 2" }));
    expect(await screen.findByRole("link", { name: /Stil/ })).toBeTruthy();
    expect(window.location.search).toBe("?filter=nosubs");
    setLang("nl");
    expect(await screen.findByRole("button", { name: "Zonder NL-ondertitels 2" })).toBeTruthy();
  });

  it("has no subtitle filter when no language is wanted", async () => {
    routes[first] = () => [200, { items: [item(7)], total: 1, counts, subtitleLanguages: [] }];
    start();
    await screen.findByRole("button", { name: "All 1" });
    expect(screen.queryByRole("button", { name: /subtitles/ })).toBeNull();
  });

  it("shows the library count line", async () => {
    routes[first] = () => [200, { items: [item(7)], total: 412, counts: { all: 3, unrecognized: 0, unrated: 0, kindTotal: 412 } }];
    routes["GET /libraries"] = () => [200, [lib(3, "movies", "/media/films"), lib(4, "movies", "/media/kids"), lib(5, "series", "/media/tv")]];
    start();
    // The header counts the whole kind, whatever the search or filter (all: 3 here).
    expect(await screen.findByText("412 movies · 2 libraries")).toBeTruthy();
  });

  it("pluralises one library", async () => {
    routes["GET /libraries"] = () => [200, [lib(3, "movies", "/media/films")]];
    start();
    expect(await screen.findByText("1 movie · 1 library")).toBeTruthy();
  });

  it("searches with a placeholder per kind", async () => {
    start();
    expect((await screen.findByPlaceholderText("Search movies")).getAttribute("type")).toBe("search");
  });

  it("defaults to the list view", async () => {
    localStorage.clear();
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    expect(screen.getByRole("button", { name: "List" }).getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByRole("button", { name: "Grid" }).getAttribute("aria-pressed")).toBe("false");
  });

  it("switches to the grid and keeps it in the URL", async () => {
    localStorage.clear();
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.click(screen.getByRole("button", { name: "Grid" }));
    expect(screen.getByRole("button", { name: "Grid" }).getAttribute("aria-pressed")).toBe("true");
    expect(window.location.search).toBe("?view=grid");
    expect(localStorage.getItem("yomi.admin.mediaView")).toBe("grid");
  });

  it("remembers the last view", async () => {
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    expect(screen.getByRole("button", { name: "Grid" }).getAttribute("aria-pressed")).toBe("true");
    cleanup();
    start("/admin/movies?view=list");
    await screen.findByRole("link", { name: /Film 7/ });
    expect(screen.getByRole("button", { name: "List" }).getAttribute("aria-pressed")).toBe("true");
  });

  it("shows year and quality under a poster", async () => {
    routes[first] = () => [200, { items: [item(7, { year: 2021, quality: { width: 3840, height: 2160, hdr: "hdr10" } })], total: 1, counts }];
    start();
    expect(await screen.findByText("2021 · 4K · HDR10")).toBeTruthy();
  });
});

describe("MediaGrid infinite scroll", () => {
  let observers: { cb: IntersectionObserverCallback; observe: () => void }[];
  beforeEach(() => {
    observers = [];
    class FakeIO {
      disconnected = false;
      constructor(public cb: IntersectionObserverCallback) {}
      observe(el: Element) {
        // A sentinel that stays in view reports itself on every observe.
        queueMicrotask(() => !this.disconnected && this.cb([{ isIntersecting: true, target: el } as IntersectionObserverEntry], this as unknown as IntersectionObserver));
        observers.push({ cb: this.cb, observe: () => {} });
      }
      unobserve() {}
      disconnect() {
        this.disconnected = true;
      }
    }
    vi.stubGlobal("IntersectionObserver", FakeIO);
  });

  it("keeps loading while the sentinel stays in view, until the total is reached", async () => {
    const page = (offset: number, n: number) => ({ items: Array.from({ length: n }, (_, i) => item(offset + i + 1, { title: `T${offset + i + 1}` })), total: 150, counts });
    routes[first] = () => [200, page(0, 60)];
    routes["GET /items?kind=movie&sort=recent&offset=60&limit=60"] = () => [200, page(60, 60)];
    routes["GET /items?kind=movie&sort=recent&offset=120&limit=60"] = () => [200, page(120, 30)];
    start();
    // 150 tiles: role queries are slow in jsdom, more so on a busy machine.
    expect(await screen.findByRole("link", { name: /T150/ }, { timeout: 20_000 })).toBeTruthy();
    expect(calls.filter((c) => c.includes("offset=")).length).toBe(3);
    expect(screen.queryByRole("button", { name: "Load more" })).toBeNull();
  }, 30_000);
});

describe("titleScanText", () => {
  it("lists what changed, or says nothing did or the title is gone", () => {
    expect(titleScanText("Dune", { added: 1, updated: 0, removed: 2, problems: 1, gone: false })).toBe("Dune scanned: 1 new, 2 removed, 1 with a problem");
    expect(titleScanText("Dune", { added: 0, updated: 0, removed: 0, problems: 0, gone: false })).toBe("Dune scanned: nothing changed");
    expect(titleScanText("Dune", { added: 0, updated: 0, removed: 1, problems: 0, gone: true })).toBe("Dune was removed: its files are gone");
  });
});
