import { cleanup, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Detail, Item } from "@yomiwatch/sdk/api/types";
import { anna, bob, item, json, mountApp, type Call } from "./test-server";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const episode = (id: number, season: number, n: number, over: Partial<Item> = {}): Item =>
  item(id, { kind: "episode", title: `Episode-${n}`, season, episode: n, seriesTitle: "Rings", parentId: 100 + season, ...over });

/** The progress bar and time left above the buttons in `banner`, or null. */
function resumeShown(banner: HTMLElement): { fraction: number; text: string } | null {
  const box = banner.querySelector(".resume");
  if (!box) return null;
  const bar = box.querySelector("progress")!;
  expect(bar.getAttribute("aria-hidden")).toBe("true");
  // Above the buttons.
  expect(box.nextElementSibling?.classList.contains("banner-actions")).toBe(true);
  return { fraction: bar.value / bar.max, text: box.textContent ?? "" };
}

describe("home", () => {
  it("sends the profile token", async () => {
    const calls = mountApp("/", (c) => (c.path === "/api/v1/home" ? { continueWatching: [], recentlyAdded: [item(1)] } : undefined));
    await screen.findByRole("link", { name: /^Title 1 ?Movie\b/ });
    expect(calls.find((c) => c.path === "/api/v1/home")?.authorization).toBe("Bearer ys_1");
  });

  it("banner continues the first continue-watching item", async () => {
    const resume = item(5, { progress: { positionS: 600, durationS: 2040, watched: false } });
    mountApp("/", (c) =>
      c.path === "/api/v1/home" ? { continueWatching: [resume, item(6)], recentlyAdded: [item(7)] } : undefined,
    );
    const link = await screen.findByRole("link", { name: "Continue watching" });
    expect(link.getAttribute("href")).toBe("/web/watch/5?t=600");
    expect(screen.getByRole("link", { name: "More info" }).getAttribute("href")).toBe("/web/title/5");
    // The bar and the time left above the buttons, not in the button.
    const banner = screen.getByRole("region", { name: "Title 5" });
    expect(resumeShown(banner)).toEqual({ fraction: 600 / 2040, text: "24 min left" });
  });

  it("banner without anything to continue plays, with no progress bar", async () => {
    mountApp("/", (c) => (c.path === "/api/v1/home" ? { continueWatching: [], recentlyAdded: [item(7)] } : undefined));
    expect((await screen.findByRole("link", { name: "Play" })).getAttribute("href")).toBe("/web/watch/7?t=0");
    expect(resumeShown(screen.getByRole("region", { name: "Title 7" }))).toBeNull();
  });

  it("a 401 unauthorized on home drops the profile session and goes to the profile choice", async () => {
    const calls = mountApp("/", (c) => (c.path === "/api/v1/home" ? json(401, { code: "unauthorized" }) : undefined), {
      profiles: [anna, bob],
      stored: anna,
    });
    await screen.findByRole("heading", { name: "Who's watching?" });
    const home = calls.find((c) => c.path === "/api/v1/home");
    expect(home?.authorization).toBe("Bearer ys_1");
    expect(sessionStorage.getItem("yomi.profileSession")).toBeNull();
    expect(window.location.pathname).toBe("/web/profiles");
  });
});

describe("films", () => {
  it("asks for the first 60 recent movies", async () => {
    const calls = mountApp("/movies", (c) => (c.path.startsWith("/api/v1/items?") ? { total: 1, items: [item(3)] } : undefined));
    await screen.findByRole("link", { name: /^Title 3 ?Movie\b/ });
    expect(calls.some((c) => c.path === "/api/v1/items?kind=movie&filter=all&sort=recent&offset=0&limit=60")).toBe(true);
  });
});

describe("search", () => {
  it("aborts the previous request", async () => {
    const user = userEvent.setup();
    const seen: Call[] = [];
    mountApp("/search", (c) => {
      if (!c.path.startsWith("/api/v1/search")) return undefined;
      seen.push(c);
      return new Promise<never>(() => {}); // never answers
    });
    const field = await screen.findAllByRole("searchbox", { name: "Search" });
    await user.type(field[0], "a");
    await waitFor(() => expect(seen).toHaveLength(1));
    expect(seen[0].path).toBe("/api/v1/search?q=a");
    await user.type(field[0], "b");
    await waitFor(() => expect(seen).toHaveLength(2));
    expect(seen[1].path).toBe("/api/v1/search?q=ab");
    expect(seen[0].signal?.aborted).toBe(true);
    expect(seen[1].signal?.aborted).toBe(false);
  });

  it("an empty query asks for nothing", async () => {
    const calls = mountApp("/search", () => undefined);
    await screen.findAllByRole("searchbox", { name: "Search" });
    await new Promise((r) => setTimeout(r, 350));
    expect(calls.some((c) => c.path.startsWith("/api/v1/search"))).toBe(false);
  });
});

describe("detail", () => {
  const series: Detail = {
    ...item(9, { kind: "series", title: "Rings", year: 2022, overview: "A story." }),
    seasonCount: 2,
    seasons: [item(101, { kind: "season", title: "Season 1", season: 1 }), item(102, { kind: "season", title: "Season 2", season: 2 })],
    nextEpisode: episode(23, 2, 3, { progress: { positionS: 300, durationS: 3000, watched: false } }),
  };

  function server(extra?: (c: Call) => unknown) {
    return (c: Call) => {
      if (c.path === "/api/v1/items/9") return series;
      if (c.path === "/api/v1/items/101") return { ...series.seasons![0], episodes: [episode(21, 1, 1), episode(22, 1, 2)] };
      if (c.path === "/api/v1/items/102")
        return { ...series.seasons![1], episodes: [episode(23, 2, 3, { progress: { positionS: 300, durationS: 3000, watched: false } }), episode(24, 2, 4)] };
      return extra?.(c);
    };
  }

  it("Back after opening the title in the app goes back in history", async () => {
    const user = userEvent.setup();
    const back = vi.spyOn(window.history, "back").mockImplementation(() => {});
    mountApp(
      "/",
      server((c) => (c.path === "/api/v1/home" ? { continueWatching: [], recentlyAdded: [series] } : undefined)),
    );
    await user.click(await screen.findByRole("link", { name: /^Rings ?Series\b/ }));
    await user.click(await screen.findByRole("button", { name: "Back" }));
    expect(back).toHaveBeenCalledTimes(1);
    expect(window.location.pathname).toBe("/web/title/9");
  });

  it("Back on a directly opened series goes to the Series list", async () => {
    const user = userEvent.setup();
    mountApp("/title/9", server((c) => (c.path.startsWith("/api/v1/items?") ? { items: [], total: 0 } : undefined)));
    await user.click(await screen.findByRole("button", { name: "Back" }));
    await waitFor(() => expect(window.location.pathname).toBe("/web/series"));
  });

  it("series detail lists the episodes of the chosen season and resumes the right episode", async () => {
    const user = userEvent.setup();
    mountApp("/title/9", server());
    const resume = await screen.findByRole("link", { name: "S2 · E3 continue watching" });
    expect(resume.getAttribute("href")).toBe("/web/watch/23?t=300");
    // The next episode's progress above the buttons.
    expect(resumeShown(screen.getByRole("region", { name: "Rings" }))).toEqual({ fraction: 0.1, text: "45 min left" });
    // the season of the next episode is open
    expect(screen.getByRole("tab", { name: "Season 2", selected: true })).toBeTruthy();
    const list = await screen.findByRole("list", { name: "Episodes" });
    const eps = within(list).getAllByRole("link");
    expect(eps).toHaveLength(2);
    expect(eps[0].getAttribute("href")).toBe("/web/watch/23?t=300");
    expect(eps[0].textContent).toContain("3. Episode-3");
    expect(eps[0].textContent).toContain("45 min left");
    await user.click(screen.getByRole("tab", { name: "Season 1" }));
    await waitFor(() => expect(within(screen.getByRole("list", { name: "Episodes" })).getAllByRole("link")[0].getAttribute("href")).toBe("/web/watch/21?t=0"));
  });

  it("favourite toggle sends PUT then DELETE", async () => {
    const user = userEvent.setup();
    const calls = mountApp("/title/9", server((c) => (c.path === "/api/v1/favorites/9" ? json(204, null) : undefined)));
    const add = await screen.findByRole("button", { name: "Add to favorites" });
    expect(add.classList.contains("btn-on")).toBe(false);
    await user.click(add);
    const remove = await screen.findByRole("button", { name: "Remove from favorites" });
    // On: amber, as on the TV and iPhone.
    expect(remove.classList.contains("btn-on")).toBe(true);
    await user.click(remove);
    await screen.findByRole("button", { name: "Add to favorites" });
    const fav = calls.filter((c) => c.path === "/api/v1/favorites/9").map((c) => c.method);
    expect(fav).toEqual(["PUT", "DELETE"]);
  });

  it("the watched button of a watched title is on (amber)", async () => {
    mountApp("/title/50", (c) =>
      c.path === "/api/v1/items/50" ? item(50, { kind: "movie", title: "Dune", progress: { positionS: 0, durationS: 6000, watched: true } }) : undefined,
    );
    const on = await screen.findByRole("button", { name: "Mark as unwatched" });
    expect(on.classList.contains("btn-on")).toBe(true);
  });

  it("an unavailable title shows the message, not an error page", async () => {
    mountApp("/title/77", (c) => (c.path === "/api/v1/items/77" ? json(404, { code: "item_not_found" }) : undefined));
    expect((await screen.findByRole("alert")).textContent).toBe("This title isn't available");
    expect(screen.getByRole("link", { name: "Back to home" }).getAttribute("href")).toBe("/web");
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
  });

  it("a movie resumes where it stopped", async () => {
    mountApp("/title/4", (c) =>
      c.path === "/api/v1/items/4" ? { ...item(4, { progress: { positionS: 90.7, durationS: 3600, watched: false } }), durationS: 3600 } : undefined,
    );
    const link = await screen.findByRole("link", { name: "Continue watching" });
    expect(link.getAttribute("href")).toBe("/web/watch/4?t=90");
    expect(screen.getByRole("link", { name: "Play from start" }).getAttribute("href")).toBe("/web/watch/4?t=0");
    expect(resumeShown(screen.getByRole("region", { name: "Title 4" }))).toEqual({ fraction: 90.7 / 3600, text: "59 min left" });
  });

  it("a movie not started plays, with no progress bar", async () => {
    mountApp("/title/4", (c) => (c.path === "/api/v1/items/4" ? { ...item(4), durationS: 3600 } : undefined));
    expect((await screen.findByRole("link", { name: "Play" })).getAttribute("href")).toBe("/web/watch/4?t=0");
    expect(resumeShown(screen.getByRole("region", { name: "Title 4" }))).toBeNull();
  });

  it("a series whose next episode has not started shows no progress bar", async () => {
    mountApp("/title/9", (c) => (c.path === "/api/v1/items/9" ? { ...series, nextEpisode: episode(24, 2, 4) } : server()(c)));
    await screen.findByRole("link", { name: "Play S2 · E4" });
    expect(resumeShown(screen.getByRole("region", { name: "Rings" }))).toBeNull();
  });

  it("shows quality and age badges in the meta line", async () => {
    mountApp("/title/4", (c) =>
      c.path === "/api/v1/items/4"
        ? { ...item(4, { year: 2026 }), durationS: 3600, video: { width: 3840, height: 2160, hdr: "hdr10" }, rating: 13, ratingLabel: "PG-13" }
        : undefined,
    );
    await screen.findByRole("link", { name: "Play" });
    const badges = [...document.querySelectorAll(".banner-meta .badge")].map((b) => b.textContent);
    expect(badges).toEqual(["4K", "HDR10", "PG-13"]);
  });

  it("chooses audio and subtitles before playing, remembered on the server for the series", async () => {
    const user = userEvent.setup();
    localStorage.clear();
    const next: Detail = {
      ...episode(23, 2, 3),
      audio: [
        { index: 1, codec: "aac", language: "eng", channels: 2, default: true },
        { index: 2, codec: "aac", language: "nld", channels: 6, default: false },
      ],
      subtitles: [{ index: 3, codec: "subrip", language: "nld", image: false, default: false, forced: false }],
      tracks: { audioIndex: 1, subtitleIndex: null, source: "profile" },
    };
    const calls = mountApp(
      "/title/9",
      server((c) => {
        if (c.path === "/api/v1/items/23/track-choice") {
          const b = c.body as { audioLanguage: string; subtitleLanguage: string };
          next.tracks = { audioIndex: b.audioLanguage === "nld" ? 2 : 1, subtitleIndex: b.subtitleLanguage === "nld" ? 3 : null, source: "title" };
          return json(204, null);
        }
        return c.path === "/api/v1/items/23" ? next : undefined;
      }),
    );
    const button = await screen.findByRole("button", { name: "Audio & subtitles" });
    await user.click(button);
    expect(calls.some((c) => c.path === "/api/v1/items/23")).toBe(true);
    const menu = await screen.findByRole("dialog", { name: "Audio & subtitles" });
    expect(within(menu).getByRole("button", { name: /English/, pressed: true })).toBeTruthy();
    await user.click(within(menu).getByRole("button", { name: /Dutch 5\.1/ }));
    await user.click(within(menu).getAllByRole("button", { name: /^Dutch$/ })[0]);
    await waitFor(() =>
      expect(calls.filter((c) => c.path === "/api/v1/items/23/track-choice").at(-1)?.body).toEqual({ audioLanguage: "nld", subtitleLanguage: "nld" }),
    );
    expect(within(menu).getByRole("button", { name: /Dutch 5\.1/, pressed: true })).toBeTruthy();
    expect(localStorage.getItem(`yomi.tracks.${anna.id}`)).toBeNull();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "Audio & subtitles" })).toBeNull();
  });

  it("marks watched episodes and the one in progress", async () => {
    mountApp("/title/9", server());
    const list = await screen.findByRole("list", { name: "Episodes" });
    const [current, other] = within(list).getAllByRole("link");
    expect(current.classList.contains("episode-current")).toBe(true);
    expect(other.classList.contains("episode-current")).toBe(false);
  });
});

describe("poster card", () => {
  it("shows the kind and year under the poster", async () => {
    mountApp("/", (c) => (c.path === "/api/v1/home" ? { continueWatching: [], recentlyAdded: [item(5, { year: 2026 })] } : undefined));
    // A hidden comma keeps the caption's parts apart for screen readers. In a browser the title and the
    // caption are blocks (flex items) and get a space between them; jsdom has no CSS, so the spaces are optional.
    const card = await screen.findByRole("link", { name: /^Title 5 ?Movie ?, ?2026$/ });
    const parts = [...card.querySelectorAll(".poster-caption .meta-part")];
    expect(parts.map((p) => p.textContent)).toEqual(["Movie", "2026"]);
    expect(parts[0].classList.contains("meta-lead")).toBe(true);
  });

  // The server keeps posters 248 and 500 wide; the browser picks by the card's size and the screen's density.
  it("offers the 248 and 500 wide poster in a srcset", async () => {
    mountApp("/movies", (c) => (c.path.startsWith("/api/v1/items?") ? { total: 1, items: [item(3)] } : undefined));
    const card = await screen.findByRole("link", { name: /Title 3/ });
    const img = card.querySelector("img")!;
    expect(img.getAttribute("src")).toBe("/img/3/poster?w=248");
    expect(img.getAttribute("srcset")).toBe("/img/3/poster?w=248 248w, /img/3/poster?w=500 500w");
    expect(img.getAttribute("sizes")).toBe("(max-width: 767px) 45vw, 248px");
  });

  // Most posters have the title printed on them: a logo on top doubled it. The title is text under the poster.
  it("shows the title under the poster, not a logo over it", async () => {
    const withLogo = item(5, { year: 2026 });
    withLogo.images.logo = "/img/5/logo";
    mountApp("/", (c) => (c.path === "/api/v1/home" ? { continueWatching: [], recentlyAdded: [withLogo] } : undefined));
    const card = await screen.findByRole("link", { name: /^Title 5 ?Movie ?, ?2026$/ });
    expect(card.querySelector(".poster-title")?.textContent).toBe("Title 5");
    expect(card.querySelector(".poster-logo")).toBeNull();
    expect(card.querySelectorAll("img")).toHaveLength(1);
  });
});
