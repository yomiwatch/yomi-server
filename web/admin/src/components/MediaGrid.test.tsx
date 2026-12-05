import { cleanup, fireEvent, render, screen, waitFor } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { BrowseItem, Library } from "../api/types";
import { forgetServerInfo } from "../auth";
import { setLang } from "../i18n";
import { forgetQueries } from "../queries";
import { browsePath } from "./MediaGrid";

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

const first = "GET /items?kind=movie&sort=recent&offset=0&limit=60";

beforeEach(() => {
  calls = [];
  forgetQueries();
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }],
    "GET /settings": () => [200, { serverName: "Home server", customUrl: "", onboardingDone: true }],
    "GET /status": () => [200, { ok: true, problems: [], version: "1", counts: { movies: 1, series: 0, episodes: 0 }, watching: [], hardware: { kind: "cpu", h264: true, hevc: true, speed4K: 0, mode: "auto" }, connect: null, scans: [], enrichment: { running: false, done: 0, total: 0 } }],
    "GET /libraries": () => [200, [lib(3, "movies", "/media/films")]],
    [first]: () => [200, { items: [item(7)], total: 1 }],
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
    routes[first] = () => [200, { items: [item(7, { title: "Dune", year: 2021, poster: "/api/v1/images/p1" })], total: 1 }];
    start();
    const link = await screen.findByRole("link", { name: /Dune/ });
    expect(link.getAttribute("href")).toBe("/admin/titles/7");
    expect(link.querySelector("img")?.getAttribute("src")).toBe("/api/v1/images/p1?w=300");
    expect(screen.getByText("Dune")).toBeTruthy();
    expect(screen.getByText("2021")).toBeTruthy();
  });

  it("shows a fallback tile and a badge for an unrecognized item without poster", async () => {
    routes[first] = () => [200, { items: [item(8, { title: "film 2019 final", year: null, status: "unrecognized" })], total: 1 }];
    start();
    const link = await screen.findByRole("link", { name: /film 2019 final/ });
    expect(link.querySelector("img")).toBeNull();
    expect(link.querySelector(".poster-fallback")?.textContent).toBe("film 2019 final");
    expect(screen.getByText("Not recognized")).toBeTruthy();
  });

  it("shows the episode count for series", async () => {
    routes["GET /items?kind=series&sort=recent&offset=0&limit=60"] = () => [200, { items: [item(9, { kind: "series", episodeCount: 1 }), item(10, { kind: "series", episodeCount: 12 })], total: 2 }];
    routes["GET /libraries"] = () => [200, [lib(3, "series", "/media/series")]];
    start("/admin/series");
    expect(await screen.findByText("1 episode")).toBeTruthy();
    expect(screen.getByText("12 episodes")).toBeTruthy();
  });

  it("searches after typing stops", async () => {
    routes["GET /items?kind=movie&sort=recent&offset=0&limit=60&q=dune"] = () => [200, { items: [item(7, { title: "Dune" })], total: 1 }];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.type(screen.getByRole("searchbox", { name: "Search titles" }), "dune");
    await waitFor(() => expect(calls.filter((c) => c.includes("q=dune")).length).toBe(1));
    expect(calls.filter((c) => c.includes("&q="))).toEqual(["GET /items?kind=movie&sort=recent&offset=0&limit=60&q=dune"]);
    expect(await screen.findByRole("link", { name: /Dune/ })).toBeTruthy();
  });

  it("changes the sort", async () => {
    routes["GET /items?kind=movie&sort=title&offset=0&limit=60"] = () => [200, { items: [item(5, { title: "Alien" })], total: 1 }];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Sort" }), "Title");
    expect(await screen.findByRole("link", { name: /Alien/ })).toBeTruthy();
    expect(calls).toContain("GET /items?kind=movie&sort=title&offset=0&limit=60");
  });

  it("offers a library filter only with more than one library of the kind", async () => {
    routes["GET /libraries"] = () => [200, [lib(3, "movies", "/media/films"), lib(4, "movies", "/media/kids"), lib(5, "series", "/media/tv")]];
    routes["GET /items?kind=movie&sort=recent&offset=0&limit=60&library=4"] = () => [200, { items: [item(6, { title: "Kid film" })], total: 1 }];
    start();
    const select = await screen.findByRole("combobox", { name: "Library" });
    await userEvent.selectOptions(select, "Movies (kids)");
    expect(await screen.findByRole("link", { name: /Kid film/ })).toBeTruthy();
  });

  it("loads the next page", async () => {
    routes[first] = () => [200, { items: Array.from({ length: 60 }, (_, i) => item(i + 100)).concat(item(7)).slice(-60), total: 61 }];
    routes["GET /items?kind=movie&sort=recent&offset=60&limit=60"] = () => [200, { items: [item(70, { title: "Page two" })], total: 61 }];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByRole("link", { name: /Page two/ })).toBeTruthy();
    expect(screen.getByRole("link", { name: /Film 7/ })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Load more" })).toBeNull();
  });

  it("opens Edit title from the options menu without navigating", async () => {
    routes["GET /items/7"] = () => [200, { ...item(7), suggestedQuery: "Film 7", suggestedYear: 2007 }];
    routes["GET /tmdb/search?kind=movie&q=Film%207&year=2007"] = () => [200, []];
    start();
    await screen.findByRole("link", { name: /Film 7/ });
    await userEvent.click(screen.getByRole("button", { name: "Options for Film 7" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Edit title" }));
    expect(await screen.findByRole("dialog")).toBeTruthy();
    expect(window.location.pathname).toBe("/admin/movies");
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
    routes[first] = () => [200, { items: [], total: 0 }];
    routes["GET /items?kind=movie&sort=recent&offset=0&limit=60&q=zzz"] = () => [200, { items: [], total: 0 }];
    start();
    expect(await screen.findByText("No movies yet. Add a library to get started.")).toBeTruthy();
    fireEvent.input(screen.getByRole("searchbox", { name: "Search titles" }), { target: { value: "zzz" } });
    expect(await screen.findByText("Nothing matches “zzz”.")).toBeTruthy();
  });
});
