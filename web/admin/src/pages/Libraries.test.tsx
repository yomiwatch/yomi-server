import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { createRoot, createSignal } from "solid-js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { FolderListing, Library, Status } from "../api/types";
import { forgetServerInfo } from "../auth";
import { setLang } from "../i18n";
import { createSettle, scanSettleMs } from "./Libraries";
import { meta } from "../test-meta";

type Reply = [number, unknown?];

let routes: Record<string, (body: unknown) => Reply | Promise<Reply>>;
let calls: string[];
let bodies: Record<string, unknown>;

const minutesAgo = (n: number) => new Date(Date.now() - n * 60_000).toISOString();

const idle: Status = {
  ok: true,
  problems: [],
  version: "1.2.3",
  counts: { movies: 412, series: 38, episodes: 1204 },
  watching: [],
  hardware: { kind: "cpu", h264: true, hevc: true, speed4K: 0, mode: "auto" },
  connect: null,
  scans: [{ libraryId: 3, phase: "probing", done: 16, total: 25 }],
  enrichment: { running: false, done: 0, total: 0 },
};

let libraries: Library[];

beforeEach(() => {
  calls = [];
  bodies = {};
  libraries = [
    {
      id: 1,
      kind: "movies",
      path: "/media/films",
      itemCount: 412,
      scanning: false,
      progress: null,
      lastScanAt: minutesAgo(2),
      lastScanResult: { added: 1, updated: 0, removed: 0, problems: 0 },
    },
    {
      id: 2,
      kind: "movies",
      path: "/media/kids",
      itemCount: 7,
      scanning: false,
      progress: null,
      lastScanAt: minutesAgo(5),
      lastScanResult: { error: "scan_failed" },
    },
    { id: 3, kind: "series", path: "/media/series", itemCount: 38, scanning: true, progress: 0.64, lastScanAt: null, lastScanResult: null },
  ];
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }],
    "GET /settings": () => [200, { serverName: "Home server", customUrl: "", onboardingDone: true }],
    "GET /status": () => [200, idle],
    "GET /libraries": () => [200, libraries],
    "POST /libraries/3/scan/stop": () => [204],
    "DELETE /libraries/1": () => [204],
  };
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const path = url.replace("/admin/api/v1", "");
    const method = init.method ?? "GET";
    const key = `${method} ${path}`;
    calls.push(key);
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    if (body !== undefined) bodies[key] = body;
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

function start(path = "/admin/libraries") {
  window.history.replaceState(null, "", path);
  render(() => <App />);
}

function libraryCard(name: string) {
  return screen.getByRole("region", { name });
}

describe("Libraries", () => {
  it("lists the libraries with their last scan and a scanning one with Stop", async () => {
    start();
    expect(await screen.findByRole("heading", { level: 1, name: "Libraries" })).toBeTruthy();

    const films = await screen.findByRole("region", { name: "Movies (films)" });
    expect(within(films).getByText("/media/films")).toBeTruthy();
    expect(within(films).getByText(meta("412 movies", "last scanned 2 minutes ago"))).toBeTruthy();
    expect(within(films).getByRole("button", { name: "Scan now" })).toBeTruthy();
    expect(within(films).queryByRole("button", { name: "Stop" })).toBeNull();

    const kids = libraryCard("Movies (kids)");
    expect(within(kids).getByText(meta("7 movies", "Scan failed"))).toBeTruthy();

    const series = libraryCard("Series");
    // The list shows without waiting for GET /status; the scan follows with it.
    expect(await within(series).findByText(meta("Reading files", "16 of 25"))).toBeTruthy();
    expect((series.querySelector(".progress-bar") as HTMLElement).style.width).toBe("64%");
    expect(within(series).getByRole("button", { name: "Stop" })).toBeTruthy();
    expect(within(series).queryByRole("button", { name: "Scan now" })).toBeNull();
  });

  it("updates the last scan time when the server's clock arrives", async () => {
    // The server's clock is an hour behind; its status answers after the list.
    const serverNow = Date.now() - 3_600_000;
    libraries[0].lastScanAt = new Date(serverNow - 2 * 60_000).toISOString();
    let release!: () => void;
    const statusHeld = new Promise<void>((r) => (release = r));
    routes["GET /status"] = async () => {
      await statusHeld;
      return [200, { ...idle, now: new Date(serverNow).toISOString() }];
    };
    start();
    const films = await screen.findByRole("region", { name: "Movies (films)" });
    expect(within(films).getByText(meta("412 movies", "last scanned 1 hour ago"))).toBeTruthy();
    release();
    expect(await within(films).findByText(meta("412 movies", "last scanned 2 minutes ago"))).toBeTruthy();
  });

  it("stops a running scan", async () => {
    start();
    const series = await screen.findByRole("region", { name: "Series" });
    fireEvent.click(within(series).getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(calls).toContain("POST /libraries/3/scan/stop"));
  });

  it("deletes a library only after confirming", async () => {
    start();
    const films = await screen.findByRole("region", { name: "Movies (films)" });
    fireEvent.click(within(films).getByRole("button", { name: "Delete" }));

    const dialog = await screen.findByRole("dialog", { name: "Delete library?" });
    expect(within(dialog).getByText(/\/media\/films/)).toBeTruthy();
    expect(calls).not.toContain("DELETE /libraries/1");

    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(calls).toContain("DELETE /libraries/1"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.queryByRole("region", { name: "Movies (films)" })).toBeNull();
  });

  it("shows library_scanning when deleting a scanning library", async () => {
    routes["DELETE /libraries/3"] = () => [409, { error: "library is scanning", code: "library_scanning" }];
    start();
    const series = await screen.findByRole("region", { name: "Series" });
    fireEvent.click(within(series).getByRole("button", { name: "Delete" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete library?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    expect(await within(dialog).findByText("This library is being scanned right now. Try again when it's done.")).toBeTruthy();
  });

  it("speaks Dutch", async () => {
    setLang("nl");
    start();
    const films = await screen.findByRole("region", { name: "Films (films)" });
    expect(within(films).getByText(meta("412 films", "laatst gescand 2 minuten geleden"))).toBeTruthy();
    // Unrecognised and unrated titles are handled in Movies and Series.
    expect(screen.queryByRole("heading", { name: "Niet herkend" })).toBeNull();
    expect(screen.queryByRole("heading", { name: "Zonder leeftijdskeuring" })).toBeNull();
    expect(calls).not.toContain("GET /unmatched");
  });

  it("keeps the libraries and offers a retry when a reload fails", async () => {
    start();
    const series = await screen.findByRole("region", { name: "Series" });
    routes["GET /libraries"] = () => [500, { error: "boom", code: "internal_error" }];
    fireEvent.click(within(series).getByRole("button", { name: "Stop" }));
    expect(await screen.findByText(/^Couldn't refresh/)).toBeTruthy();
    expect(screen.getByRole("region", { name: "Movies (films)" })).toBeTruthy();
    libraries = libraries.filter((l) => l.id !== 1);
    routes["GET /libraries"] = () => [200, libraries];
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.queryByRole("region", { name: "Movies (films)" })).toBeNull());
    expect(screen.queryByText(/^Couldn't refresh/)).toBeNull();
  });

  it("keeps Scan now busy until the status shows the scan", async () => {
    let started = false;
    routes["POST /libraries/1/scan"] = () => [204];
    // The server reports the scan a little later than the POST returns.
    routes["GET /status"] = () => [
      200,
      started ? { ...idle, scans: [...idle.scans, { libraryId: 1, phase: "walking", done: 5, total: null }] } : idle,
    ];
    routes["GET /libraries"] = () => [200, libraries.map((l) => (l.id === 1 && started ? { ...l, scanning: true, progress: null } : l))];
    start();
    const films = await screen.findByRole("region", { name: "Movies (films)" });
    const before = calls.length;
    fireEvent.click(within(films).getByRole("button", { name: "Scan now" }));
    await waitFor(() => expect(calls.slice(before)).toContain("POST /libraries/1/scan"));
    // The status and the list after the POST still show no scan…
    await waitFor(() => expect(calls.slice(calls.indexOf("POST /libraries/1/scan"))).toContain("GET /status"));
    await waitFor(() => expect(calls.slice(calls.indexOf("POST /libraries/1/scan"))).toContain("GET /libraries"));
    await new Promise((r) => setTimeout(r, 20));
    // …so the button stays busy instead of flickering to Stop and back, and
    // the card shows the scan as queued meanwhile.
    const button = within(films).getByRole("button", { name: "Scan now" });
    expect(button.getAttribute("aria-busy")).toBe("true");
    expect(within(films).getByText("Queued")).toBeTruthy();
    expect(films.querySelector(".progress-indeterminate")).not.toBeNull();
    started = true;
    await waitFor(() => expect(within(films).getByRole("button", { name: "Stop" }).getAttribute("aria-busy")).toBeNull(), { timeout: 5000 });
    expect(within(films).getByRole("button", { name: "Stop" })).toBe(button);
    expect(within(films).getByText(meta("Looking for files", "5 found"))).toBeTruthy();
  });

  it("shows activity as soon as Scan now is clicked", async () => {
    let answer!: (r: Reply) => void;
    routes["POST /libraries/1/scan"] = () => new Promise<Reply>((resolve) => (answer = resolve));
    start();
    const films = await screen.findByRole("region", { name: "Movies (films)" });
    fireEvent.click(within(films).getByRole("button", { name: "Scan now" }));
    expect(await within(films).findByText("Queued")).toBeTruthy();
    expect(films.querySelector(".progress-indeterminate")).not.toBeNull();
    answer([202, { status: "started" }]);
  });

  it("keeps Stop busy until the status shows the scan has ended", async () => {
    let stopped = false;
    routes["GET /status"] = () => [200, stopped ? { ...idle, scans: [] } : idle];
    routes["GET /libraries"] = () => [200, libraries.map((l) => (l.id === 3 && stopped ? { ...l, scanning: false, progress: null } : l))];
    start();
    const series = await screen.findByRole("region", { name: "Series" });
    fireEvent.click(within(series).getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(calls).toContain("POST /libraries/3/scan/stop"));
    await waitFor(() => expect(calls.slice(calls.indexOf("POST /libraries/3/scan/stop"))).toContain("GET /status"));
    await new Promise((r) => setTimeout(r, 20));
    expect(within(series).getByRole("button", { name: "Stop" }).getAttribute("aria-busy")).toBe("true");
    stopped = true;
    await waitFor(() => expect(within(series).getByRole("button", { name: "Scan now" }).getAttribute("aria-busy")).toBeNull(), { timeout: 5000 });
  });

});

describe("createSettle", () => {
  it("waits until the actual state matches, or gives up after the timeout", () => {
    vi.useFakeTimers();
    try {
      const { settle, setActual, dispose } = createRoot((dispose) => {
        const [actual, setActual] = createSignal<boolean | undefined>(false);
        return { settle: createSettle(actual), setActual, dispose };
      });
      expect(settle.waiting()).toBe(false);
      settle.expect(true);
      expect(settle.waiting()).toBe(true);
      setActual(undefined);
      expect(settle.waiting()).toBe(true);
      setActual(true);
      expect(settle.waiting()).toBe(false);

      settle.expect(false);
      expect(settle.waiting()).toBe(true);
      vi.advanceTimersByTime(scanSettleMs - 1);
      expect(settle.waiting()).toBe(true);
      vi.advanceTimersByTime(1);
      expect(settle.waiting()).toBe(false);
      dispose();
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("Libraries unsaved changes", () => {
  it("asks before discarding a changed library folder", async () => {
    start();
    const films = await screen.findByRole("region", { name: "Movies (films)" });
    fireEvent.click(within(films).getByRole("button", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit library" });
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Folder" }), { target: { value: "/media/other" } });
    fireEvent.keyDown(dialog, { key: "Escape" });
    const ask = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(ask).getByRole("button", { name: "Keep editing" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Discard changes?" })).toBeNull());
    expect((within(dialog).getByRole("textbox", { name: "Folder" }) as HTMLInputElement).value).toBe("/media/other");
  });

  it("Escape in the folder picker closes only the picker, and Use this folder keeps an unchanged path", async () => {
    const films: FolderListing = { path: "/media/films", parent: "/media", folders: [], videoFiles: 412, subfolders: 0, truncated: false };
    routes["GET /folders"] = () => [200, { path: "/media", parent: null, folders: [], videoFiles: 0, subfolders: 3, truncated: false }];
    routes["GET /folders?path=%2Fmedia%2Ffilms"] = () => [200, films];
    const user = userEvent.setup();
    start();
    const card = await screen.findByRole("region", { name: "Movies (films)" });
    await user.click(within(card).getByRole("button", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit library" });
    const browse = within(dialog).getByRole("button", { name: "Browse" });
    await user.click(browse);
    // Browse moves the focus into the picker.
    const box = await within(dialog).findByRole("searchbox", { name: "Filter folders" });
    expect(document.activeElement).toBe(box);
    await user.keyboard("{Escape}");
    expect(within(dialog).queryByRole("searchbox", { name: "Filter folders" })).toBeNull();
    expect(screen.getByRole("dialog", { name: "Edit library" })).toBe(dialog);
    expect(screen.queryByRole("dialog", { name: "Discard changes?" })).toBeNull();
    expect(document.activeElement).toBe(browse);

    // The picker starts at the library's own folder; choosing it again
    // confirms it without changing anything.
    await user.click(browse);
    await within(dialog).findByText("0 folders, 412 video files here");
    await user.click(within(dialog).getByRole("button", { name: "Use this folder" }));
    expect((within(dialog).getByRole("textbox", { name: "Folder" }) as HTMLInputElement).value).toBe("/media/films");
    expect(within(dialog).getByText("Chosen: /media/films")).toBeTruthy();
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Save and scan" }));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("closes the library dialog at once when nothing changed", async () => {
    start();
    const films = await screen.findByRole("region", { name: "Movies (films)" });
    fireEvent.click(within(films).getByRole("button", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit library" });
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});

describe("Add library: households", () => {
  const households = [
    { id: 1, name: "Home", profileCount: 1, deviceCount: 1, libraryIds: [1, 2, 3] },
    { id: 2, name: "Grandma", profileCount: 1, deviceCount: 0, libraryIds: [] },
  ];

  async function openAdd(): Promise<HTMLElement> {
    start();
    fireEvent.click(await screen.findByRole("button", { name: "Add library" }));
    return screen.findByRole("dialog", { name: "Add library" });
  }

  it("asks which households see a new library, all checked", async () => {
    routes["GET /households"] = () => [200, households];
    routes["POST /libraries"] = () => [201, { id: 4, kind: "movies", path: "/media/more", itemCount: 0, scanning: false, progress: null, lastScanAt: null, lastScanResult: null }];
    routes["POST /libraries/4/scan"] = () => [204];
    const dialog = await openAdd();
    const grandma = (await within(dialog).findByRole("checkbox", { name: "Grandma" })) as HTMLInputElement;
    expect((within(dialog).getByRole("checkbox", { name: "Home" }) as HTMLInputElement).checked).toBe(true);
    expect(grandma.checked).toBe(true);
    fireEvent.click(grandma);
    fireEvent.input(within(dialog).getByLabelText("Folder"), { target: { value: "/media/more" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add and scan" }));
    await waitFor(() => expect(bodies["POST /libraries"]).toEqual({ kind: "movies", path: "/media/more", householdIds: [1] }));
  });

  it("doesn't ask with a single household", async () => {
    routes["GET /households"] = () => [200, [households[0]]];
    const dialog = await openAdd();
    await waitFor(() => expect(calls).toContain("GET /households"));
    expect(within(dialog).queryByRole("checkbox")).toBeNull();
  });
});
