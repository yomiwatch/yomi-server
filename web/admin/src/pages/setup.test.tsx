import { cleanup, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import { setLang } from "../i18n";
import { refreshStatus } from "../status";
import type { Admin, Device, FolderListing, Household, Library } from "../api/types";

type Reply = [number, unknown?];
type Call = { method: string; path: string; body: unknown };

let routes: Record<string, (body: unknown) => Reply | Promise<Reply>>;
let calls: Call[];

const me: Admin = { id: 1, username: "jesse", mustChangePassword: false, createdAt: "2026-01-02T10:00:00Z", lastLoginAt: null };

const media: FolderListing = {
  path: "/media",
  parent: null,
  folders: [
    { name: "films", path: "/media/films", hasSubfolders: false, inUse: false },
    { name: "series", path: "/media/series", hasSubfolders: true, inUse: false },
  ],
  videoFiles: 0,
  subfolders: 2,
  truncated: false,
};

function listing(path: string): FolderListing {
  return { path, parent: "/media", folders: [], videoFiles: 4, subfolders: 0, truncated: false };
}

/** Opens the folder picker, opens `name` there and chooses it. */
async function pickFolder(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(await screen.findByRole("button", { name: "Browse" }));
  await user.click(await screen.findByRole("button", { name: new RegExp(`^${name}`) }));
  await screen.findByText("0 folders · 4 video files here");
  await user.click(screen.getByRole("button", { name: "Use this folder" }));
}

const library: Library = { id: 3, kind: "series", path: "/media/series", itemCount: 0, scanning: false, progress: null, lastScanAt: null, lastScanResult: null };

const tv: Device = { id: 9, name: "Philips · Living room", householdId: 1, createdAt: "2026-11-23T10:00:00Z", lastSeen: "2026-11-23T10:00:00Z", capabilities: null, activeFailures: 0, lastFailedAt: null };

const oneHousehold: Household[] = [{ id: 1, name: "Home", profileCount: 2, deviceCount: 0 }];

function baseRoutes(): Record<string, (body: unknown) => Reply | Promise<Reply>> {
  return {
    "GET /setup": () => [200, { setUp: true, onboardingDone: false }],
    "GET /me": () => [200, me],
    "GET /settings": () => [200, { serverName: "Thuisserver", onboardingDone: false }],
    "GET /status": () => [200, { version: "1.2.3", scans: [], enrichment: { running: false, done: 0, total: 0 } }],
    "GET /libraries": () => [200, []],
    "GET /folders": () => [200, media],
    "GET /households": () => [200, oneHousehold],
    "GET /devices": () => [200, []],
  };
}

beforeEach(() => {
  calls = [];
  routes = baseRoutes();
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const path = url.replace("/admin/api/v1", "");
    const method = init.method ?? "GET";
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ method, path, body });
    const handler = routes[`${method} ${path}`] ?? routes[`${method} ${path.split("?")[0]}`];
    const [status, data] = handler ? await handler(body) : [404, { error: "not found", code: "not_found" }];
    if (status === 204) return new Response(null, { status });
    return new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  setLang("en");
  localStorage.clear();
});

function start(path: string) {
  window.history.replaceState(null, "", path);
  const user = userEvent.setup();
  render(() => <App />);
  return user;
}

async function at(path: string) {
  await waitFor(() => expect(window.location.pathname).toBe(path));
}

function called(method: string, path: string): Call[] {
  return calls.filter((c) => c.method === method && c.path === path);
}

describe("first start: library", () => {
  it("chooses a folder in the picker: Use this folder fills the field, closes the picker and focuses Add and scan", async () => {
    routes["GET /folders?path=%2Fmedia%2Fseries"] = () => [200, listing("/media/series")];
    const user = start("/admin/setup/library");
    await screen.findByRole("heading", { name: "Where are your movies and series?" });
    const browse = screen.getByRole("button", { name: "Browse" });
    // The picker opens on request only.
    expect(screen.queryByRole("group", { name: /^Folders in / })).toBeNull();
    expect(browse.getAttribute("aria-expanded")).toBe("false");
    await user.click(browse);
    expect(browse.getAttribute("aria-expanded")).toBe("true");
    // A row click only opens the folder.
    await user.click(await screen.findByRole("button", { name: /^series/ }));
    await screen.findByText("0 folders · 4 video files here");
    expect((screen.getByLabelText("Folder") as HTMLInputElement).value).toBe("");
    await user.click(screen.getByRole("button", { name: "Use this folder" }));
    expect((screen.getByLabelText("Folder") as HTMLInputElement).value).toBe("/media/series");
    expect(screen.getByText("Chosen: /media/series")).toBeTruthy();
    expect(screen.queryByRole("group", { name: /^Folders in / })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Add and scan" }));
  });

  it("drops the Chosen note when another path is typed", async () => {
    routes["GET /folders?path=%2Fmedia%2Fseries"] = () => [200, listing("/media/series")];
    const user = start("/admin/setup/library");
    await pickFolder(user, "series");
    expect(screen.getByText("Chosen: /media/series")).toBeTruthy();
    const field = screen.getByLabelText("Folder") as HTMLInputElement;
    await user.clear(field);
    await user.type(field, "/media/other");
    expect(screen.queryByText(/^Chosen:/)).toBeNull();
    expect(field.getAttribute("aria-describedby")).toBeNull();
  });

  it("adds a library, starts its scan and shows it under Added with its phase", async () => {
    let added = false;
    routes["GET /folders?path=%2Fmedia%2Fseries"] = () => [200, listing("/media/series")];
    routes["POST /libraries"] = () => {
      added = true;
      return [201, library];
    };
    routes["POST /libraries/3/scan"] = () => [202, { status: "started" }];
    routes["GET /libraries"] = () => [200, added ? [{ ...library, scanning: true, progress: null }] : []];
    let phase = { libraryId: 3, phase: "walking", done: 120, total: null as number | null };
    routes["GET /status"] = () => [200, { version: "1.2.3", scans: added ? [phase] : [], enrichment: { running: false, done: 0, total: 0 } }];
    const user = start("/admin/setup/library");
    expect(await screen.findByRole("heading", { name: "Where are your movies and series?" })).toBeTruthy();
    // Nothing added yet: nothing scans in the background.
    expect(screen.queryByText("Scanning continues in the background. You can go ahead.")).toBeNull();
    expect((screen.getByLabelText(/Movies/) as HTMLInputElement).checked).toBe(true);
    await user.click(screen.getByLabelText(/Series/));
    await pickFolder(user, "series");
    expect((screen.getByLabelText("Folder") as HTMLInputElement).value).toBe("/media/series");
    await user.click(screen.getByRole("button", { name: "Add and scan" }));
    await waitFor(() => expect(called("POST", "/libraries/3/scan")).toHaveLength(1));
    expect(called("POST", "/libraries")[0].body).toEqual({ kind: "series", path: "/media/series" });
    const addedList = await screen.findByRole("region", { name: "Added" });
    expect(await within(addedList).findByText("Looking for files · 120 found")).toBeTruthy();
    expect(addedList.querySelector(".progress-indeterminate")).not.toBeNull();
    expect(within(addedList).getByText("/media/series")).toBeTruthy();
    phase = { libraryId: 3, phase: "probing", done: 30, total: 120 };
    await refreshStatus();
    expect(await within(addedList).findByText("Reading files · 30 of 120")).toBeTruthy();
    expect(addedList.querySelector(".progress-indeterminate")).toBeNull();
    expect((addedList.querySelector(".progress-bar") as HTMLElement).style.width).toBe("25%");
    expect(screen.getByText("Scanning continues in the background. You can go ahead.")).toBeTruthy();
  });

  it("shows the translated text of path_outside_media and keeps the input", async () => {
    routes["POST /libraries"] = () => [400, { error: "path outside media", code: "path_outside_media" }];
    const user = start("/admin/setup/library");
    await screen.findByRole("heading", { name: "Where are your movies and series?" });
    await user.type(screen.getByLabelText("Folder"), "/mnt/user/films");
    await user.click(screen.getByRole("button", { name: "Add and scan" }));
    expect(await screen.findByText("The folder must be inside the media folder.")).toBeTruthy();
    expect((screen.getByLabelText("Folder") as HTMLInputElement).value).toBe("/mnt/user/films");
    expect(called("POST", "/libraries/3/scan")).toHaveLength(0);
  });

  it("keeps the library and shows the error when the scan cannot start", async () => {
    routes["POST /libraries"] = () => [201, { ...library, kind: "movies", path: "/media/films" }];
    routes["POST /libraries/3/scan"] = () => [503, { error: "no scanner", code: "scan_unavailable" }];
    routes["GET /libraries"] = () => [200, called("POST", "/libraries").length ? [{ ...library, kind: "movies", path: "/media/films" }] : []];
    routes["GET /folders?path=%2Fmedia%2Ffilms"] = () => [200, listing("/media/films")];
    const user = start("/admin/setup/library");
    await pickFolder(user, "films");
    await user.click(screen.getByRole("button", { name: "Add and scan" }));
    expect(await screen.findByText("Scanning isn't available right now.")).toBeTruthy();
    expect(called("DELETE", "/libraries/3")).toHaveLength(0);
    // Trying again only retries the scan.
    routes["POST /libraries/3/scan"] = () => [202, { status: "started" }];
    await user.click(screen.getByRole("button", { name: "Add and scan" }));
    await waitFor(() => expect(called("POST", "/libraries/3/scan")).toHaveLength(2));
    expect(called("POST", "/libraries")).toHaveLength(1);
  });

  it("goes on to the TV step with Later", async () => {
    const user = start("/admin/setup/library");
    await user.click(await screen.findByRole("link", { name: "Do this later" }));
    await at("/admin/setup/tv");
    expect(await screen.findByRole("heading", { name: "Pair your TV" })).toBeTruthy();
  });
});

describe("first start: TV", () => {
  it("pairs with a pasted code and shows the success box", async () => {
    let claimed = false;
    routes["POST /devices/claim"] = () => {
      claimed = true;
      return [200, { source: "local" }];
    };
    routes["GET /devices"] = () => [200, claimed ? [tv] : []];
    const user = start("/admin/setup/tv");
    expect(await screen.findByRole("heading", { name: "Pair your TV" })).toBeTruthy();
    const pair = screen.getByRole("button", { name: "Pair" }) as HTMLButtonElement;
    expect(pair.disabled).toBe(true);
    await waitFor(() => expect(called("GET", "/households")).toHaveLength(1));
    expect(screen.queryByLabelText("Household")).toBeNull();
    screen.getByLabelText("Character 1 of 6").focus();
    await user.paste("k7p-m4x");
    expect(pair.disabled).toBe(false);
    await user.click(pair);
    expect(await screen.findByText("Paired: Philips · Living room")).toBeTruthy();
    expect(called("POST", "/devices/claim")[0].body).toEqual({ code: "K7PM4X" });
  });

  it("shows and requires the household select with two households", async () => {
    routes["GET /households"] = () => [200, [...oneHousehold, { id: 2, name: "Holiday home", profileCount: 1, deviceCount: 0 }]];
    routes["POST /devices/claim"] = () => [200, { source: "local" }];
    const user = start("/admin/setup/tv");
    const select = (await screen.findByLabelText("Household")) as HTMLSelectElement;
    expect(select.value).toBe("");
    screen.getByLabelText("Character 1 of 6").focus();
    await user.paste("K7PM4X");
    await user.click(screen.getByRole("button", { name: "Pair" }));
    expect(await screen.findByText("Choose a household.")).toBeTruthy();
    expect(called("POST", "/devices/claim")).toHaveLength(0);
    await user.selectOptions(select, "2");
    await user.click(screen.getByRole("button", { name: "Pair" }));
    await waitFor(() => expect(called("POST", "/devices/claim")).toHaveLength(1));
    expect(called("POST", "/devices/claim")[0].body).toEqual({ code: "K7PM4X", householdId: 2 });
  });

  it("shows a pairing error by code", async () => {
    routes["POST /devices/claim"] = () => [404, { error: "unknown", code: "pairing_code_unknown" }];
    const user = start("/admin/setup/tv");
    await screen.findByRole("heading", { name: "Pair your TV" });
    screen.getByLabelText("Character 1 of 6").focus();
    await user.paste("K7PM4X");
    await user.click(screen.getByRole("button", { name: "Pair" }));
    expect(await screen.findByText("This code is unknown. Check the code on your TV.")).toBeTruthy();
  });

  it("finishes onboarding with Done and goes to the overview", async () => {
    let done = false;
    routes["PUT /settings"] = () => {
      done = true;
      return [200, { serverName: "Thuisserver", onboardingDone: true }];
    };
    routes["GET /setup"] = () => [200, { setUp: true, onboardingDone: done }];
    const user = start("/admin/setup/tv");
    await user.click(await screen.findByRole("button", { name: "Done, go to the overview" }));
    await at("/admin");
    expect(called("PUT", "/settings")[0].body).toEqual({ onboardingDone: true });
    expect(await screen.findByRole("heading", { name: "Overview" })).toBeTruthy();
  });

  it("finishes onboarding with Later too", async () => {
    routes["PUT /settings"] = () => [200, { serverName: "Thuisserver", onboardingDone: true }];
    const user = start("/admin/setup/tv");
    await user.click(await screen.findByRole("button", { name: "Do this later" }));
    await at("/admin");
    expect(called("PUT", "/settings")[0].body).toEqual({ onboardingDone: true });
    expect(await screen.findByRole("heading", { name: "Overview" })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "Pair your TV" })).toBeNull();
    expect(window.location.pathname).toBe("/admin");
  });

  it("disables Done and Later while finishing", async () => {
    let answer!: (r: Reply) => void;
    routes["PUT /settings"] = () => new Promise<Reply>((resolve) => (answer = resolve));
    const user = start("/admin/setup/tv");
    const done = await screen.findByRole("button", { name: "Done, go to the overview" });
    await user.click(done);
    await waitFor(() => expect(called("PUT", "/settings")).toHaveLength(1));
    expect(done.getAttribute("aria-disabled")).toBe("true");
    const later = screen.getByRole("button", { name: "Do this later" }) as HTMLButtonElement;
    expect(later.disabled).toBe(true);
    await user.click(later);
    expect(called("PUT", "/settings")).toHaveLength(1);
    answer([200, { serverName: "Thuisserver", onboardingDone: true }]);
    await at("/admin");
  });
});
