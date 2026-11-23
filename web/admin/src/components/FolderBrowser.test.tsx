import { cleanup, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { createSignal } from "solid-js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Folder, FolderListing } from "../api/types";
import FolderBrowser, { nextAnnouncement } from "./FolderBrowser";

function folder(name: string, parent: string, over: Partial<Folder> = {}): Folder {
  return { name, path: `${parent}/${name}`, videoFiles: 0, videoFilesCapped: false, subfolders: 0, inUse: false, unreadable: false, ...over };
}

const root: FolderListing = {
  path: "/media",
  parent: null,
  folders: [
    folder("films", "/media", { videoFiles: 412 }),
    folder("series", "/media", { subfolders: 38 }),
    folder("kids", "/media", { videoFiles: 64, inUse: true }),
    folder("archive", "/media", { videoFiles: 10000, videoFilesCapped: true }),
    folder("locked", "/media", { unreadable: true }),
  ],
  truncated: true,
};

const films: FolderListing = {
  path: "/media/films",
  parent: "/media",
  folders: [folder("Alien (1979)", "/media/films", { videoFiles: 1 })],
  truncated: false,
};

let listings: Record<string, FolderListing>;
let requested: string[];
// GET /libraries: the paths of the existing libraries (undefined: the call fails).
let libraryPaths: string[] | undefined;

beforeEach(() => {
  requested = [];
  libraryPaths = [];
  listings = { "": root, "/media": root, "/media/films": films };
  vi.stubGlobal("fetch", async (url: string) => {
    if (new URL(url, "http://x").pathname.endsWith("/libraries")) {
      if (!libraryPaths) return new Response(JSON.stringify({ error: "boom", code: "internal_error" }), { status: 500 });
      const libs = libraryPaths.map((path, i) => ({ id: i + 1, kind: "movies", path }));
      return new Response(JSON.stringify(libs), { status: 200 });
    }
    const q = new URL(url, "http://x").searchParams.get("path") ?? "";
    requested.push(q);
    const l = listings[q];
    if (!l) return new Response(JSON.stringify({ error: "outside", code: "path_outside_media" }), { status: 400 });
    return new Response(JSON.stringify(l), { status: 200 });
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function renderBrowser(initial = "", ignorePath?: string) {
  const [value, setValue] = createSignal(initial);
  const onChange = vi.fn((p: string) => setValue(p));
  render(() => <FolderBrowser value={value()} onChange={onChange} ignorePath={ignorePath} />);
  return { value, onChange, user: userEvent.setup() };
}

describe("FolderBrowser", () => {
  it("navigates into a folder and back up via the breadcrumb", async () => {
    const { value, onChange, user } = renderBrowser();
    await user.click(await screen.findByRole("button", { name: /^films/ }));
    expect(onChange).toHaveBeenCalledWith("/media/films");
    expect(value()).toBe("/media/films");
    expect(await screen.findByRole("button", { name: /Alien \(1979\)/ })).toBeTruthy();
    const crumbs = screen.getByRole("navigation", { name: "Location" });
    await user.click(within(crumbs).getByRole("button", { name: "/media" }));
    expect(await screen.findByRole("button", { name: /^films/ })).toBeTruthy();
    expect(requested).toEqual(["", "/media/films", "/media"]);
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
    expect(screen.getByText("Folder /media, 5 folders")).toBeTruthy();
  });

  it("shows counts, in-use and unreadable folders and the truncated note", async () => {
    renderBrowser();
    const films = await screen.findByRole("button", { name: /^films/ });
    expect(films.textContent).toContain("412 video files");
    expect(screen.getByRole("button", { name: /^series/ }).textContent).toContain("38 folders");
    const kids = screen.getByRole("button", { name: /^kids/ }) as HTMLButtonElement;
    expect(kids.disabled).toBe(true);
    expect(kids.textContent).toContain("In use");
    expect(screen.getByRole("button", { name: /^archive/ }).textContent).toContain("10000+ video files");
    const locked = screen.getByRole("button", { name: /^locked/ }) as HTMLButtonElement;
    expect(locked.disabled).toBe(true);
    expect(locked.textContent).toContain("Can't be read");
    expect(screen.getByText("Only the first 500 folders are shown.")).toBeTruthy();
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
      folders: [folder("Cartoons", "/media/kids", { videoFiles: 3, inUse: true })],
      truncated: false,
    };
    const { user, onChange } = renderBrowser("", "/media/kids");
    const kids = await screen.findByRole("button", { name: /kids/ });
    expect((kids as HTMLButtonElement).disabled).toBe(false);
    expect(within(kids).queryByText("In use")).toBeNull();
    await user.click(kids);
    expect(onChange).toHaveBeenCalledWith("/media/kids");
    const cartoons = await screen.findByRole("button", { name: /Cartoons/ });
    expect((cartoons as HTMLButtonElement).disabled).toBe(false);
  });

  it("chooses the shown folder with Use this folder", async () => {
    const { user, onChange } = renderBrowser();
    await screen.findByRole("button", { name: /films/ });
    await user.click(screen.getByRole("button", { name: "Use this folder" }));
    expect(onChange).toHaveBeenCalledWith("/media");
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
    const { user, onChange } = renderBrowser();
    await screen.findByRole("button", { name: /^films/ });
    await waitFor(() => expect(useThis().disabled).toBe(true));
    expect(within(head()).getByText("In use")).toBeTruthy();
    await user.click(useThis());
    expect(onChange).not.toHaveBeenCalled();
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
