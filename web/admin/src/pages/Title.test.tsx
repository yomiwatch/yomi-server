import { cleanup, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { TitleDetail, TitleEpisode, TitleFile } from "../api/types";
import { forgetServerInfo } from "../auth";
import { setLang, t } from "../i18n";
import { forgetQueries } from "../queries";
import { meta } from "../test-meta";

/** The episode name in a row: "E1" (its own element) and the title, read as "E1, Ep 1". */
const episodeName = (text: string) => (_: string, el: Element | null) => !!el && el.classList.contains("title-episode-name") && el.textContent === text;

type Reply = [number, unknown?];

let routes: Record<string, (body: unknown) => Reply | Promise<Reply>>;
let calls: string[];

function file(id: number, over: Partial<TitleFile> = {}): TitleFile {
  return {
    id,
    path: `/media/films/f${id}.mkv`,
    size: 58.2 * 1024 ** 3,
    playable: false,
    problem: "",
    durationS: 9064,
    videoCodec: "hevc",
    container: "matroska,webm",
    video: { width: 3840, height: 2160, hdr: "hdr10" },
    audio: [
      { index: 1, codec: "eac3", language: "eng", channels: 6, default: true },
      { index: 4, codec: "aac", language: "nld", channels: 2, default: false },
    ],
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
    libraryName: "Films 4K",
    addedAt: 1_800_000_000,
    durationS: 9060,
    poster: "/api/v1/images/p1",
    backdrop: "/api/v1/images/b1",
    ...over,
  };
}

function ep(id: number, n: number | null, files: TitleFile[] = [file(id * 10, { playable: true })]): TitleEpisode {
  return { id, episode: n, title: `Ep ${id}`, still: "", status: "ok", files, durationS: 3600, addedAt: 1_800_000_000 };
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
  it("shows a movie's hero", async () => {
    start();
    expect(await screen.findByRole("heading", { level: 1, name: "Dune" })).toBeTruthy();
    expect(document.querySelector('img[src="/api/v1/images/b1?w=1280"]')).toBeTruthy();
    expect(document.querySelector('img[src="/api/v1/images/p1?w=300"]')).toBeTruthy();
    expect(document.querySelector(".title-hero-meta")!.textContent).toBe("Movie, 2021, 2 h 31 min, 12, 4K, HDR10");
    expect([...document.querySelectorAll(".title-hero .badge")].map((b) => b.textContent)).toEqual(["12", "4K", "HDR10"]);
    expect(document.querySelector<HTMLAnchorElement>(".title-back")!.getAttribute("href")).toBe("/admin/movies");
  });

  it("opens the played file and collapses the others", async () => {
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    expect(screen.getByText("2 versions")).toBeTruthy();
    expect(screen.getAllByText(t("title.playable"))).toHaveLength(1);
    expect(screen.getByText("Plays on TV")).toBeTruthy();
    const open = screen.getByText("f2.mkv").closest("li")!;
    expect(within(open).getByText("/media/films/")).toBeTruthy();
    expect(within(open).getByText(meta("3840 × 2160", "HDR10"))).toBeTruthy();
    expect(within(open).getByText("HEVC")).toBeTruthy();
    expect(within(open).getByText("58.2 GB")).toBeTruthy();
    expect(within(open).getByText("E-AC-3 5.1")).toBeTruthy();
    expect(within(open).getAllByText("English").length).toBe(2);
    expect(within(open).getByText(t("title.default"))).toBeTruthy();
    expect(within(open).queryByRole("button", { name: /tracks/ })).toBeNull();

    const closed = screen.getByText("f1.mkv").closest("li")!;
    expect(within(closed).queryByText("E-AC-3 5.1")).toBeNull();
    expect(within(closed).getByText("58.2 GB")).toBeTruthy();
    expect(within(closed).getByText("English, Dutch")).toBeTruthy();
    const toggle = within(closed).getByRole("button", { name: "Show tracks" });
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    await userEvent.click(toggle);
    expect(within(closed).getByRole("button", { name: "Hide tracks" }).getAttribute("aria-expanded")).toBe("true");
    expect(within(closed).getByText("E-AC-3 5.1")).toBeTruthy();
    expect(within(closed).getByText("PGS (image)")).toBeTruthy();
  });

  it("shows a problem file instead of facts and tracks", async () => {
    routes["GET /items/7"] = () => [200, detail({ files: [file(1, { problem: "no video stream", video: null, audio: [], subtitles: [] })] })];
    start();
    expect(await screen.findByText("File cannot be played: no video stream")).toBeTruthy();
    expect(screen.queryByText(t("title.facts.picture"))).toBeNull();
    expect(screen.queryByText(t("title.audio"))).toBeNull();
  });

  it("lists the details of a matched movie", async () => {
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    const details = document.querySelector(".title-details")!;
    expect(within(details as HTMLElement).getByText(meta("Dune (2021)", "TMDB"))).toBeTruthy();
    expect(within(details as HTMLElement).getByRole("link", { name: "TMDB" }).getAttribute("href")).toBe("https://www.themoviedb.org/movie/1");
    expect(within(details as HTMLElement).getByText(meta("12 years", "from TMDB"))).toBeTruthy();
    expect(within(details as HTMLElement).getByText("Films 4K")).toBeTruthy();
    expect(within(details as HTMLElement).getByText("January 15, 2027")).toBeTruthy();
  });

  it("says when a title is not recognized", async () => {
    routes["GET /items/7"] = () => [200, detail({ tmdbId: null, rating: null, ratingSource: null, files: [file(1, { playable: true })] })];
    start();
    expect(await screen.findByText(t("title.notMatched"))).toBeTruthy();
    expect(document.querySelector(".title-details a")).toBeNull();
  });

  function series(over: Partial<TitleDetail> = {}) {
    routes["GET /items/7"] = () => [
      200,
      detail({
        kind: "series",
        files: undefined,
        seasons: [
          { id: 1, season: 1, episodes: [ep(1, 1), ep(2, 2, [file(20, { playable: true, subtitles: [] })])] },
          { id: 3, season: 0, episodes: [ep(4, null)] },
          { id: 2, season: 2, episodes: [ep(3, 1)] },
        ],
        ...over,
      }),
    ];
  }

  it("shows the series hero meta without specials in the counts", async () => {
    series();
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    expect(document.querySelector(".title-hero-meta")!.textContent).toBe("Series, 2021, 2 seasons, 3 episodes, 12");
    expect(document.querySelector(".title-back")!.getAttribute("href")).toBe("/admin/series");
  });

  it("shows season tabs with the first season selected and specials last", async () => {
    series();
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    const tabs = screen.getAllByRole("tab");
    expect(tabs.map((x) => x.textContent)).toEqual(["Season 1", "Season 2", "Specials"]);
    expect(tabs.map((x) => x.getAttribute("aria-selected"))).toEqual(["true", "false", "false"]);
    expect(screen.getByText("2 episodes")).toBeTruthy();
    expect(screen.getByText(episodeName("E1, Ep 1"))).toBeTruthy();
    expect(screen.queryByText(episodeName("E1, Ep 3"))).toBeNull();
  });

  it("switches season with a click and keeps it in the URL", async () => {
    series();
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.click(screen.getByRole("tab", { name: "Season 2" }));
    expect(screen.getByRole("tab", { name: "Season 2" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByText(episodeName("E1, Ep 3"))).toBeTruthy();
    expect(screen.getByText("1 episode")).toBeTruthy();
    expect(window.location.search).toBe("?season=2");
  });

  it("restores the season from the URL", async () => {
    series();
    start("/admin/titles/7?season=0");
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    expect(screen.getByRole("tab", { name: "Specials" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByText("Ep 4")).toBeTruthy();
  });

  it("moves between tabs with the arrow keys", async () => {
    series();
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    screen.getByRole("tab", { name: "Season 1" }).focus();
    await userEvent.keyboard("{ArrowRight}");
    const next = screen.getByRole("tab", { name: "Season 2" });
    expect(next.getAttribute("aria-selected")).toBe("true");
    expect(document.activeElement).toBe(next);
    await userEvent.keyboard("{ArrowLeft}{ArrowLeft}");
    expect(document.activeElement).toBe(screen.getByRole("tab", { name: "Specials" }));
  });

  it("expands an episode row to its file", async () => {
    series();
    start();
    const row = (await screen.findByRole("button", { name: /^E1 ?, Ep 1/ }));
    expect(row.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByText("Plays on TV")).toBeNull();
    await userEvent.click(row);
    expect(row.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("/media/films/f10.mkv")).toBeTruthy();
    expect(screen.getByText("Plays on TV")).toBeTruthy();
    expect(screen.getByText(meta("3840 × 2160", "HDR10"))).toBeTruthy();
    expect(screen.getByText("58.2 GB", { exact: false })).toBeTruthy();
    expect(screen.getByText(meta("English", "E-AC-3 5.1"))).toBeTruthy();
    expect(screen.getByText(meta("Dutch", "AAC 2.0"))).toBeTruthy();
    await userEvent.click(row);
    expect(row.getAttribute("aria-expanded")).toBe("false");
  });

  it("shows a problem episode file as its problem line", async () => {
    series({ seasons: [{ id: 1, season: 1, episodes: [ep(1, 1, [file(10, { problem: "no video stream", video: null })])] }] });
    start();
    await userEvent.click(await screen.findByRole("button", { name: /^E1 ?, Ep 1/ }));
    expect(screen.getByText("File cannot be played: no video stream")).toBeTruthy();
  });

  it("shows episode runtime, quality and subtitle chips; no E without a number", async () => {
    series();
    start("/admin/titles/7?season=0");
    expect(await screen.findByText("Ep 4")).toBeTruthy();
    expect(screen.queryByText(/^E\d/)).toBeNull();
    await userEvent.click(screen.getByRole("tab", { name: "Season 1" }));
    const first = screen.getByRole("button", { name: /^E1 ?, Ep 1/ }).closest("li")!;
    expect(within(first).getByText(/^1 h 0 min|^60 min|^1 h/)).toBeTruthy();
    expect(within(first).getByText("EN").className).toBe("media-lang");
    expect(within(first).getByText("NL").className).toBe("media-lang");
    expect(within(first).getByText("4K").className).toBe("badge");
    expect(within(first).getByText("HDR10").className).toBe("badge");
    const second = screen.getByRole("button", { name: /^E2 ?, Ep 2/ }).closest("li")!;
    expect(within(second).queryByText("EN")).toBeNull();
  });

  it("says so when a series has no episodes yet", async () => {
    series({ seasons: [] });
    start();
    expect(await screen.findByText("No episodes yet.")).toBeTruthy();
  });

  it("offers only Refresh files in the detail menu", async () => {
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.click(screen.getByRole("button", { name: "Options for Dune" }));
    expect(screen.getAllByRole("menuitem").map((m) => m.textContent)).toEqual(["Refresh files"]);
  });

  it("shows a rating of 0 in the details like the hero, not as 0 years", async () => {
    routes["GET /items/7"] = () => [200, detail({ rating: 0, files: [file(1, { playable: true })] })];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    expect(within(document.querySelector(".title-details") as HTMLElement).queryByText(/0 years/)).toBeNull();
  });

  it("shows not found with a link back", async () => {
    routes["GET /items/7"] = () => [404, { error: "gone", code: "item_not_found" }];
    start();
    expect(await screen.findByText(t("title.notFound"))).toBeTruthy();
    expect(document.querySelector(".title-back")!.getAttribute("href")).toBe("/admin/movies");
  });

  it("shows a retry for other errors", async () => {
    routes["GET /items/7"] = () => [500, { error: "boom", code: "internal" }];
    start();
    expect(await screen.findByRole("button", { name: "Try again" })).toBeTruthy();
  });

  it("opens Edit title from the hero button and reloads after a change", async () => {
    routes["PUT /items/7/rating"] = () => [200, detail({ rating: 16 })];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.click(screen.getByRole("button", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog");
    // A matched title opens with its match and a link to TMDB; nothing is searched.
    expect(within(dialog).getByRole("link", { name: "View on TMDB" }).getAttribute("href")).toMatch(/^https:\/\/www\.themoviedb\.org\/movie\/\d+$/);
    expect(within(dialog).queryByRole("search")).toBeNull();
    const before = calls.filter((c) => c === "GET /items/7").length;
    await userEvent.selectOptions(within(dialog).getByRole("combobox", { name: /rating/i }), "16");
    await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.filter((c) => c === "GET /items/7").length).toBeGreaterThan(before));
    expect(calls.some((c) => c.startsWith("GET /tmdb/search"))).toBe(false);
  });

  it("sets a title as not for children in Edit title", async () => {
    routes["GET /items/7"] = () => [200, detail({ kidsOverride: null, kidsByGenre: true })];
    let sent: unknown;
    routes["PUT /items/7/kids"] = (b) => {
      sent = b;
      return [200, detail({ kidsOverride: false, kidsByGenre: true })];
    };
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.click(screen.getByRole("button", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog");
    const select = within(dialog).getByRole("combobox", { name: "For children" }) as HTMLSelectElement;
    expect(select.selectedOptions[0].textContent).toBe("Automatic: yes (a genre for children)");
    await userEvent.selectOptions(select, "no");
    await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toEqual({ kidsOverride: false }));
    expect(calls).not.toContain("PUT /items/7/rating");
  });

  it("goes to the surviving movie when the title became a version of it", async () => {
    routes["GET /tmdb/search?kind=movie&q=Dune&year=2021&item=7"] = () => [
      200,
      [{ tmdbId: 438631, title: "Dune", year: 2021, overview: "", posterUrl: null, inLibrary: { itemId: 5, title: "Dune", year: 2021 } }],
    ];
    routes["POST /items/7/assign"] = () => [200, { itemId: 5 }];
    routes["GET /items/5"] = () => [200, detail({ id: 5, title: "Dune (merged)" })];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.click(screen.getByRole("button", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog");
    await userEvent.click(within(dialog).getByRole("button", { name: "Search for another match" }));
    await waitFor(() => expect(calls).toContain("GET /tmdb/search?kind=movie&q=Dune&year=2021&item=7"));
    await userEvent.click(await within(dialog).findByRole("button", { name: /Dune \(2021\)/ }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await userEvent.click(within(await screen.findByRole("dialog", { name: "Extra version" })).getByRole("button", { name: "Continue" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Dune (merged)" })).toBeTruthy();
    expect(window.location.pathname).toBe("/admin/titles/5");
  });

  it("scans the title from the header menu, says what changed and reloads it", async () => {
    routes["POST /items/7/scan"] = () => [200, { added: 1, updated: 2, removed: 0, problems: 0, gone: false }];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    const reads = () => calls.filter((c) => c === "GET /items/7").length;
    const before = reads();
    await userEvent.click(screen.getByRole("button", { name: "Options for Dune" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Refresh files" }));
    expect((await screen.findByRole("status")).textContent).toBe("Files of Dune refreshed: 1 new, 2 updated");
    await waitFor(() => expect(reads()).toBe(before + 1));
  });

  it("leaves the page when a title scan removed the title", async () => {
    routes["POST /items/7/scan"] = () => [200, { added: 0, updated: 0, removed: 1, problems: 0, gone: true }];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.click(screen.getByRole("button", { name: "Options for Dune" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Refresh files" }));
    await waitFor(() => expect(window.location.pathname).toBe("/admin/movies"));
  });

  it("shows why a title scan could not run", async () => {
    routes["POST /items/7/scan"] = () => [409, { error: "busy", code: "scan_busy" }];
    start();
    await screen.findByRole("heading", { level: 1, name: "Dune" });
    await userEvent.click(screen.getByRole("button", { name: "Options for Dune" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Refresh files" }));
    expect(await screen.findByText("Another library is being scanned. Try again when it's done.")).toBeTruthy();
  });

  describe("episode number", () => {
    // Season 1: E1 (number set by hand) and an unrecognized file without a number.
    function numbered() {
      series({
        seasons: [{ id: 1, season: 1, episodes: [{ ...ep(1, 1), numberSet: true }, ep(5, null)] }],
      });
    }

    async function openMenu(name: RegExp) {
      await userEvent.click(await screen.findByRole("button", { name }));
    }

    async function openDialog() {
      numbered();
      start();
      await openMenu(/^Options for Ep 5$/);
      await userEvent.click(screen.getByRole("menuitem", { name: "Set episode number…" }));
      return screen.findByRole("dialog", { name: "Set episode number" });
    }

    it("offers Set episode number without subtitles, and the file name only for a number set by hand", async () => {
      numbered();
      start();
      await openMenu(/^Options for E1, Ep 1$/);
      expect(screen.getAllByRole("menuitem").map((m) => m.textContent)).toEqual(["Set episode number…", "Use number from file name"]);
      await userEvent.keyboard("{Escape}");
      await openMenu(/^Options for Ep 5$/);
      expect(screen.getAllByRole("menuitem").map((m) => m.textContent)).toEqual(["Set episode number…"]);
    });

    it("tags a number set by hand in its row", async () => {
      numbered();
      start();
      const first = (await screen.findByRole("button", { name: /^E1 ?, Ep 1/ })).closest("li")!;
      expect(within(first).getByText("set by hand").className).toBe("title-episode-tag");
      const other = screen.getByRole("button", { name: /^Ep 5/ }).closest("li")!;
      expect(within(other).queryByText("set by hand")).toBeNull();
    });

    it("pre-fills the season and leaves the episode empty for an unrecognized one", async () => {
      const dialog = await openDialog();
      expect(within(dialog).getByRole<HTMLInputElement>("textbox", { name: "Season" }).value).toBe("1");
      expect(within(dialog).getByRole<HTMLInputElement>("textbox", { name: "Episode" }).value).toBe("");
      expect(within(dialog).getByText("/media/films/f50.mkv")).toBeTruthy();
    });

    it("checks the numbers before sending them", async () => {
      const dialog = await openDialog();
      const season = within(dialog).getByRole("textbox", { name: "Season" });
      await userEvent.clear(season);
      await userEvent.type(season, "-1");
      await userEvent.type(within(dialog).getByRole("textbox", { name: "Episode" }), "0");
      await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
      expect(within(dialog).getByText("Enter a whole number of 0 or more (0 is Specials).")).toBeTruthy();
      expect(within(dialog).getByText("Enter a whole number of 1 or more.")).toBeTruthy();
      expect(season.getAttribute("aria-invalid")).toBe("true");
      await userEvent.clear(within(dialog).getByRole("textbox", { name: "Episode" }));
      await userEvent.type(within(dialog).getByRole("textbox", { name: "Episode" }), "1.5");
      await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
      expect(within(dialog).getByText("Enter a whole number of 1 or more.")).toBeTruthy();
      expect(calls.some((c) => c.startsWith("PUT /episodes"))).toBe(false);
    });

    it("sends the number, says so and reloads the series when the episode stays in it", async () => {
      let sent: unknown;
      routes["PUT /episodes/5/number"] = (body) => {
        sent = body;
        return [200, { seriesId: 7, episodeId: 5 }];
      };
      const dialog = await openDialog();
      const reads = () => calls.filter((c) => c === "GET /items/7").length;
      const before = reads();
      await userEvent.type(within(dialog).getByRole("textbox", { name: "Episode" }), "2");
      await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
      expect((await screen.findByRole("status")).textContent).toBe("Set to S01E02.");
      expect(sent).toEqual({ season: 1, episode: 2 });
      await waitFor(() => expect(reads()).toBe(before + 1));
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(window.location.pathname).toBe("/admin/titles/7");
      expect(window.location.search).toBe("?season=1");
    });

    it("goes to the other series the episode moved into", async () => {
      routes["PUT /episodes/5/number"] = () => [200, { seriesId: 9, episodeId: 5 }];
      routes["GET /items/9"] = () => [200, detail({ id: 9, kind: "series", title: "Hawkeye", files: undefined, seasons: [{ id: 11, season: 1, episodes: [ep(5, 2)] }] })];
      const dialog = await openDialog();
      await userEvent.type(within(dialog).getByRole("textbox", { name: "Episode" }), "2");
      await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
      expect(await screen.findByRole("heading", { level: 1, name: "Hawkeye" })).toBeTruthy();
      expect(window.location.pathname).toBe("/admin/titles/9");
      expect(screen.getByRole("status").textContent).toBe("Set to S01E02.");
    });

    it("shows why the number could not be set and keeps the dialog open", async () => {
      routes["PUT /episodes/5/number"] = () => [409, { error: "scanning", code: "library_scanning" }];
      const dialog = await openDialog();
      await userEvent.type(within(dialog).getByRole("textbox", { name: "Episode" }), "2");
      await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
      expect(await within(dialog).findByText("This library is being scanned right now. Try again when it's done.")).toBeTruthy();
      expect(screen.getByRole("dialog")).toBe(dialog);
    });

    it("goes back to the number from the file name", async () => {
      routes["DELETE /episodes/1/number"] = () => [200, { seriesId: 7, episodeId: 1 }];
      numbered();
      start();
      const reads = () => calls.filter((c) => c === "GET /items/7").length;
      await openMenu(/^Options for E1, Ep 1$/);
      const before = reads();
      await userEvent.click(screen.getByRole("menuitem", { name: "Use number from file name" }));
      expect((await screen.findByRole("status")).textContent).toBe("Using the number from the file name again.");
      expect(calls).toContain("DELETE /episodes/1/number");
      await waitFor(() => expect(reads()).toBe(before + 1));
    });

    it("shows why the number from the file name could not be used", async () => {
      routes["DELETE /episodes/1/number"] = () => [409, { error: "busy", code: "scan_busy" }];
      numbered();
      start();
      await openMenu(/^Options for E1, Ep 1$/);
      await userEvent.click(screen.getByRole("menuitem", { name: "Use number from file name" }));
      expect(await screen.findByText("Another library is being scanned. Try again when it's done.")).toBeTruthy();
    });
  });
});
