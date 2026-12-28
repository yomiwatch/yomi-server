// The home rows (new episodes, collections, favorites, discover) and the collection page.
import { cleanup, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Item, Profile } from "@yomiwatch/sdk/api/types";
import type { Collection, CollectionCard } from "@yomiwatch/sdk/api/types";
import { anna, item, json, mountApp, type Call } from "./test-server";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const episode = (id: number, season: number, n: number, over: Partial<Item> = {}): Item =>
  item(id, { kind: "episode", title: `Episode-${n}`, season, episode: n, seriesTitle: "Rings", seriesId: 9, ...over });

const card = (id: number, over: Partial<CollectionCard> = {}): CollectionCard => ({
  id,
  name: `Saga ${id}`,
  images: { poster: `/img/c${id}/poster`, backdrop: `/img/c${id}/backdrop` },
  count: 3,
  ...over,
});

const empty = { continueWatching: [], recentlyAdded: [], newEpisodes: [], collections: [], favorites: [], discover: [] };

const homeOnly = (home: object) => (c: Call) => (c.path === "/api/v1/home" ? { ...empty, ...home } : undefined);

const rowTitles = () => [...document.querySelectorAll(".row-title")].map((h) => h.textContent);

function rowNamed(name: string): HTMLElement {
  return screen.getByRole("region", { name });
}

describe("home rows", () => {
  it("shows the rows in order: continue, new episodes, collections, favorites, discover, recently added", async () => {
    mountApp(
      "/",
      homeOnly({
        continueWatching: [item(1, { progress: { positionS: 60, durationS: 600, watched: false } })],
        newEpisodes: [episode(2, 1, 2)],
        collections: [card(3)],
        favorites: [item(4)],
        discover: [item(5)],
        recentlyAdded: [item(6)],
      }),
    );
    await screen.findByRole("heading", { name: "Recently added" });
    expect(rowTitles()).toEqual(["Continue watching", "New episodes", "Collections", "Favorites", "Discover", "Recently added"]);
  });

  it("leaves out empty rows", async () => {
    mountApp("/", homeOnly({ favorites: [item(4)] }));
    await screen.findByRole("heading", { name: "Favorites" });
    expect(rowTitles()).toEqual(["Favorites"]);
    expect(screen.queryByText(/no titles yet/)).toBeNull();
  });

  it("works with a server that does not send the new rows", async () => {
    mountApp("/", (c) => (c.path === "/api/v1/home" ? { continueWatching: [], recentlyAdded: [item(6)] } : undefined));
    await screen.findByRole("heading", { name: "Recently added" });
    expect(rowTitles()).toEqual(["Recently added"]);
  });

  it("without continue watching the banner shows the first new episode", async () => {
    mountApp("/", homeOnly({ newEpisodes: [episode(23, 2, 3)], recentlyAdded: [item(6)] }));
    const banner = await screen.findByRole("region", { name: "Rings" });
    expect(within(banner).getByRole("link", { name: "More info" }).getAttribute("href")).toBe("/web/title/9");
  });

  it("shows the empty message only when every row is empty", async () => {
    mountApp("/", homeOnly({}));
    await screen.findByText(/no titles yet/);
  });

  it("a new episode is a wide card that plays it from the start, with a menu", async () => {
    mountApp("/", homeOnly({ newEpisodes: [episode(23, 2, 3)] }));
    await screen.findByRole("heading", { name: "New episodes" });
    const row = rowNamed("New episodes");
    const link = within(row).getByRole("link", { name: "Rings, Episode-3, S2 · E3, New" });
    expect(within(link).getByText("New").classList.contains("badge-accent")).toBe(true);
    expect(link.getAttribute("href")).toBe("/web/watch/23?t=0");
    expect(link.classList.contains("wide")).toBe(true);
    expect(within(row).getByRole("button", { name: "Options for Rings, Episode-3" })).toBeTruthy();
  });

  it("continue watching: an unstarted next episode shows no time left, a started one does", async () => {
    mountApp(
      "/",
      homeOnly({
        continueWatching: [
          episode(23, 2, 3, { progress: { positionS: 600, durationS: 3000, watched: false } }),
          episode(24, 2, 4),
          episode(25, 2, 5, { progress: { positionS: 0, durationS: 3000, watched: false } }),
        ],
      }),
    );
    await screen.findByRole("heading", { name: "Continue watching" });
    const row = rowNamed("Continue watching");
    expect(within(row).getByRole("link", { name: "Rings, Episode-3, S2 · E3, 40 min left" })).toBeTruthy();
    expect(within(row).getByRole("link", { name: "Rings, Episode-4, S2 · E4" })).toBeTruthy();
    expect(within(row).getByRole("link", { name: "Rings, Episode-5, S2 · E5" })).toBeTruthy();
    expect(row.textContent).not.toMatch(/\b0 min left/);
  });

  it("shows the still and overview of an unstarted new episode also when the profile hides spoilers", async () => {
    const ep = episode(23, 2, 3, { overview: "The twist.", images: { poster: "", backdrop: "", logo: "", still: "/img/23/still" } });
    mountApp("/", homeOnly({ newEpisodes: [ep], recentlyAdded: [item(6)] }), {
      profiles: [{ ...anna, hideSpoilers: true } as Profile],
      stored: anna,
    });
    await screen.findByRole("heading", { name: "New episodes" });
    // Home shows everything, as on the TV; spoilers stay hidden in a series' episode list.
    await waitFor(() => expect(document.querySelector('img[src*="/img/23/still"]')).not.toBeNull());
    expect(document.body.textContent).toContain("The twist.");
  });

  it("shows the still of a new episode with spoilers allowed", async () => {
    const ep = episode(23, 2, 3, { images: { poster: "", backdrop: "", logo: "", still: "/img/23/still" } });
    mountApp("/", homeOnly({ newEpisodes: [ep] }), { profiles: [{ ...anna, hideSpoilers: false } as Profile], stored: anna });
    await screen.findByRole("heading", { name: "New episodes" });
    await waitFor(() => expect(document.querySelector('img[src*="/img/23/still"]')).not.toBeNull());
  });

  it("a collection is a poster card with its name and number of films, linking to its page", async () => {
    mountApp("/", homeOnly({ collections: [card(4, { name: "Middle-earth", count: 3 })] }));
    await screen.findByRole("heading", { name: "Collections" });
    const row = rowNamed("Collections");
    const link = within(row).getByRole("link", { name: /^Middle-earth ?3 films$/ });
    expect(link.getAttribute("href")).toBe("/web/collection/4");
    expect(link.querySelector('img[src*="/img/c4/poster"]')).not.toBeNull();
    expect(within(row).queryByRole("button")).toBeNull();
  });

  it("a collection without a poster shows its name in the picture's place", async () => {
    mountApp("/", homeOnly({ collections: [card(4, { name: "Middle-earth", images: { poster: "", backdrop: "" } })] }));
    await screen.findByRole("heading", { name: "Collections" });
    const link = within(rowNamed("Collections")).getByRole("link", { name: /^Middle-earth ?3 films$/ });
    expect(link.querySelector("img")).toBeNull();
    expect(link.querySelector(".poster-fallback")?.textContent).toBe("Middle-earth");
  });

  it("favorites and discover are poster cards with the card menu", async () => {
    mountApp("/", homeOnly({ favorites: [item(4, { kind: "series", title: "Fav", favorite: true })], discover: [item(5, { title: "New to you", year: 2020 })] }));
    await screen.findByRole("heading", { name: "Discover" });
    const fav = within(rowNamed("Favorites")).getByRole("link", { name: /^Fav ?Series$/ });
    expect(fav.getAttribute("href")).toBe("/web/title/4");
    expect(within(rowNamed("Favorites")).getByRole("button", { name: "Options for Fav" })).toBeTruthy();
    const disc = within(rowNamed("Discover")).getByRole("link", { name: /^New to you ?Movie ?, ?2020$/ });
    expect(disc.getAttribute("href")).toBe("/web/title/5");
    expect(within(rowNamed("Discover")).getByRole("button", { name: "Options for New to you" })).toBeTruthy();
  });

  it("reloads the rows after marking a discover title watched", async () => {
    const user = userEvent.setup();
    let watched = false;
    const calls = mountApp("/", (c) => {
      if (c.path === "/api/v1/watched/5" && c.method === "PUT") {
        watched = true;
        return json(204, null);
      }
      if (c.path === "/api/v1/home") return { ...empty, favorites: [item(4)], discover: watched ? [] : [item(5, { title: "Pick" })] };
      return undefined;
    });
    await screen.findByRole("heading", { name: "Discover" });
    await user.click(screen.getByRole("button", { name: "Options for Pick" }));
    await user.click(screen.getByRole("menuitem", { name: "Mark as watched" }));
    await waitFor(() => expect(screen.queryByRole("heading", { name: "Discover" })).toBeNull());
    expect(calls.filter((c) => c.path === "/api/v1/home")).toHaveLength(2);
    expect(rowTitles()).toEqual(["Favorites"]);
  });
});

describe("collection page", () => {
  const saga: Collection = {
    id: 4,
    name: "Middle-earth",
    overview: "Hobbits and rings.",
    images: { poster: "/img/c4/poster", backdrop: "/img/c4/backdrop" },
    items: [item(31, { title: "First", year: 2001 }), item(32, { title: "Second", year: 2002 }), item(33, { title: "Third", year: 2003 })],
  };
  const routes = (extra?: (c: Call) => unknown) => (c: Call) => (c.path === "/api/v1/collections/4" ? saga : extra?.(c));

  it("shows the banner and the movies in the given order", async () => {
    const calls = mountApp("/collection/4", routes());
    const banner = await screen.findByRole("region", { name: "Middle-earth" });
    expect(within(banner).getByRole("heading", { level: 1, name: "Middle-earth" })).toBeTruthy();
    expect(banner.textContent).toContain("Hobbits and rings.");
    expect(banner.querySelector('img[src*="/img/c4/backdrop"]')).not.toBeNull();
    const list = screen.getByRole("list", { name: "Movies" });
    expect(within(list).getAllByRole("link").map((a) => a.getAttribute("href"))).toEqual(["/web/title/31", "/web/title/32", "/web/title/33"]);
    expect(within(list).getByRole("button", { name: "Options for Second" })).toBeTruthy();
    expect(calls.find((c) => c.path === "/api/v1/collections/4")?.authorization).toBe("Bearer ys_1");
  });

  it("shows placeholder posters while loading, one status for screen readers", async () => {
    mountApp("/collection/4", (c) => (c.path === "/api/v1/collections/4" ? new Promise(() => {}) : undefined));
    const status = await screen.findByRole("status", { name: "Loading" });
    expect(status.querySelectorAll(".grid .poster-image.skel").length).toBeGreaterThan(0);
    expect(status.firstElementChild?.getAttribute("aria-hidden")).toBe("true");
    expect(document.querySelector(".spinner")).toBeNull();
  });

  it("shows the home placeholders (banner and rows) while loading", async () => {
    mountApp("/", (c) => (c.path === "/api/v1/home" ? new Promise(() => {}) : undefined));
    const status = await screen.findByRole("status", { name: "Loading" });
    expect(status.querySelector(".banner.skel-banner")).not.toBeNull();
    expect(status.querySelectorAll(".row-list .wide-image.skel").length).toBeGreaterThan(0);
  });

  it("a failed load shows the error and tries again", async () => {
    const user = userEvent.setup();
    let fail = true;
    mountApp("/collection/4", (c) => {
      if (c.path !== "/api/v1/collections/4") return undefined;
      if (fail) {
        fail = false;
        return json(500, { code: "internal" });
      }
      return saga;
    });
    await user.click(await screen.findByRole("button", { name: "Try again" }));
    await screen.findByRole("region", { name: "Middle-earth" });
  });

  it("an unknown collection shows a message and a way home", async () => {
    mountApp("/collection/4", (c) => (c.path === "/api/v1/collections/4" ? json(404, { code: "item_not_found" }) : undefined));
    expect((await screen.findByRole("alert")).textContent).toBe("This collection isn't available");
    expect(screen.getByRole("link", { name: "Back to home" }).getAttribute("href")).toBe("/web");
  });

  it("a not_found error shows the message, not the generic error", async () => {
    mountApp("/collection/4", (c) => (c.path === "/api/v1/collections/4" ? json(404, { code: "not_found" }) : undefined));
    expect((await screen.findByRole("alert")).textContent).toBe("This collection isn't available");
  });

  it("a collection id that is not a number shows the message without asking the server", async () => {
    const calls = mountApp("/collection/abc", () => undefined);
    expect((await screen.findByRole("alert")).textContent).toBe("This collection isn't available");
    expect(calls.some((c) => c.path.startsWith("/api/v1/collections/"))).toBe(false);
  });

  it("Back on a directly opened collection goes home", async () => {
    const user = userEvent.setup();
    mountApp("/collection/4", routes((c) => (c.path === "/api/v1/home" ? { ...empty, recentlyAdded: [item(6)] } : undefined)));
    await user.click(await screen.findByRole("button", { name: "Back" }));
    await waitFor(() => expect(window.location.pathname).toBe("/web"));
  });

  it("Back after opening it from home goes back in history", async () => {
    const user = userEvent.setup();
    const back = vi.spyOn(window.history, "back").mockImplementation(() => {});
    mountApp("/", routes((c) => (c.path === "/api/v1/home" ? { ...empty, collections: [card(4, { name: "Middle-earth" })] } : undefined)));
    await user.click(await screen.findByRole("link", { name: /^Middle-earth ?3 films$/ }));
    await user.click(await screen.findByRole("button", { name: "Back" }));
    expect(back).toHaveBeenCalledTimes(1);
    expect(window.location.pathname).toBe("/web/collection/4");
  });
});
