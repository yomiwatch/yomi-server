import { cleanup, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { SubtitleFile, TitleDetail, TitleEpisode, TitleFile } from "../api/types";
import { forgetServerInfo } from "../auth";
import { setLang } from "../i18n";
import { forgetQueries } from "../queries";
import { subtitlePoll } from "../subtitleActions";

type Reply = [number, unknown?];
let routes: Record<string, (body: unknown) => Reply | Promise<Reply>>;
let calls: string[];

const sub = (id: number, over: Partial<SubtitleFile> = {}): SubtitleFile => ({
  id, language: "nl", forced: false, kind: "download", status: "in_sync", correction: null, score: 0.97, ...over,
});

function file(id: number, over: Partial<TitleFile> = {}): TitleFile {
  return {
    id, path: `/media/films/f${id}.mkv`, size: 1024 ** 3, playable: true, problem: "", durationS: 9064, videoCodec: "hevc", container: "matroska",
    video: { width: 1920, height: 1080 }, audio: [],
    subtitles: [{ index: 2, codec: "subrip", language: "en", image: false, default: false, forced: false }],
    subtitleFiles: [], subtitleJobs: [],
    ...over,
  };
}

function detail(over: Partial<TitleDetail> = {}): TitleDetail {
  return {
    id: 7, kind: "movie", title: "Dune", year: 2021, libraryId: 3, path: "/media/films/f1.mkv", tmdbId: 1, rating: null, ratingSource: null,
    status: "ok", overview: "", poster: "", backdrop: "", libraryName: "films", addedAt: 1_800_000_000, durationS: 9064,
    subtitleLanguages: ["nl", "en"], subtitleStatus: { nl: "ok", en: "ok" }, files: [file(1)], ...over,
  };
}

const ep = (id: number, n: number, f: TitleFile): TitleEpisode => ({
  id, episode: n, title: `Ep ${id}`, still: "", status: "ok", files: [f], durationS: 3600, addedAt: 1_800_000_000, subtitleStatus: { nl: "pending", en: "ok" },
});

beforeEach(() => {
  subtitlePoll.ms = 5;
  subtitlePoll.graceTries = 2;
  subtitlePoll.maxTries = 80;
  calls = [];
  forgetQueries();
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }],
    "GET /settings": () => [200, { serverName: "Home server", customUrl: "", onboardingDone: true }],
    "GET /status": () => [200, { ok: true, problems: [], version: "1", counts: { movies: 1, series: 0, episodes: 0 }, watching: [], hardware: { kind: "cpu", h264: true, hevc: true, speed4K: 0, mode: "auto" }, connect: null, scans: [], enrichment: { running: false, done: 0, total: 0 } }],
    "GET /libraries": () => [200, []],
    "GET /rating-systems": () => [200, []],
    "GET /subtitles/status": () => [200, { enabled: true, downloadedToday: 0, remaining: 10, nextRun: 0, running: false }],
    "GET /items/7": () => [200, detail()],
  };
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const key = `${init.method ?? "GET"} ${url.replace("/admin/api/v1", "")}`;
    calls.push(key);
    const handler = routes[key];
    const [code, data] = handler ? await handler(undefined) : [404, { error: "not found", code: "not_found" }];
    return new Response(code === 204 || code === 202 ? null : JSON.stringify(data), { status: code, headers: { "Content-Type": "application/json" } });
  });
});

afterEach(() => {
  cleanup();
  forgetServerInfo();
  vi.unstubAllGlobals();
  setLang("en");
  localStorage.clear();
});

function start() {
  window.history.replaceState(null, "", "/admin/titles/7");
  render(() => <App />);
}

describe("subtitles on the movie page", () => {
  it("lists every subtitle with its source and status", async () => {
    routes["GET /items/7"] = () => [
      200,
      detail({
        files: [
          file(1, {
            subtitleFiles: [
              sub(5, { correction: { ratio: 1, offsetMs: 2400 } }),
              sub(6, { kind: "sidecar", language: "en", status: "unchecked" }),
              sub(7, { kind: "corrected", language: "de", correction: { ratio: 25 / 23.976, offsetMs: 1200 } }),
            ],
            subtitleJobs: [{ language: "fr", lastResult: "waiting_for_quota", nextTry: 0 }],
          }),
        ],
        subtitleLanguages: ["nl", "en", "fr"],
      }),
    ];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.setup().click(await screen.findByRole("button", { name: "Show all 4 subtitles" }));
    // The embedded track is in the facts, as in an episode's panel.
    const rows = [...document.querySelectorAll(".title-sub")].map((r) => r.textContent);
    expect(rows).toEqual([
      expect.stringMatching(/Dutch, downloadedsynced, \+2\.4 sTry another/),
      expect.stringMatching(/English, separate filenot checked/),
      expect.stringMatching(/German, correctedsynced, 25→23\.976 and \+1\.2 sTry another/),
      expect.stringContaining("Frenchwaiting for the daily limit"),
    ]);
  });

  it("speaks Dutch", async () => {
    setLang("nl");
    routes["GET /items/7"] = () => [200, detail({ files: [file(1, { subtitleFiles: [sub(5, { status: "rejected" }), sub(6, { kind: "sidecar", status: "unchecked" })] })] })];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    const text = document.querySelector(".title-subs")!.textContent!;
    expect(text).toContain("afgewezen");
    expect(text).toContain("los bestand");
    expect(text).toContain("niet gecontroleerd");
    expect(screen.getByRole("button", { name: "Ondertitels zoeken" })).toBeTruthy();
  });

  it("searches for the movie: the button shows it is busy, then the result shows under it", async () => {
    routes["POST /items/7/subtitles/search"] = () => [202];
    let reads = 0;
    routes["GET /items/7"] = () => {
      reads++;
      const found = reads > 1 ? [sub(9, { language: "nl", status: "in_sync" })] : [];
      return [200, detail({ subtitleStatus: { nl: "none", en: "ok" }, files: [file(1, { subtitleFiles: found })] })];
    };
    start();
    const btn = await screen.findByRole("button", { name: "Search subtitles" });
    await userEvent.click(btn);
    expect(calls).toContain("POST /items/7/subtitles/search");
    await waitFor(() => expect(btn.textContent).toBe("Searching…"));
    expect(btn.querySelector(".spinner")).not.toBeNull();
    const result = await screen.findByText("Found: Dutch.");
    expect(result.closest(".title-hero")).not.toBeNull();
    expect(result.closest("[role=status]")).not.toBeNull();
    expect(btn.textContent).toBe("Search subtitles");
    expect(reads).toBe(2);
    await userEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.queryByText("Found: Dutch.")).toBeNull();
  });

  it("says why nothing was found", async () => {
    routes["POST /items/7/subtitles/search"] = () => [202];
    routes["GET /items/7"] = () => [
      200,
      detail({
        subtitleLanguages: ["nl", "fr"],
        files: [file(1, { subtitleJobs: [{ language: "nl", lastResult: "not_found", nextTry: 0 }, { language: "fr", lastResult: "waiting_for_quota", nextTry: 0 }] })],
      }),
    ];
    start();
    await userEvent.click(await screen.findByRole("button", { name: "Search subtitles" }));
    expect(await screen.findByText("No new subtitles found (Dutch: nothing found; French: waiting for the daily limit).")).toBeTruthy();
  });

  it("waits until a queued job has run before reloading", async () => {
    routes["POST /items/7/subtitles/search"] = () => [202];
    let n = 0;
    routes["GET /subtitles/status"] = () => {
      n++;
      // queued, then running, then idle
      return [200, { enabled: true, downloadedToday: 0, remaining: 1, nextRun: 0, running: n === 3 || n === 4, queued: n === 2 ? 1 : 0 }];
    };
    start();
    await userEvent.click(await screen.findByRole("button", { name: "Search subtitles" }));
    await waitFor(() => expect(calls.filter((c) => c === "GET /items/7").length).toBe(2));
    expect(n).toBeGreaterThanOrEqual(5);
  });

  it("says it is still busy when the worker does not finish", async () => {
    subtitlePoll.maxTries = 3;
    routes["POST /items/7/subtitles/search"] = () => [202];
    routes["GET /subtitles/status"] = () => [200, { enabled: true, downloadedToday: 0, remaining: 1, nextRun: 0, running: true, queued: 2 }];
    start();
    await userEvent.click(await screen.findByRole("button", { name: "Search subtitles" }));
    expect((await screen.findByText(/Still working in the background/)).closest("[role=status]")).not.toBeNull();
  });

  it("keeps the hero button reachable but inert while working", async () => {
    routes["POST /items/7/subtitles/search"] = () => [202];
    routes["GET /subtitles/status"] = () => [200, { enabled: true, downloadedToday: 0, remaining: 1, nextRun: 0, running: true }];
    subtitlePoll.maxTries = 3;
    start();
    const btn = await screen.findByRole("button", { name: "Search subtitles" });
    await userEvent.click(btn);
    await waitFor(() => expect(btn.getAttribute("aria-disabled")).toBe("true"));
    expect(btn.hasAttribute("disabled")).toBe(false);
  });

  it("shows the buttons after subtitles get switched on in another tab", async () => {
    routes["GET /subtitles/status"] = () => [409, { error: "off", code: "subtitles_off" }];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await waitFor(() => expect(calls).toContain("GET /subtitles/status"));
    expect(screen.queryByRole("button", { name: "Search subtitles" })).toBeNull();
    routes["GET /subtitles/status"] = () => [200, { enabled: true, downloadedToday: 0, remaining: 1, nextRun: 0, running: false }];
    window.dispatchEvent(new Event("focus"));
    expect(await screen.findByRole("button", { name: "Search subtitles" })).toBeTruthy();
  });

  it("rejects a downloaded subtitle with Try another", async () => {
    routes["GET /items/7"] = () => [200, detail({ files: [file(1, { subtitleFiles: [sub(5), sub(6, { kind: "sidecar" })] })] })];
    routes["POST /subtitles/5/reject"] = () => [204];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    // Only the downloaded one has the button.
    expect(screen.getAllByRole("button", { name: /Try another/ })).toHaveLength(1);
    await userEvent.click(screen.getByRole("button", { name: "Try another Dutch subtitle" }));
    expect(calls).toContain("POST /subtitles/5/reject");
    await waitFor(() => expect(calls.filter((c) => c === "GET /items/7").length).toBe(2));
  });

  it("hides the actions while subtitles are off", async () => {
    routes["GET /subtitles/status"] = () => [409, { error: "off", code: "subtitles_off" }];
    routes["GET /items/7"] = () => [200, detail({ files: [file(1, { subtitleFiles: [sub(5)] })] })];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await waitFor(() => expect(calls).toContain("GET /subtitles/status"));
    expect(screen.queryByRole("button", { name: "Search subtitles" })).toBeNull();
    expect(screen.queryByRole("button", { name: /Try another/ })).toBeNull();
  });

  it("shows an error when the search cannot start", async () => {
    routes["POST /items/7/subtitles/search"] = () => [409, { error: "off", code: "subtitles_off" }];
    start();
    await userEvent.click(await screen.findByRole("button", { name: "Search subtitles" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByRole("status")).toBeNull();
  });
});

describe("subtitles on the series page", () => {
  function series() {
    routes["GET /items/7"] = () => [
      200,
      detail({
        kind: "series", files: undefined, subtitleStatus: undefined,
        seasons: [{ id: 11, season: 1, episodes: [ep(1, 1, file(10, { subtitleFiles: [sub(5, { kind: "sidecar", status: "unchecked" })] })), ep(2, 2, file(20))] }],
      }),
    ];
  }

  it("shows a chip per wanted language on each episode", async () => {
    series();
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    const first = screen.getByRole("button", { name: /^E1 ?, ?Ep 1/ }).closest("li")!;
    const chips = [...first.querySelectorAll(".media-lang")].map((c) => c.className);
    expect(chips).toEqual(["media-lang media-lang-pending", "media-lang media-lang-ok"]);
  });

  it("searches for an episode, a season and the series", async () => {
    series();
    routes["POST /items/2/subtitles/search"] = () => [202];
    routes["POST /items/11/subtitles/search"] = () => [202];
    routes["POST /items/7/subtitles/search"] = () => [202];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    const li = screen.getByRole("button", { name: /^E2 ?, ?Ep 2/ }).closest("li")!;
    await userEvent.click(within(li).getByRole("button", { name: /Options for E2/ }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Search subtitles" }));
    await waitFor(() => expect(calls).toContain("POST /items/2/subtitles/search"));
    // The result of an episode's search shows under its row.
    const first = await waitFor(() => {
      const r = document.querySelector(".sub-result");
      expect(r).not.toBeNull();
      return r!;
    });
    expect(first.closest(".title-body-seasons")).not.toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Options for this season" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Search subtitles" }));
    await waitFor(() => expect(calls).toContain("POST /items/11/subtitles/search"));
    await waitFor(() => expect(document.querySelector(".sub-result")).not.toBeNull());
    await userEvent.click(screen.getByRole("button", { name: "Search subtitles" }));
    await waitFor(() => expect(calls).toContain("POST /items/7/subtitles/search"));
  });

  it("shows a spinner on the row of the episode it runs for, then the result under that row", async () => {
    series();
    routes["POST /items/2/subtitles/sync"] = () => [202];
    let running = true;
    routes["GET /subtitles/status"] = () => [200, { enabled: true, downloadedToday: 0, remaining: 1, nextRun: 0, running, queued: 0 }];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    const row = (n: number) => screen.getByRole("button", { name: new RegExp(`^E${n} ?, ?Ep ${n}`) }).closest("li")!;
    await userEvent.click(within(row(2)).getByRole("button", { name: /Options for E2/ }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Sync subtitles" }));
    const busy = await within(row(2)).findByText("Syncing…");
    expect(busy.closest("[role=status]")!.querySelector(".spinner")).not.toBeNull();
    expect(within(row(1)).queryByText("Syncing…")).toBeNull();
    running = false;
    await waitFor(() => expect(within(row(2)).getByText(/^No subtitle files to sync/)).toBeTruthy());
    expect(within(row(2)).queryByText("Syncing…")).toBeNull();
    expect(row(1).querySelector(".sub-result")).toBeNull();
  });

  it("shows the spinner on every episode of a searched season", async () => {
    series();
    routes["POST /items/11/subtitles/search"] = () => [202];
    routes["GET /subtitles/status"] = () => [200, { enabled: true, downloadedToday: 0, remaining: 1, nextRun: 0, running: true, queued: 0 }];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.click(screen.getByRole("button", { name: "Options for this season" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Search subtitles" }));
    await waitFor(() => expect(document.querySelectorAll(".title-episode-activity")).toHaveLength(2));
  });

  it("lists the subtitle files of an open episode", async () => {
    series();
    start();
    await userEvent.click(await screen.findByRole("button", { name: /^E1 ?, ?Ep 1/ }));
    expect(document.querySelector(".title-episode-panel .title-sub")!.textContent).toContain("separate filenot checked");
  });
});

describe("syncing subtitles", () => {
  it("syncs a movie from its menu, also without a provider, and says what the check found", async () => {
    routes["GET /subtitles/status"] = () => [200, { enabled: false, downloadedToday: 0, remaining: null, nextRun: 0, running: false, queued: 0 }];
    routes["POST /items/7/subtitles/sync"] = () => [202];
    let reads = 0;
    routes["GET /items/7"] = () => {
      reads++;
      const status = reads > 1 ? "in_sync" : "out_of_sync";
      return [
        200,
        detail({
          files: [
            file(1, {
              subtitleFiles: [
                sub(5, { kind: "sidecar", status }),
                sub(6, { kind: "sidecar", language: "fr", status: "unchecked", checkNote: "no_reference" }),
              ],
            }),
          ],
        }),
      ];
    };
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    expect(screen.queryByRole("button", { name: "Search subtitles" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Options for Dune" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Sync subtitles" }));
    await waitFor(() => expect(calls).toContain("POST /items/7/subtitles/sync"));
    const result = await screen.findByText(/^Checked: Dutch: synced; French: not checked \(/);
    expect(result.closest(".title-files-section")).not.toBeNull();
  });

  it("counts a downloaded subtitle in the result", async () => {
    routes["POST /items/7/subtitles/sync"] = () => [202];
    routes["GET /items/7"] = () => [200, detail({ files: [file(1, { subtitleFiles: [sub(5, { kind: "download", status: "in_sync" })] })] })];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.click(screen.getByRole("button", { name: "Options for Dune" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Sync subtitles" }));
    expect(await screen.findByText(/^Checked: Dutch: synced/)).toBeTruthy();
  });

  it("syncs an episode from its menu; a season has no sync", async () => {
    routes["GET /items/7"] = () => [
      200,
      detail({ kind: "series", files: undefined, subtitleStatus: undefined, seasons: [{ id: 11, season: 1, episodes: [ep(2, 2, file(20))] }] }),
    ];
    routes["POST /items/2/subtitles/sync"] = () => [202];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.click(screen.getByRole("button", { name: "Options for this season" }));
    expect(screen.queryByRole("menuitem", { name: "Sync subtitles" })).toBeNull();
    await userEvent.keyboard("{Escape}");
    const li = screen.getByRole("button", { name: /^E2 ?, ?Ep 2/ }).closest("li")!;
    await userEvent.click(within(li).getByRole("button", { name: /Options for E2/ }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Sync subtitles" }));
    await waitFor(() => expect(calls).toContain("POST /items/2/subtitles/sync"));
    expect(await screen.findByText(/^No subtitle files to sync/)).toBeTruthy();
  });

  it("has no sync without a subtitle worker", async () => {
    routes["GET /subtitles/status"] = () => [409, { error: "off", code: "subtitles_off" }];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.click(screen.getByRole("button", { name: "Options for Dune" }));
    expect(screen.queryByRole("menuitem", { name: "Sync subtitles" })).toBeNull();
  });
});
