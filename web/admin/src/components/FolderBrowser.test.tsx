import { cleanup, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Folder, FolderListing } from "../api/types";
import FolderBrowser, { nextAnnouncement } from "./FolderBrowser";

function folder(name: string, parent: string, over: Partial<Folder> = {}): Folder {
  return { name, path: `${parent}/${name}`, hasSubfolders: false, inUse: false, ...over };
}

const root: FolderListing = {
  path: "/media",
  parent: null,
  folders: [
    folder("films", "/media", { hasSubfolders: true }),
    folder("series", "/media", { hasSubfolders: true }),
    folder("kids", "/media", { inUse: true }),
    folder("archive", "/media"),
  ],
  videoFiles: 0,
  subfolders: 4,
  truncated: true,
};

const films: FolderListing = {
  path: "/media/films",
  parent: "/media",
  folders: [folder("Alien (1979)", "/media/films")],
  videoFiles: 3,
  subfolders: 1,
  truncated: false,
};

let listings: Record<string, FolderListing>;
// The path and q of every GET /folders.
let requested: string[];
let queries: { path: string; q: string }[];
// GET /libraries: the paths of the existing libraries (undefined: the call fails).
let libraryPaths: string[] | undefined;
// GET /folders answers for these paths (with q "") wait until released.
let gates: Record<string, Promise<void> | undefined>;

beforeEach(() => {
  requested = [];
  queries = [];
  gates = {};
  libraryPaths = [];
  listings = { "": root, "/media": root, "/media/films": films };
  vi.stubGlobal("fetch", async (url: string) => {
    if (new URL(url, "http://x").pathname.endsWith("/libraries")) {
      if (!libraryPaths) return new Response(JSON.stringify({ error: "boom", code: "internal_error" }), { status: 500 });
      const libs = libraryPaths.map((path, i) => ({ id: i + 1, kind: "movies", path }));
      return new Response(JSON.stringify(libs), { status: 200 });
    }
    const params = new URL(url, "http://x").searchParams;
    const path = params.get("path") ?? "";
    const q = params.get("q") ?? "";
    requested.push(path);
    queries.push({ path, q });
    if (q === "" && gates[path]) await gates[path];
    const l = listings[path];
    if (!l) return new Response(JSON.stringify({ error: "outside", code: "path_outside_media" }), { status: 400 });
    const folders = l.folders.filter((f) => f.name.toLowerCase().includes(q.toLowerCase()));
    return new Response(JSON.stringify({ ...l, folders, truncated: q ? false : l.truncated }), { status: 200 });
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function renderBrowser(initial = "", ignorePath?: string, extra: { onClose?: () => void; focusFilter?: boolean } = {}) {
  const onChoose = vi.fn();
  render(() => <FolderBrowser value={initial} onChoose={onChoose} ignorePath={ignorePath} {...extra} />);
  return { onChoose, user: userEvent.setup() };
}

describe("FolderBrowser", () => {
  it("opens a folder on a click without choosing it, and goes back up via the breadcrumb", async () => {
    const { onChoose, user } = renderBrowser();
    await user.click(await screen.findByRole("button", { name: /^films/ }));
    expect(await screen.findByRole("button", { name: /Alien \(1979\)/ })).toBeTruthy();
    expect(onChoose).not.toHaveBeenCalled();
    const crumbs = screen.getByRole("navigation", { name: "Location" });
    await user.click(within(crumbs).getByRole("button", { name: "/media" }));
    expect(await screen.findByRole("button", { name: /^films/ })).toBeTruthy();
    expect(requested).toEqual(["", "/media/films", "/media"]);
  });

  it("shows what the shown folder itself holds", async () => {
    const { user } = renderBrowser();
    expect(await screen.findByText("4 folders · 0 video files here")).toBeTruthy();
    await user.click(await screen.findByRole("button", { name: /^films/ }));
    expect(await screen.findByText("1 folder · 3 video files here")).toBeTruthy();
  });

  it("moves focus into the new listing and announces it after navigating", async () => {
    const { user } = renderBrowser();
    const filmsRow = await screen.findByRole("button", { name: /^films/ });
    // The initial load does not take the focus.
    expect(document.activeElement).toBe(document.body);
    filmsRow.focus();
    await user.keyboard("{Enter}");
    const alien = await screen.findByRole("button", { name: /Alien \(1979\)/ });
    await waitFor(() => expect(document.activeElement).toBe(alien));
    expect(screen.getByText("Folder /media/films, 1 folder")).toBeTruthy();
    const crumbs = screen.getByRole("navigation", { name: "Location" });
    await user.click(within(crumbs).getByRole("button", { name: "/media" }));
    // The first enabled row of /media.
    await waitFor(() => expect(document.activeElement?.textContent).toMatch(/^films/));
    expect(screen.getByText("Folder /media, 4 folders")).toBeTruthy();
  });

  it("shows in-use folders, which can't be opened, and the truncated note", async () => {
    libraryPaths = ["/media/kids"];
    renderBrowser();
    await screen.findByRole("button", { name: /^films/ });
    const kids = screen.getByRole("button", { name: /^kids/ }) as HTMLButtonElement;
    expect(kids.disabled).toBe(true);
    expect(kids.textContent).toContain("In use");
    expect(screen.getByText("Only the first 1000 folders are shown. Type in the filter to find the others.")).toBeTruthy();
  });

  it("opens a folder that only contains a library, and offers the folders beside it", async () => {
    libraryPaths = ["/media/media/movies"];
    listings[""] = listings["/media"] = {
      ...root,
      folders: [folder("media", "/media", { hasSubfolders: true, inUse: true })],
      subfolders: 1,
      truncated: false,
    };
    listings["/media/media"] = {
      path: "/media/media",
      parent: "/media",
      folders: [folder("movies", "/media/media", { inUse: true }), folder("tv", "/media/media")],
      videoFiles: 0,
      subfolders: 2,
      truncated: false,
    };
    listings["/media/media/tv"] = { path: "/media/media/tv", parent: "/media/media", folders: [], videoFiles: 4, subfolders: 0, truncated: false };
    const { user, onChoose } = renderBrowser();
    const media = (await screen.findByRole("button", { name: /^media/ })) as HTMLButtonElement;
    await waitFor(() => expect(requested).toContain(""));
    await new Promise((r) => setTimeout(r, 20));
    expect(media.disabled).toBe(false);
    expect(within(media).queryByText("In use")).toBeNull();
    expect(media.querySelector(".folder-more")).not.toBeNull();
    await user.click(media);
    // The library itself can't be opened; the folder beside it can.
    const movies = (await screen.findByRole("button", { name: /^movies/ })) as HTMLButtonElement;
    expect(movies.disabled).toBe(true);
    expect(movies.textContent).toContain("In use");
    // /media/media contains the library: not choosable itself.
    expect((screen.getByRole("button", { name: "Use this folder" }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(screen.getByRole("button", { name: /^tv/ }));
    await screen.findByText("0 folders · 4 video files here");
    const useThis = screen.getByRole("button", { name: "Use this folder" }) as HTMLButtonElement;
    expect(useThis.disabled).toBe(false);
    await user.click(useThis);
    expect(onChoose).toHaveBeenCalledWith("/media/media/tv");
  });

  it("can't open a folder inside a library", async () => {
    // Started inside the library (stored with a trailing slash).
    libraryPaths = ["/media/films/"];
    renderBrowser("/media/films");
    const alien = (await screen.findByRole("button", { name: /Alien \(1979\)/ })) as HTMLButtonElement;
    await waitFor(() => expect(alien.disabled).toBe(true));
    expect(alien.textContent).toContain("In use");
  });

  it("keeps the server's in-use folders closed while the libraries are unknown", async () => {
    libraryPaths = undefined;
    renderBrowser();
    await screen.findByRole("button", { name: /^films/ });
    await new Promise((r) => setTimeout(r, 20));
    expect((screen.getByRole("button", { name: /^kids/ }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("marks folders that have subfolders", async () => {
    renderBrowser();
    const films = await screen.findByRole("button", { name: /^films/ });
    expect(films.querySelector(".folder-more")).not.toBeNull();
    expect(screen.getByRole("button", { name: /^archive/ }).querySelector(".folder-more")).toBeNull();
  });

  it("filters the shown folder on the server", async () => {
    const { user } = renderBrowser();
    await screen.findByRole("button", { name: /^films/ });
    await user.type(screen.getByRole("searchbox", { name: "Filter folders" }), "SER");
    await waitFor(() => expect(screen.queryByRole("button", { name: /^films/ })).toBeNull());
    expect(screen.getByRole("button", { name: /^series/ })).toBeTruthy();
    expect(queries.at(-1)).toEqual({ path: "/media", q: "SER" });
    // Typing is debounced: one request for the whole word.
    expect(queries.filter((x) => x.q !== "").length).toBe(1);
    // The focus stays in the filter box.
    expect(document.activeElement).toBe(screen.getByRole("searchbox", { name: "Filter folders" }));
  });

  it("says when nothing matches the filter, and clears it when another folder opens", async () => {
    const { user } = renderBrowser();
    await screen.findByRole("button", { name: /^films/ });
    const box = screen.getByRole("searchbox", { name: "Filter folders" }) as HTMLInputElement;
    await user.type(box, "zzz{Enter}");
    expect(await screen.findByText("No folders match “zzz”.")).toBeTruthy();
    await user.clear(box);
    await user.type(box, "fil{Enter}");
    await user.click(await screen.findByRole("button", { name: /^films/ }));
    await screen.findByRole("button", { name: /Alien \(1979\)/ });
    expect(box.value).toBe("");
    expect(queries.at(-1)).toEqual({ path: "/media/films", q: "" });
  });

  it("filters the folder being opened, and drops the late answer of the navigation", async () => {
    listings["/media/films"] = { ...films, folders: [folder("Alien (1979)", "/media/films"), folder("Blade Runner (1982)", "/media/films")], subfolders: 2 };
    let release!: () => void;
    gates["/media/films"] = new Promise<void>((r) => (release = r));
    const { user } = renderBrowser();
    await user.click(await screen.findByRole("button", { name: /^films/ }));
    await waitFor(() => expect(requested).toContain("/media/films"));
    // The navigation is still loading: the filter is for /media/films.
    await user.type(screen.getByRole("searchbox", { name: "Filter folders" }), "blade{Enter}");
    expect(await screen.findByRole("button", { name: /Blade Runner/ })).toBeTruthy();
    expect(queries.filter((x) => x.q !== "").every((x) => x.path === "/media/films")).toBe(true);
    // The unfiltered answer of the navigation arrives late and is dropped.
    release();
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.queryByRole("button", { name: /Alien/ })).toBeNull();
    expect(screen.getByRole("button", { name: /Blade Runner/ })).toBeTruthy();
  });

  it("focuses the filter box when asked, and closes on Escape", async () => {
    const onClose = vi.fn();
    const { user } = renderBrowser("", undefined, { onClose, focusFilter: true });
    await screen.findByRole("button", { name: /^films/ });
    const box = screen.getByRole("searchbox", { name: "Filter folders" });
    expect(document.activeElement).toBe(box);
    const outer = vi.fn();
    document.body.addEventListener("keydown", outer);
    await user.keyboard("{Escape}");
    document.body.removeEventListener("keydown", outer);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(outer).not.toHaveBeenCalled();
  });

  it("starts at the value when it is inside the media folder", async () => {
    renderBrowser("/media/films");
    expect(await screen.findByRole("button", { name: /Alien \(1979\)/ })).toBeTruthy();
  });

  it("starts at the media folder when the value is outside it", async () => {
    renderBrowser("/mnt/user/films");
    expect(await screen.findByRole("button", { name: /^films/ })).toBeTruthy();
    await waitFor(() => expect(requested).not.toContain("/mnt/user/films"));
  });

  it("does not mark the edited library's own folder or folders inside it as in use", async () => {
    listings["/media/kids"] = {
      path: "/media/kids",
      parent: "/media",
      folders: [folder("Cartoons", "/media/kids", { inUse: true })],
      videoFiles: 0,
      subfolders: 1,
      truncated: false,
    };
    const { user } = renderBrowser("", "/media/kids");
    const kids = await screen.findByRole("button", { name: /kids/ });
    expect((kids as HTMLButtonElement).disabled).toBe(false);
    expect(within(kids).queryByText("In use")).toBeNull();
    await user.click(kids);
    const cartoons = await screen.findByRole("button", { name: /Cartoons/ });
    expect((cartoons as HTMLButtonElement).disabled).toBe(false);
  });

  it("chooses the shown folder with Use this folder", async () => {
    const { user, onChoose } = renderBrowser();
    await user.click(await screen.findByRole("button", { name: /^films/ }));
    await screen.findByRole("button", { name: /Alien \(1979\)/ });
    await user.click(screen.getByRole("button", { name: "Use this folder" }));
    expect(onChoose).toHaveBeenCalledWith("/media/films");
  });

  it("changes the live region text when the same announcement repeats", async () => {
    // A server that answers a subfolder with the folder itself: the same
    // announcement twice in a row.
    listings["/media/films/Alien (1979)"] = films;
    const { user } = renderBrowser();
    await user.click(await screen.findByRole("button", { name: /^films/ }));
    await screen.findByRole("button", { name: /Alien \(1979\)/ });
    const live = await screen.findByText("Folder /media/films, 1 folder");
    const first = live.textContent;
    await user.click(screen.getByRole("button", { name: /Alien \(1979\)/ }));
    await waitFor(() => expect(requested).toContain("/media/films/Alien (1979)"));
    await waitFor(() => expect(live.textContent).not.toBe(first));
    expect(live.textContent?.replace(/\u200b/g, "")).toBe("Folder /media/films, 1 folder");
  });
});

describe("FolderBrowser Use this folder", () => {
  const useThis = () => screen.getByRole("button", { name: "Use this folder" }) as HTMLButtonElement;
  const head = () => useThis().parentElement!;

  it("is disabled with the In use hint when the shown folder contains a library", async () => {
    libraryPaths = ["/media/kids"];
    const { user, onChoose } = renderBrowser();
    await screen.findByRole("button", { name: /^films/ });
    await waitFor(() => expect(useThis().disabled).toBe(true));
    expect(within(head()).getByText("In use")).toBeTruthy();
    await user.click(useThis());
    expect(onChoose).not.toHaveBeenCalled();
  });

  it("is disabled when the shown folder is a library or inside one", async () => {
    libraryPaths = ["/media/films"];
    renderBrowser("/media/films");
    await screen.findByRole("button", { name: /Alien \(1979\)/ });
    await waitFor(() => expect(useThis().disabled).toBe(true));
    cleanup();
    libraryPaths = ["/media"];
    renderBrowser("/media/films");
    await screen.findByRole("button", { name: /Alien \(1979\)/ });
    await waitFor(() => expect(useThis().disabled).toBe(true));
  });

  it("ignores the edited library's own folder", async () => {
    libraryPaths = ["/media/kids"];
    renderBrowser("", "/media/kids");
    await screen.findByRole("button", { name: /^films/ });
    await waitFor(() => expect(requested).toContain(""));
    await new Promise((r) => setTimeout(r, 20));
    expect(useThis().disabled).toBe(false);
    expect(within(head()).queryByText("In use")).toBeNull();
  });

  it("ignores the edited library's own folder whatever its trailing slash", async () => {
    for (const [lib, ignore] of [
      ["/media/kids", "/media/kids/"],
      ["/media/kids/", "/media/kids"],
    ]) {
      libraryPaths = [lib];
      renderBrowser("", ignore);
      await screen.findByRole("button", { name: /^films/ });
      await new Promise((r) => setTimeout(r, 20));
      expect(useThis().disabled).toBe(false);
      cleanup();
    }
  });

  it("sees a library stored with a trailing slash as the shown folder", async () => {
    libraryPaths = ["/media/films/"];
    renderBrowser("/media/films");
    await screen.findByRole("button", { name: /Alien \(1979\)/ });
    await waitFor(() => expect(useThis().disabled).toBe(true));
  });

  it("compares whole folder names, not text prefixes", async () => {
    libraryPaths = ["/media/films2", "/media/film"];
    renderBrowser("/media/films");
    await screen.findByRole("button", { name: /Alien \(1979\)/ });
    await new Promise((r) => setTimeout(r, 20));
    expect(useThis().disabled).toBe(false);
  });

  it("stays enabled when the libraries can't be loaded (the server checks on save)", async () => {
    libraryPaths = undefined;
    renderBrowser();
    await screen.findByRole("button", { name: /^films/ });
    await new Promise((r) => setTimeout(r, 20));
    expect(useThis().disabled).toBe(false);
  });
});

describe("nextAnnouncement", () => {
  it("returns new text as it is", () => {
    expect(nextAnnouncement("", "A")).toBe("A");
    expect(nextAnnouncement("A", "B")).toBe("B");
  });

  it("makes a repeat differ from the text before it", () => {
    const second = nextAnnouncement("A", "A");
    expect(second).not.toBe("A");
    expect(second.replace(/\u200b/g, "")).toBe("A");
    expect(nextAnnouncement(second, "A")).toBe("A");
  });
});
