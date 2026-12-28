import { cleanup, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Detail, Item, Profile } from "@yomiwatch/sdk/api/types";
import { anna, item, json, mountApp, type Call } from "./test-server";
import { isWatched } from "./watched";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const watched = { positionS: 3000, durationS: 3000, watched: true };
const started = { positionS: 300, durationS: 3000, watched: false };
const series = (id: number, episodeCount: number, watchedCount: number): Item =>
  item(id, { kind: "series", title: `Show ${id}`, episodeCount, ...(watchedCount ? { watchedCount } : {}) });
const episode = (id: number, season: number, n: number, over: Partial<Item> = {}): Item =>
  item(id, { kind: "episode", title: `Episode-${n}`, season, episode: n, seriesId: 9, seriesTitle: "Rings", parentId: 100 + season, ...over });

describe("isWatched", () => {
  it("a movie or episode by its progress", () => {
    expect(isWatched(item(1))).toBe(false);
    expect(isWatched(item(1, { progress: started }))).toBe(false);
    expect(isWatched(item(1, { progress: watched }))).toBe(true);
  });

  it("a series or season when every episode is watched", () => {
    expect(isWatched(series(1, 3, 3))).toBe(true);
    expect(isWatched(series(1, 3, 1))).toBe(false);
    expect(isWatched(series(1, 3, 0))).toBe(false); // watchedCount is left out when 0
    expect(isWatched(series(1, 0, 0))).toBe(false);
  });
});

/** Answers PUT /watched/{id} with 204 and records the bodies. */
function watchedRoute(c: Call, fail = false): Response | undefined {
  if (!c.path.startsWith("/api/v1/watched/") || c.method !== "PUT") return undefined;
  return fail ? json(500, { code: "internal_error" }) : json(204, null);
}

describe("card menu", () => {
  async function openMenu(name: string) {
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name }));
    return { user, menu: await screen.findByRole("menu") };
  }

  it("offers watched or unwatched by the item's state", async () => {
    mountApp("/", (c) =>
      c.path === "/api/v1/home"
        ? {
            continueWatching: [],
            recentlyAdded: [item(1), item(2, { progress: watched }), series(3, 4, 4), series(4, 4, 2)],
          }
        : undefined,
    );
    const label = async (name: string) => {
      const { user, menu } = await openMenu(name);
      const text = within(menu).getByRole("menuitem").textContent;
      await user.keyboard("{Escape}");
      return text;
    };
    expect(await label("Options for Title 1")).toBe("Mark as watched");
    expect(await label("Options for Title 2")).toBe("Mark as unwatched");
    expect(await label("Options for Show 3")).toBe("Mark as unwatched");
    expect(await label("Options for Show 4")).toBe("Mark as watched");
  });

  it("is keyboard operable: focus goes into the menu, Escape returns it", async () => {
    const user = userEvent.setup();
    mountApp("/", (c) => (c.path === "/api/v1/home" ? { continueWatching: [], recentlyAdded: [item(1)] } : undefined));
    const button = await screen.findByRole("button", { name: "Options for Title 1" });
    expect(button.getAttribute("aria-expanded")).toBe("false");
    button.focus();
    await user.keyboard("{Enter}");
    const entry = await screen.findByRole("menuitem", { name: "Mark as watched" });
    expect(document.activeElement).toBe(entry);
    expect(button.getAttribute("aria-expanded")).toBe("true");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).toBeNull();
    expect(document.activeElement).toBe(button);
  });

  it("marks its card's tile while open, so the card keeps its hover look (also without :has)", async () => {
    const user = userEvent.setup();
    mountApp("/", (c) => (c.path === "/api/v1/home" ? { continueWatching: [], recentlyAdded: [item(1)] } : undefined));
    const button = await screen.findByRole("button", { name: "Options for Title 1" });
    const tile = button.closest(".tile")!;
    expect(tile.classList.contains("tile-menu-open")).toBe(false);
    await user.click(button);
    expect(tile.classList.contains("tile-menu-open")).toBe(true);
    await user.keyboard("{Escape}");
    expect(tile.classList.contains("tile-menu-open")).toBe(false);
  });

  it("marks a movie watched, then reloads home and shows it watched", async () => {
    let done = false;
    const calls = mountApp("/", (c) => {
      if (c.path === "/api/v1/home")
        return { continueWatching: [], recentlyAdded: [item(1, done ? { progress: watched } : {})] };
      const r = watchedRoute(c);
      if (r) done = true;
      return r;
    });
    const { user, menu } = await openMenu("Options for Title 1");
    await user.click(within(menu).getByRole("menuitem", { name: "Mark as watched" }));
    await waitFor(() => expect(calls.filter((c) => c.path === "/api/v1/home")).toHaveLength(2));
    const put = calls.find((c) => c.path === "/api/v1/watched/1");
    expect(put?.method).toBe("PUT");
    expect(put?.body).toEqual({ watched: true });
    expect(put?.authorization).toBe("Bearer ys_1");
    expect(screen.queryByRole("menu")).toBeNull();
    const card = await screen.findByRole("link", { name: /^Title 1 ?Movie\b.*, ?Watched$/ });
    expect(card).toBeTruthy();
    // The reloaded row has new cards: focus is back on this title's "⋯", not on the page.
    await waitFor(() => {
      const active = document.activeElement as HTMLElement;
      expect(active.isConnected).toBe(true);
      expect(active.getAttribute("aria-label")).toBe("Options for Title 1");
    });
    const again = await openMenu("Options for Title 1");
    expect(within(again.menu).getByRole("menuitem").textContent).toBe("Mark as unwatched");
  });

  // Replacing every card at once shortened the page for a moment, and the browser lost the scroll.
  it("keeps the grid's cards in place when the list reloads after marking", async () => {
    let done = false;
    mountApp("/movies", (c) => {
      if (c.path.startsWith("/api/v1/items?"))
        return { total: 2, items: [item(1, done ? { progress: { positionS: 0, durationS: 60, watched: true } } : {}), item(2)] };
      const r = watchedRoute(c);
      if (r) done = true;
      return r;
    });
    const other = await screen.findByRole("link", { name: /^Title 2/ });
    const marked = screen.getByRole("link", { name: /^Title 1/ });
    const { user, menu } = await openMenu("Options for Title 1");
    await user.click(within(menu).getByRole("menuitem", { name: "Mark as watched" }));
    await waitFor(() => expect(marked.querySelector(".poster-watched")).not.toBeNull());
    expect(screen.getByRole("link", { name: /^Title 1/ })).toBe(marked);
    expect(screen.getByRole("link", { name: /^Title 2/ })).toBe(other);
  });

  it("does not pull the focus back when it was moved during the reload", async () => {
    let release: (() => void) | undefined;
    let homes = 0;
    mountApp("/", (c) => {
      if (c.path === "/api/v1/home") {
        homes++;
        const body = { continueWatching: [], recentlyAdded: [item(1), item(2)] };
        return homes === 1 ? body : new Promise((r) => (release = () => r(body)));
      }
      return watchedRoute(c);
    });
    const { user, menu } = await openMenu("Options for Title 1");
    await user.click(within(menu).getByRole("menuitem", { name: "Mark as watched" }));
    await waitFor(() => expect(release).toBeDefined());
    const elsewhere = screen.getByRole("button", { name: "Options for Title 2" });
    elsewhere.focus();
    release!();
    await new Promise((r) => setTimeout(r, 50));
    // The cards stay (the reload merges by id), and so does the focus where it was moved.
    expect(screen.getByRole("button", { name: "Options for Title 2" })).toBe(elsewhere);
    expect(document.activeElement).toBe(elsewhere);
  });

  it("after a failed reload, a later card of that title does not take the focus", async () => {
    const user = userEvent.setup();
    let homes = 0;
    mountApp("/", (c) => {
      if (c.path === "/api/v1/home") {
        homes++;
        return homes === 1 ? { continueWatching: [], recentlyAdded: [item(1)] } : json(500, { code: "internal_error" });
      }
      if (c.path.startsWith("/api/v1/items?")) {
        // The grid arrives with nothing focused: only a leftover refocus could move the focus.
        (document.activeElement as HTMLElement | null)?.blur();
        return { total: 1, items: [item(1)] };
      }
      return watchedRoute(c);
    });
    await user.click(await screen.findByRole("button", { name: "Options for Title 1" }));
    await user.click(await screen.findByRole("menuitem", { name: "Mark as watched" }));
    await waitFor(() => expect(homes).toBe(2));
    await new Promise((r) => setTimeout(r, 20));
    await user.click(screen.getAllByRole("link", { name: "Movies" })[0]);
    await screen.findByRole("heading", { name: "Movies" });
    await screen.findByRole("button", { name: "Options for Title 1" });
    await new Promise((r) => setTimeout(r, 20));
    expect(document.activeElement?.getAttribute("aria-label")).not.toBe("Options for Title 1");
  });

  it("marks a series unwatched", async () => {
    const calls = mountApp("/", (c) =>
      c.path === "/api/v1/home" ? { continueWatching: [], recentlyAdded: [series(3, 4, 4)] } : watchedRoute(c),
    );
    const { user, menu } = await openMenu("Options for Show 3");
    await user.click(within(menu).getByRole("menuitem", { name: "Mark as unwatched" }));
    await waitFor(() => expect(calls.find((c) => c.path === "/api/v1/watched/3")?.body).toEqual({ watched: false }));
  });

  it("shows a short message when it fails, and keeps the state", async () => {
    const calls = mountApp("/", (c) =>
      c.path === "/api/v1/home" ? { continueWatching: [], recentlyAdded: [item(1)] } : watchedRoute(c, true),
    );
    const { user, menu } = await openMenu("Options for Title 1");
    await user.click(within(menu).getByRole("menuitem", { name: "Mark as watched" }));
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).not.toBe("");
    // A menu holds only menu items: the message is next to it, not in it.
    expect(menu.contains(alert)).toBe(false);
    expect(alert.closest(".tile")).toBe(menu.closest(".tile"));
    expect(within(menu).getByRole("menuitem").textContent).toBe("Mark as watched");
    expect(calls.filter((c) => c.path === "/api/v1/home")).toHaveLength(1);
  });

  it("on a continue-watching card: the episode leaves the row after marking it watched", async () => {
    let done = false;
    const next = episode(23, 2, 3, { progress: started });
    mountApp("/", (c) => {
      if (c.path === "/api/v1/home") return { continueWatching: done ? [] : [next], recentlyAdded: [item(7)] };
      const r = watchedRoute(c);
      if (r) done = true;
      return r;
    });
    const { user, menu } = await openMenu("Options for Rings, Episode-3");
    await user.click(within(menu).getByRole("menuitem", { name: "Mark as watched" }));
    await waitFor(() => expect(screen.queryByRole("heading", { name: "Continue watching" })).toBeNull());
  });

  describe("remove from Continue watching", () => {
    /** Home with continue items `ids` (minus the removed ones) and one Recently added title; DELETE /continue/{id} removes. */
    function mountContinue(ids: number[], fail = false) {
      const gone = new Set<number>();
      const calls = mountApp("/", (c) => {
        if (c.path === "/api/v1/home")
          return {
            continueWatching: ids.filter((id) => !gone.has(id)).map((id) => item(id, { progress: started })),
            recentlyAdded: [item(7)],
          };
        const m = /^\/api\/v1\/continue\/(\d+)$/.exec(c.path);
        if (m && c.method === "DELETE") {
          if (fail) return json(500, { code: "internal_error" });
          gone.add(Number(m[1]));
          return json(204, null);
        }
        return undefined;
      });
      return calls;
    }
    const removeEntry = "Remove from Continue watching";

    it("a continue card's menu offers it after the watched entry", async () => {
      mountContinue([1]);
      const { menu } = await openMenu("Options for Title 1");
      expect(within(menu).getAllByRole("menuitem").map((e) => e.textContent)).toEqual(["Mark as watched", removeEntry]);
    });

    it("cards in other rows do not offer it", async () => {
      mountContinue([1]);
      const { menu } = await openMenu("Options for Title 7");
      expect(within(menu).getAllByRole("menuitem").map((e) => e.textContent)).toEqual(["Mark as watched"]);
    });

    it("removes the title, reloads home, and the card is gone", async () => {
      const calls = mountContinue([1, 2]);
      const { user, menu } = await openMenu("Options for Title 1");
      await user.click(within(menu).getByRole("menuitem", { name: removeEntry }));
      await waitFor(() => expect(calls.filter((c) => c.path === "/api/v1/home")).toHaveLength(2));
      const del = calls.find((c) => c.path === "/api/v1/continue/1");
      expect(del?.method).toBe("DELETE");
      expect(del?.authorization).toBe("Bearer ys_1");
      await waitFor(() => expect(screen.queryByRole("button", { name: "Options for Title 1" })).toBeNull());
      expect(screen.getByRole("button", { name: "Options for Title 2" })).toBeTruthy();
    });

    it("focus goes to the next card's button, else the previous one", async () => {
      mountContinue([1, 2, 3]);
      let { user, menu } = await openMenu("Options for Title 2");
      await user.click(within(menu).getByRole("menuitem", { name: removeEntry }));
      await waitFor(() => expect(screen.queryByRole("button", { name: "Options for Title 2" })).toBeNull());
      await waitFor(() => expect(document.activeElement?.getAttribute("aria-label")).toBe("Options for Title 3"));

      ({ user, menu } = await openMenu("Options for Title 3"));
      await user.click(within(menu).getByRole("menuitem", { name: removeEntry }));
      await waitFor(() => expect(screen.queryByRole("button", { name: "Options for Title 3" })).toBeNull());
      await waitFor(() => expect(document.activeElement?.getAttribute("aria-label")).toBe("Options for Title 1"));
    });

    it("the row's only card: focus goes to the next row's first card", async () => {
      mountContinue([1]);
      const { user, menu } = await openMenu("Options for Title 1");
      await user.click(within(menu).getByRole("menuitem", { name: removeEntry }));
      await waitFor(() => expect(screen.queryByRole("heading", { name: "Continue watching" })).toBeNull());
      await waitFor(() => {
        const active = document.activeElement as HTMLElement;
        expect(active.isConnected).toBe(true);
        expect(active.getAttribute("aria-label")).toBe("Options for Title 7");
      });
    });

    it("a failed call shows the message and keeps the card", async () => {
      const calls = mountContinue([1], true);
      const { user, menu } = await openMenu("Options for Title 1");
      await user.click(within(menu).getByRole("menuitem", { name: removeEntry }));
      const alert = await screen.findByRole("alert");
      expect(alert.textContent).not.toBe("");
      expect(menu.contains(alert)).toBe(false);
      expect(alert.closest(".tile")).toBe(menu.closest(".tile"));
      expect(screen.getByRole("button", { name: "Options for Title 1" })).toBeTruthy();
      expect(calls.filter((c) => c.path === "/api/v1/home")).toHaveLength(1);
    });
  });

  it("Unwatched grid: a change starts the list over, without duplicates or a skipped title", async () => {
    const user = userEvent.setup();
    const all = Array.from({ length: 62 }, (_, i) => item(i + 1));
    const seen = new Set<number>();
    const calls = mountApp("/movies", (c) => {
      const r = watchedRoute(c);
      if (r) {
        seen.add(Number(c.path.split("/").pop()));
        return r;
      }
      if (!c.path.startsWith("/api/v1/items?")) return undefined;
      const q = new URLSearchParams(c.path.split("?")[1]);
      const list = q.get("filter") === "unwatched" ? all.filter((x) => !seen.has(x.id)) : all;
      const offset = Number(q.get("offset"));
      return { total: list.length, items: list.slice(offset, offset + Number(q.get("limit"))) };
    });
    await screen.findByRole("link", { name: /^Title 1 ?Movie\b/ });
    await user.selectOptions(screen.getByRole("combobox", { name: "Show" }), "unwatched");
    await screen.findByRole("link", { name: /^Title 1 ?Movie\b/ });
    await user.click(await screen.findByRole("button", { name: "Load more" }));
    await screen.findByRole("link", { name: /^Title 61 ?Movie\b/ });
    await user.click(screen.getByRole("button", { name: "Options for Title 61" }));
    await user.click(await screen.findByRole("menuitem", { name: "Mark as watched" }));
    await waitFor(() => expect(screen.queryByRole("link", { name: /^Title 61 ?Movie\b/ })).toBeNull());
    await user.click(await screen.findByRole("button", { name: "Load more" }));
    await screen.findByRole("link", { name: /^Title 62 ?Movie\b/ });
    const names = screen.getAllByRole("link", { name: /^Title \d+ ?Movie\b/ }).map((a) => a.querySelector(".poster-title")?.textContent);
    expect(names).toHaveLength(61);
    expect(new Set(names).size).toBe(61);
    expect(names).not.toContain("Title 61");
    expect(calls.filter((c) => c.path.includes("filter=unwatched") && c.path.includes("offset=60")).length).toBe(2);
  });

  it("All grid: a change keeps the later pages (and the scroll)", async () => {
    const user = userEvent.setup();
    const all = Array.from({ length: 62 }, (_, i) => item(i + 1));
    const calls = mountApp("/movies", (c) => {
      const r = watchedRoute(c);
      if (r) return r;
      if (!c.path.startsWith("/api/v1/items?")) return undefined;
      const q = new URLSearchParams(c.path.split("?")[1]);
      const offset = Number(q.get("offset"));
      return { total: all.length, items: all.slice(offset, offset + Number(q.get("limit"))) };
    });
    await screen.findByRole("link", { name: /^Title 1 ?Movie\b/ });
    await user.click(await screen.findByRole("button", { name: "Load more" }));
    await screen.findByRole("link", { name: /^Title 61 ?Movie\b/ });
    await user.click(screen.getByRole("button", { name: "Options for Title 61" }));
    await user.click(await screen.findByRole("menuitem", { name: "Mark as watched" }));
    await waitFor(() => expect(calls.filter((c) => c.path.includes("offset=0"))).toHaveLength(2));
    expect(await screen.findByRole("link", { name: /^Title 61 ?Movie\b.*, ?Watched$/ })).toBeTruthy();
    expect(screen.getByRole("link", { name: /^Title 62 ?Movie\b/ })).toBeTruthy();
    expect(calls.filter((c) => c.path.includes("offset=60"))).toHaveLength(1);
  });

  it("is in the Movies grid too", async () => {
    mountApp("/movies", (c) => (c.path.startsWith("/api/v1/items?") ? { total: 1, items: [item(3)] } : undefined));
    expect(await screen.findByRole("button", { name: "Options for Title 3" })).toBeTruthy();
  });
});

describe("detail: watched", () => {
  const show = (watchedCount: number): Detail => ({
    ...series(9, 4, watchedCount),
    title: "Rings",
    seasonCount: 2,
    ...(watchedCount < 4 ? { nextEpisode: episode(23, 2, 3, { progress: started }) } : {}),
    seasons: [
      item(101, { kind: "season", title: "Season 1", season: 1, episodeCount: 2, watchedCount: 2 }),
      item(102, { kind: "season", title: "Season 2", season: 2, episodeCount: 2, ...(watchedCount > 2 ? { watchedCount: watchedCount - 2 } : {}) }),
    ],
  });

  function seriesServer(opts: { watchedCount?: number; profile?: Profile; onPut?: (c: Call) => void } = {}) {
    let count = opts.watchedCount ?? 2;
    return (c: Call) => {
      if (c.path === "/api/v1/items/9") return show(count);
      if (c.path === "/api/v1/items/101")
        return { ...show(count).seasons![0], episodes: [episode(21, 1, 1, { progress: watched, overview: "Seen it." }), episode(22, 1, 2, { progress: watched })] };
      if (c.path === "/api/v1/items/102")
        return {
          ...show(count).seasons![1],
          episodes: [
            episode(23, 2, 3, { progress: count === 4 ? watched : started, overview: "Half way." }),
            episode(24, 2, 4, { overview: "The twist.", images: { poster: "", backdrop: "", logo: "", still: "/img/24/still" }, ...(count === 4 ? { progress: watched } : {}) }),
          ],
        };
      const r = watchedRoute(c);
      if (r) {
        opts.onPut?.(c);
        count = (c.body as { watched: boolean }).watched ? 4 : 0;
      }
      return r;
    };
  }

  it("a movie: marks it watched and reloads it", async () => {
    const user = userEvent.setup();
    let done = false;
    const calls = mountApp("/title/4", (c) => {
      if (c.path === "/api/v1/items/4") return { ...item(4, done ? { progress: watched } : { progress: started }), durationS: 3000 };
      const r = watchedRoute(c);
      if (r) done = true;
      return r;
    });
    await user.click(await screen.findByRole("button", { name: "Mark as watched" }));
    await screen.findByRole("button", { name: "Mark as unwatched" });
    expect(calls.find((c) => c.path === "/api/v1/watched/4")?.body).toEqual({ watched: true });
    expect(calls.filter((c) => c.path === "/api/v1/items/4")).toHaveLength(2);
    // The play button follows: no resume any more.
    expect(screen.getByRole("link", { name: "Play" })).toBeTruthy();
  });

  it("a series: the button follows the counts, and the season and episodes reload", async () => {
    const user = userEvent.setup();
    const calls = mountApp("/title/9", seriesServer());
    expect(await screen.findByRole("tab", { name: "Season 2", selected: true })).toBeTruthy();
    await user.click(await screen.findByRole("button", { name: "Mark as watched" }));
    await screen.findByRole("button", { name: "Mark as unwatched" });
    expect(calls.find((c) => c.path === "/api/v1/watched/9")?.body).toEqual({ watched: true });
    await screen.findByRole("button", { name: "Mark season as unwatched" });
    await waitFor(() => expect(screen.getByRole("list", { name: "Episodes" }).querySelectorAll(".poster-watched")).toHaveLength(2));
  });

  it("a fully watched series offers unwatched", async () => {
    mountApp("/title/9", seriesServer({ watchedCount: 4 }));
    expect(await screen.findByRole("button", { name: "Mark as unwatched" })).toBeTruthy();
  });

  it("marks the open season", async () => {
    const user = userEvent.setup();
    const calls = mountApp("/title/9", seriesServer());
    await screen.findByRole("tab", { name: "Season 2", selected: true });
    await user.click(await screen.findByRole("button", { name: "Mark season as watched" }));
    await waitFor(() => expect(calls.find((c) => c.path === "/api/v1/watched/102")?.body).toEqual({ watched: true }));
    expect(await screen.findByRole("button", { name: "Mark season as unwatched" })).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "Season 1" }));
    expect(await screen.findByRole("button", { name: "Mark season as unwatched" })).toBeTruthy();
  });

  it("marks one episode with its menu, as a card", async () => {
    const user = userEvent.setup();
    const calls = mountApp("/title/9", seriesServer());
    await user.click(await screen.findByRole("button", { name: "Options for 4. Episode-4" }));
    await user.click(await screen.findByRole("menuitem", { name: "Mark as watched" }));
    await waitFor(() => expect(calls.find((c) => c.path === "/api/v1/watched/24")?.body).toEqual({ watched: true }));
    const link = document.querySelector('a[href$="/watch/24?t=0"]')!;
    await waitFor(() => expect(link.textContent).toContain("4. Episode-4, Watched"));
    expect(link.querySelector(".poster-watched")).not.toBeNull();
    await user.click(screen.getByRole("button", { name: "Options for 4. Episode-4" }));
    expect(screen.getByRole("menuitem", { name: "Mark as unwatched" })).toBeTruthy();
  });

  it("shows a message when the reload after marking fails, and keeps the page", async () => {
    const user = userEvent.setup();
    let marked = false;
    mountApp("/title/4", (c) => {
      if (c.path === "/api/v1/items/4") return marked ? json(500, { code: "internal_error" }) : { ...item(4), durationS: 3000 };
      const r = watchedRoute(c);
      if (r) marked = true;
      return r;
    });
    await user.click(await screen.findByRole("button", { name: "Mark as watched" }));
    expect((await screen.findByRole("alert")).textContent).not.toBe("");
    expect(screen.getByRole("link", { name: "Play" })).toBeTruthy();
  });

  it("runs one mark at a time across the title, season and episode controls", async () => {
    const user = userEvent.setup();
    const puts: string[] = [];
    mountApp("/title/9", (c) => {
      if (c.path.startsWith("/api/v1/watched/")) {
        puts.push(c.path);
        return new Promise<never>(() => {}); // never answers
      }
      return seriesServer()(c);
    });
    await user.click(await screen.findByRole("button", { name: "Mark as watched" }));
    await user.click(await screen.findByRole("button", { name: "Mark season as watched" }));
    await user.click(screen.getByRole("button", { name: "Options for 4. Episode-4" }));
    const entry = screen.getByRole("menuitem", { name: "Mark as watched" });
    await user.click(entry);
    expect(puts).toEqual(["/api/v1/watched/9"]);
    expect(screen.getByRole("button", { name: "Mark season as watched" }).getAttribute("aria-disabled")).toBe("true");
    expect(entry.getAttribute("aria-disabled")).toBe("true");
  });

  it("shows a message when marking fails", async () => {
    const user = userEvent.setup();
    mountApp("/title/9", (c) => (c.path.startsWith("/api/v1/watched/") ? json(500, { code: "internal_error" }) : seriesServer()(c)));
    await user.click(await screen.findByRole("button", { name: "Options for 4. Episode-4" }));
    await user.click(await screen.findByRole("menuitem", { name: "Mark as watched" }));
    expect((await screen.findByRole("alert")).textContent).not.toBe("");
  });
});

describe("hide spoilers", () => {
  const detail = (): Detail => ({
    ...item(9, { kind: "series", title: "Rings" }),
    seasons: [item(102, { kind: "season", season: 2 })],
  });
  const eps = [
    episode(21, 2, 1, { progress: watched, overview: "Seen it.", images: { poster: "", backdrop: "", logo: "", still: "/img/21/still" } }),
    episode(22, 2, 2, { progress: started, overview: "Half way.", images: { poster: "", backdrop: "", logo: "", still: "/img/22/still" } }),
    episode(23, 2, 3, { overview: "The twist.", images: { poster: "", backdrop: "", logo: "", still: "/img/23/still" } }),
  ];
  const routes = (c: Call) =>
    c.path === "/api/v1/items/9" ? detail() : c.path === "/api/v1/items/102" ? { ...item(102, { kind: "season", season: 2 }), episodes: eps } : undefined;
  const mount = (hideSpoilers: boolean) => mountApp("/title/9", routes, { profiles: [{ ...anna, hideSpoilers } as Profile], stored: anna });

  async function cards() {
    const list = await screen.findByRole("list", { name: "Episodes" });
    return within(list).getAllByRole("link");
  }

  it("blurs the still and drops the description of an episode not watched and not started", async () => {
    mount(true);
    const [seen, current, next] = await cards();
    expect(next.classList.contains("episode-spoiler")).toBe(true);
    expect(next.textContent).not.toContain("The twist.");
    expect(next.textContent).toContain("3. Episode-3");
    expect(seen.classList.contains("episode-spoiler")).toBe(false);
    expect(seen.textContent).toContain("Seen it.");
    expect(current.classList.contains("episode-spoiler")).toBe(false);
    expect(current.textContent).toContain("Half way.");
  });

  it("shows everything with the setting off", async () => {
    mount(false);
    const [, , next] = await cards();
    expect(next.classList.contains("episode-spoiler")).toBe(false);
    expect(next.textContent).toContain("The twist.");
  });

  it("the home banner shows the description and still of the next, unstarted episode (as on the TV)", async () => {
    const next = episode(23, 2, 3, { overview: "The twist.", images: { poster: "", backdrop: "", logo: "", still: "/img/23/still" } });
    mountApp("/", (c) => (c.path === "/api/v1/home" ? { continueWatching: [next], recentlyAdded: [] } : undefined), {
      profiles: [{ ...anna, hideSpoilers: true } as Profile],
      stored: anna,
    });
    const banner = await screen.findByRole("region", { name: "Rings" });
    expect(banner.textContent).toContain("The twist.");
    expect(document.querySelector('img[src*="/img/23/still"]')).not.toBeNull();
  });
});
