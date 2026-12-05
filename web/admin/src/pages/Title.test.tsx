import { cleanup, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { TitleDetail, TitleEpisode, TitleFile } from "../api/types";
import { forgetServerInfo } from "../auth";
import { setLang, t } from "../i18n";
import { forgetQueries } from "../queries";

type Reply = [number, unknown?];

let routes: Record<string, (body: unknown) => Reply | Promise<Reply>>;
let calls: string[];

function file(id: number, over: Partial<TitleFile> = {}): TitleFile {
  return {
    id,
    path: `/media/films/f${id}.mkv`,
    size: 4.2 * 1024 ** 3,
    playable: false,
    problem: "",
    durationS: 6720,
    video: { width: 3840, height: 2160, hdr: "HDR10" },
    audio: [{ index: 1, codec: "eac3", language: "eng", channels: 6, default: true }],
    subtitles: [
      { index: 2, codec: "subrip", language: "eng", image: false, default: false, forced: false },
      { index: 3, codec: "hdmv_pgs_subtitle", language: "nld", image: true, default: false, forced: false },
    ],
    ...over,
  };
}

function detail(over: Partial<TitleDetail> = {}): TitleDetail {
  return {
    id: 7,
    kind: "movie",
    title: "Dune",
    year: 2021,
    libraryId: 3,
    path: "/media/films/f1.mkv",
    tmdbId: 1,
    rating: 12,
    ratingSource: "tmdb",
    status: "ok",
    overview: "Sand.",
    poster: "/api/v1/images/p1",
    backdrop: "/api/v1/images/b1",
    ...over,
  };
}

function ep(id: number, n: number | null, files: TitleFile[] = [file(id * 10, { playable: true })]): TitleEpisode {
  return { id, episode: n, title: `Ep ${id}`, still: "", status: "ok", files };
}

beforeEach(() => {
  calls = [];
  forgetQueries();
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }],
    "GET /settings": () => [200, { serverName: "Home server", customUrl: "", onboardingDone: true }],
    "GET /status": () => [200, { ok: true, problems: [], version: "1", counts: { movies: 1, series: 0, episodes: 0 }, watching: [], hardware: { kind: "cpu", h264: true, hevc: true, speed4K: 0, mode: "auto" }, connect: null, scans: [], enrichment: { running: false, done: 0, total: 0 } }],
    "GET /libraries": () => [200, []],
    "GET /rating-systems": () => [200, []],
    "GET /items/7": () => [200, detail({ files: [file(1), file(2, { playable: true })] })],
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

function start(path = "/admin/titles/7") {
  window.history.replaceState(null, "", path);
  render(() => <App />);
}

describe("Title", () => {
  it("shows a movie's header and files", async () => {
    start();
    expect(await screen.findByRole("heading", { level: 1, name: "Dune" })).toBeTruthy();
    expect(document.querySelector('img[src="/api/v1/images/b1?w=1280"]')).toBeTruthy();
    expect(document.querySelector('img[src="/api/v1/images/p1?w=300"]')).toBeTruthy();
    expect(screen.getAllByText(/2160p HDR10/)).toHaveLength(2);
    expect(screen.getAllByText(t("title.playable"))).toHaveLength(1);
    const second = screen.getByText("/media/films/f2.mkv").closest("li")!;
    expect(within(second).getByText(t("title.playable"))).toBeTruthy();
    expect(within(second).getByText("English · E-AC-3 5.1")).toBeTruthy();
    expect(within(second).getByText("Dutch · PGS (image)")).toBeTruthy();
    expect(within(second).getByText(/4\.2 GB/)).toBeTruthy();
  });

  it("shows a problem file without tracks", async () => {
    routes["GET /items/7"] = () => [200, detail({ files: [file(1, { problem: "no video stream", video: null, audio: [], subtitles: [] })] })];
    start();
    expect(await screen.findByText("File cannot be played: no video stream")).toBeTruthy();
    expect(screen.queryByText(t("title.audio"))).toBeNull();
  });

  it("shows a series with seasons in order and specials last", async () => {
    routes["GET /items/7"] = () =>
      [200, detail({ kind: "series", seasons: [
        { id: 1, season: 1, episodes: [ep(1, 1), ep(2, 2)] },
        { id: 2, season: 2, episodes: [ep(3, 1)] },
        { id: 3, season: 0, episodes: [ep(4, null)] },
      ] })];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    const sections = [...document.querySelectorAll<HTMLDetailsElement>("details.title-season")];
    expect(sections.map((s) => s.querySelector("summary")!.textContent)).toEqual(["Season 1 · 2 episodes", "Season 2 · 1 episode", "Specials · 1 episode"]);
    expect(sections.map((s) => s.open)).toEqual([true, false, false]);
    expect(screen.getByRole("link", { name: "All series" })).toBeTruthy();
  });

  it("lists subtitle languages per episode", async () => {
    routes["GET /items/7"] = () =>
      [200, detail({ kind: "series", seasons: [{ id: 1, season: 1, episodes: [ep(1, 1), ep(2, 2, [file(20, { playable: true, subtitles: [] })])] }] })];
    start();
    expect(await screen.findByText("E01 Ep 1")).toBeTruthy();
    expect(screen.getByText("EN, NL")).toBeTruthy();
    expect(screen.getByText("–")).toBeTruthy();
  });

  it("shows not found with a link back", async () => {
    routes["GET /items/7"] = () => [404, { error: "gone", code: "item_not_found" }];
    start();
    expect(await screen.findByText(t("title.notFound"))).toBeTruthy();
    expect(screen.getByRole("link", { name: "All movies" }).getAttribute("href")).toBe("/admin/movies");
  });

  it("shows a retry for other errors", async () => {
    routes["GET /items/7"] = () => [500, { error: "boom", code: "internal" }];
    start();
    expect(await screen.findByRole("button", { name: "Try again" })).toBeTruthy();
  });

  it("opens Edit title from the header menu and reloads after a change", async () => {
    routes["GET /tmdb/search?kind=movie&q=Dune&year=2021"] = () => [200, []];
    routes["PUT /items/7/rating"] = () => [200, detail({ rating: 16 })];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.click(screen.getByRole("button", { name: "Options for Dune" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Edit title" }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toBeTruthy();
    const before = calls.filter((c) => c === "GET /items/7").length;
    await userEvent.selectOptions(within(dialog).getByRole("combobox", { name: /rating/i }), "16");
    await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.filter((c) => c === "GET /items/7").length).toBeGreaterThan(before));
  });

  it("starts a library scan from the header menu", async () => {
    routes["POST /libraries/3/scan"] = () => [204];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.click(screen.getByRole("button", { name: "Options for Dune" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Scan library" }));
    await waitFor(() => expect(calls).toContain("POST /libraries/3/scan"));
  });
});
