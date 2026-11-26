import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { Device, Household, Status } from "../api/types";
import { setLang } from "../i18n";
import { capabilitiesSummary } from "./Devices";
import { meta } from "../test-meta";

type Reply = [number, unknown?];

let routes: Record<string, (body: unknown) => Reply>;
let calls: string[];
let bodies: Record<string, unknown>;
let households: Household[];
let devices: Device[];

const thuis: Household = { id: 1, name: "Thuis", profileCount: 3, deviceCount: 1, libraryIds: [] };
const deVries: Household = { id: 2, name: "Familie de Vries", profileCount: 2, deviceCount: 1, libraryIds: [] };

const woonkamer: Device = {
  id: 7,
  name: "Woonkamer",
  householdId: 1,
  lockedProfileId: null,
  createdAt: "2026-01-02T10:00:00Z",
  lastSeen: new Date(Date.now() - 2 * 3600_000).toISOString(),
  capabilities: { video: ["h264", "hevc"], audio: ["aac"], hdr10: true, hlg: false, dolbyVision: false, maxWidth: 3840 },
  activeFailures: 0,
  lastFailedAt: null,
  pairedBy: null,
};
const zolder: Device = {
  id: 8,
  name: "Zolder",
  householdId: 2,
  lockedProfileId: null,
  createdAt: "2026-01-02T10:00:00Z",
  lastSeen: new Date(Date.now() - 3 * 3600_000).toISOString(),
  capabilities: null,
  activeFailures: 0,
  lastFailedAt: null,
  pairedBy: null,
};

const status = (watching: Status["watching"]): Status => ({
  ok: true,
  problems: [],
  version: "1.0.0",
  counts: { movies: 1, series: 0, episodes: 0 },
  watching,
  hardware: { kind: "cpu", h264: true, hevc: false, speed4K: 0, mode: "auto" },
  connect: null,
  scans: [],
  enrichment: { running: false, done: 0, total: 0 },
});

beforeEach(() => {
  // The router scrolls after navigating; jsdom does not implement it.
  vi.stubGlobal("scrollTo", () => {});
  calls = [];
  bodies = {};
  households = [thuis, deVries];
  devices = [woonkamer, zolder];
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, admin: { id: 1, username: "jesse", mustChangePassword: false, createdAt: "2026-01-02T10:00:00Z", lastLoginAt: null }, mustChangePassword: false }],
    "GET /settings": () => [200, { serverName: "Thuisserver", customUrl: "", onboardingDone: true }],
    "GET /status": () => [200, status([{ deviceId: 7, deviceName: "Woonkamer", profileName: "Jesse", itemId: 1, title: "MobLand", method: "remux", remote: false, quality: null }])],
    "GET /households": () => [200, households],
    "GET /devices": () => [200, devices],
    "PUT /devices/7": (b) => {
      devices = devices.map((d) => (d.id === 7 ? { ...d, ...(b as object) } : d));
      return [200, devices.find((d) => d.id === 7)];
    },
    "DELETE /devices/8": () => {
      devices = devices.filter((d) => d.id !== 8);
      return [204];
    },
    "DELETE /devices/8/failures": () => {
      devices = devices.map((d) => (d.id === 8 ? { ...d, activeFailures: 0 } : d));
      return [204];
    },
  };
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const path = url.replace("/admin/api/v1", "");
    const key = `${init.method ?? "GET"} ${path}`;
    calls.push(key);
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    if (body !== undefined) bodies[key] = body;
    const handler = routes[key];
    const [code, data] = handler ? handler(body) : [404, { error: "not found", code: "not_found" }];
    return new Response(code === 204 ? null : JSON.stringify(data), { status: code, headers: { "Content-Type": "application/json" } });
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  setLang("en");
  localStorage.clear();
});

function start() {
  window.history.replaceState(null, "", "/admin/devices");
  render(() => <App />);
}

async function row(name: string): Promise<HTMLElement> {
  const list = await screen.findByRole("list", { name: "Paired devices" });
  const text = await within(list).findByText(name);
  const li = text.closest("li");
  if (!li) throw new Error(`no row for ${name}`);
  return li;
}

describe("capabilitiesSummary", () => {
  it("names resolution, HDR and codec", () => {
    expect(capabilitiesSummary(woonkamer.capabilities)).toEqual(["4K", "HDR10", "H.265"]);
    expect(capabilitiesSummary({ video: ["HEVC"], audio: [], hdr10: true, hlg: false, dolbyVision: true, maxWidth: 3840 })).toEqual(["4K", "HDR10", "Dolby Vision", "H.265"]);
    expect(capabilitiesSummary({ video: ["h264"], audio: [], hdr10: false, hlg: false, dolbyVision: false, maxWidth: 1920 })).toEqual(["1080p", "H.264"]);
    expect(capabilitiesSummary(null)).toEqual(["Capabilities unknown"]);
  });
});

describe("Devices", () => {
  it("lists devices with capabilities, household, watching and last active", async () => {
    start();
    const tv = await row("Woonkamer");
    expect(within(tv).getByText(meta("4K", "HDR10", "H.265"))).toBeTruthy();
    expect(within(tv).getByText("Thuis")).toBeTruthy();
    expect(await within(tv).findByText("Watching MobLand")).toBeTruthy();
    const other = await row("Zolder");
    expect(within(other).getByText("Capabilities unknown")).toBeTruthy();
    expect(within(other).getByText("Familie de Vries")).toBeTruthy();
    expect(within(other).getByText("Last active 3 hours ago")).toBeTruthy();
  });

  it("hides the household with one household", async () => {
    households = [thuis];
    devices = [woonkamer];
    start();
    const tv = await row("Woonkamer");
    expect(within(tv).queryByText("Thuis")).toBeNull();
  });

  it("pairs a TV with the pair form and shows it in the list", async () => {
    households = [thuis];
    devices = [woonkamer];
    const user = userEvent.setup();
    const slaapkamer: Device = { ...zolder, id: 9, name: "Slaapkamer", householdId: 1 };
    routes["POST /devices/claim"] = () => {
      devices = [...devices, slaapkamer];
      return [200, { source: "local" }];
    };
    start();
    await row("Woonkamer");
    // One GET /households serves the list and the pair form.
    await waitFor(() => expect(calls).toContain("GET /households"));
    await new Promise((r) => setTimeout(r, 0));
    expect(calls.filter((c) => c === "GET /households")).toHaveLength(1);
    screen.getByLabelText("Character 1 of 6").focus();
    await user.paste("K7PM4X");
    await user.click(screen.getByRole("button", { name: "Pair" }));
    expect(await screen.findByText("Paired: Slaapkamer")).toBeTruthy();
    expect(bodies["POST /devices/claim"]).toEqual({ code: "K7PM4X" });
    expect(await row("Slaapkamer")).toBeTruthy();
  });

  it("moves a device to another household with Change", async () => {
    start();
    fireEvent.click(within(await row("Woonkamer")).getByRole("button", { name: "Change Woonkamer" }));
    const dialog = await screen.findByRole("dialog", { name: "Change device" });
    expect((within(dialog).getByRole("textbox", { name: "Name" }) as HTMLInputElement).value).toBe("Woonkamer");
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Household" }), { target: { value: "2" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(bodies["PUT /devices/7"]).toEqual({ householdId: 2 });
    await waitFor(() => expect(within(screen.getByRole("list", { name: "Paired devices" })).getAllByText("Familie de Vries").length).toBe(2));
  });

  it("renames a device and shows a name error", async () => {
    routes["PUT /devices/7"] = () => [400, { error: "bad", code: "invalid_device_name" }];
    start();
    fireEvent.click(within(await row("Woonkamer")).getByRole("button", { name: "Change Woonkamer" }));
    const dialog = await screen.findByRole("dialog", { name: "Change device" });
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Name" }), { target: { value: "Kamer" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await within(dialog).findByRole("alert")).toBeTruthy();
    expect(bodies["PUT /devices/7"]).toEqual({ name: "Kamer" });
  });

  it("unpairs a device only after confirming", async () => {
    start();
    fireEvent.click(within(await row("Zolder")).getByRole("button", { name: "Unpair Zolder" }));
    const confirm = await screen.findByRole("dialog", { name: "Unpair Zolder?" });
    expect(calls).not.toContain("DELETE /devices/8");
    fireEvent.click(within(confirm).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls).not.toContain("DELETE /devices/8");

    fireEvent.click(within(await row("Zolder")).getByRole("button", { name: "Unpair Zolder" }));
    const again = await screen.findByRole("dialog", { name: "Unpair Zolder?" });
    fireEvent.click(within(again).getByRole("button", { name: "Unpair" }));
    await waitFor(() => expect(calls).toContain("DELETE /devices/8"));
    await waitFor(() => expect(within(screen.getByRole("list", { name: "Paired devices" })).queryByText("Zolder")).toBeNull());
  });

  it("shows active playback problems and resets them", async () => {
    devices = devices.map((d) => (d.id === 8 ? { ...d, activeFailures: 2, lastFailedAt: "2026-11-22T10:00:00Z" } : d));
    start();
    const tv = await row("Zolder");
    expect(await within(tv).findByText("2 playback problems")).toBeTruthy();
    expect(within(await row("Woonkamer")).queryByText(/playback problem/)).toBeNull();

    fireEvent.click(within(tv).getByRole("button", { name: "Reset playback problems of Zolder" }));
    const confirm = await screen.findByRole("dialog", { name: "Reset playback problems?" });
    expect(calls).not.toContain("DELETE /devices/8/failures");
    fireEvent.click(within(confirm).getByRole("button", { name: "Reset" }));
    await waitFor(() => expect(calls).toContain("DELETE /devices/8/failures"));
    await waitFor(() => expect(within(tv).queryByText(/playback problem/)).toBeNull());
    expect(screen.queryByRole("dialog")).toBeNull();
    // The counts come with GET /devices: no request per device.
    expect(calls.filter((c) => /^GET \/devices\/\d+\/failures/.test(c))).toEqual([]);
  });

  it("keeps the list and offers a retry when a reload fails", async () => {
    start();
    fireEvent.click(within(await row("Zolder")).getByRole("button", { name: "Unpair Zolder" }));
    const confirm = await screen.findByRole("dialog", { name: "Unpair Zolder?" });
    routes["GET /devices"] = () => [500, { error: "boom", code: "internal_error" }];
    fireEvent.click(within(confirm).getByRole("button", { name: "Unpair" }));
    expect(await screen.findByText(/^Couldn't refresh/)).toBeTruthy();
    expect(within(screen.getByRole("list", { name: "Paired devices" })).getByText("Zolder")).toBeTruthy();
    routes["GET /devices"] = () => [200, devices];
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(within(screen.getByRole("list", { name: "Paired devices" })).queryByText("Zolder")).toBeNull());
    expect(screen.queryByText(/^Couldn't refresh/)).toBeNull();
  });

  it("shows the devices when only GET /households fails, with the error and a retry", async () => {
    devices = devices.map((d) => (d.id === 8 ? { ...d, activeFailures: 2 } : d));
    routes["GET /households"] = () => [500, { error: "boom", code: "internal_error" }];
    start();
    const tv = await row("Zolder");
    expect(await screen.findByRole("button", { name: "Try again" })).toBeTruthy();
    expect(screen.getByText(/^Couldn't refresh/)).toBeTruthy();
    // The device list itself is fresh: its counts are known.
    expect(within(tv).getByText("2 playback problems")).toBeTruthy();
    expect(within(tv).queryByText("Playback problems unknown")).toBeNull();
    routes["GET /households"] = () => [200, households];
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await within(tv).findByText("Familie de Vries")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
  });

  it("shows the error without a list or spinner when only GET /devices fails", async () => {
    routes["GET /devices"] = () => [500, { error: "boom", code: "internal_error" }];
    start();
    expect(await screen.findByRole("button", { name: "Try again" })).toBeTruthy();
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.queryByRole("list", { name: "Paired devices" })).toBeNull();
    expect(screen.queryByText(/^Couldn't refresh/)).toBeNull();
    expect(document.querySelector(".ov-section .spinner")).toBeNull();
  });

  it("says the playback problems are unknown while the list is stale", async () => {
    devices = devices.map((d) => (d.id === 8 ? { ...d, activeFailures: 2 } : d));
    start();
    const tv = await row("Zolder");
    expect(await within(tv).findByText("2 playback problems")).toBeTruthy();
    // A reload (after Change) fails: the counts may be outdated.
    fireEvent.click(within(await row("Woonkamer")).getByRole("button", { name: "Change Woonkamer" }));
    const dialog = await screen.findByRole("dialog", { name: "Change device" });
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Household" }), { target: { value: "2" } });
    routes["GET /devices"] = () => [500, { error: "boom", code: "internal_error" }];
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/^Couldn't refresh/)).toBeTruthy();
    expect(await within(tv).findByText("Playback problems unknown")).toBeTruthy();
    expect(within(tv).queryByRole("button", { name: /^Reset/ })).toBeNull();
    expect(within(tv).queryByText("2 playback problems")).toBeNull();
    routes["GET /devices"] = () => [200, devices];
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await within(tv).findByText("2 playback problems")).toBeTruthy();
  });
});

describe("Devices unsaved changes", () => {
  async function changed(): Promise<HTMLElement> {
    start();
    fireEvent.click(within(await row("Woonkamer")).getByRole("button", { name: "Change Woonkamer" }));
    const dialog = await screen.findByRole("dialog", { name: "Change device" });
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Name" }), { target: { value: "Kamer" } });
    return dialog;
  }

  it("asks before discarding a changed name with Escape, and keeps it on Keep editing", async () => {
    const dialog = await changed();
    fireEvent.keyDown(dialog, { key: "Escape" });
    const ask = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(ask).getByRole("button", { name: "Keep editing" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Discard changes?" })).toBeNull());
    expect((within(dialog).getByRole("textbox", { name: "Name" }) as HTMLInputElement).value).toBe("Kamer");
    expect(dialog.isConnected).toBe(true);
  });

  it("discards a changed name after Cancel and Discard", async () => {
    const dialog = await changed();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    const ask = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(ask).getByRole("button", { name: "Discard" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls).not.toContain("PUT /devices/7");
  });

  it("asks before leaving the page with a changed name", async () => {
    await changed();
    fireEvent.click(screen.getByRole("link", { name: "Settings" }));
    expect(await screen.findByRole("dialog", { name: "Discard changes?" })).toBeTruthy();
    expect(window.location.pathname).toBe("/admin/devices");
  });

  it("locks a device to one profile of its household, and unlocks it", async () => {
    routes["GET /profiles"] = () => [
      200,
      [
        { id: 1, name: "Jesse", color: "amber", hasPin: false, householdId: 1, maxAge: null },
        { id: 2, name: "Kinderen", color: "blue", hasPin: false, householdId: 1, maxAge: 9 },
        { id: 3, name: "Mark", color: "green", hasPin: false, householdId: 2, maxAge: null },
      ],
    ];
    start();
    fireEvent.click(within(await row("Woonkamer")).getByRole("button", { name: "Change Woonkamer" }));
    const dialog = await screen.findByRole("dialog", { name: "Change device" });
    const select = (await within(dialog).findByRole("combobox", { name: "Profile on this TV" })) as HTMLSelectElement;
    expect(Array.from(select.options).map((o) => o.textContent)).toEqual(["All profiles", "Jesse", "Kinderen"]);
    expect(select.value).toBe("");
    fireEvent.change(select, { target: { value: "2" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(bodies["PUT /devices/7"]).toEqual({ lockedProfileId: 2 });
    // The list is reloaded; the next Change reads the lock from it.
    await waitFor(() => expect(calls.filter((c) => c === "GET /devices")).toHaveLength(2));

    fireEvent.click(within(await row("Woonkamer")).getByRole("button", { name: "Change Woonkamer" }));
    const again = await screen.findByRole("dialog", { name: "Change device" });
    const locked = (await within(again).findByRole("combobox", { name: "Profile on this TV" })) as HTMLSelectElement;
    expect(locked.value).toBe("2");
    fireEvent.change(locked, { target: { value: "" } });
    fireEvent.click(within(again).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(bodies["PUT /devices/7"]).toEqual({ lockedProfileId: null });
  });

  it("pairs a TV locked to one profile of the chosen household", async () => {
    routes["GET /profiles"] = () => [
      200,
      [
        { id: 1, name: "Jesse", color: "amber", hasPin: false, householdId: 1, maxAge: null },
        { id: 2, name: "Kinderen", color: "blue", hasPin: false, householdId: 1, maxAge: 9 },
        { id: 3, name: "Mark", color: "green", hasPin: false, householdId: 2, maxAge: null },
      ],
    ];
    routes["POST /devices/claim"] = () => [200, { source: "local" }];
    const user = userEvent.setup();
    start();
    await row("Woonkamer");
    const form = screen.getByRole("button", { name: "Pair" }).closest("form")!;
    // No household chosen yet: no profiles to choose from.
    await waitFor(() => expect(calls).toContain("GET /profiles"));
    expect(within(form).queryByRole("combobox", { name: "Profile on this TV" })).toBeNull();
    fireEvent.change(within(form).getByRole("combobox", { name: "Household" }), { target: { value: "2" } });
    const lock = (await within(form).findByRole("combobox", { name: "Profile on this TV" })) as HTMLSelectElement;
    expect(Array.from(lock.options).map((o) => o.textContent)).toEqual(["All profiles", "Mark"]);
    fireEvent.change(lock, { target: { value: "3" } });
    // Another household starts again at all profiles.
    fireEvent.change(within(form).getByRole("combobox", { name: "Household" }), { target: { value: "1" } });
    expect(lock.value).toBe("");
    expect(Array.from(lock.options).map((o) => o.textContent)).toEqual(["All profiles", "Jesse", "Kinderen"]);
    fireEvent.change(lock, { target: { value: "2" } });
    screen.getByLabelText("Character 1 of 6").focus();
    await user.paste("K7PM4X");
    await user.click(screen.getByRole("button", { name: "Pair" }));
    await waitFor(() => expect(bodies["POST /devices/claim"]).toEqual({ code: "K7PM4X", householdId: 1, lockedProfileId: 2 }));
  });

  it("shows the profile lock and who paired each TV", async () => {
    routes["GET /profiles"] = () => [200, [{ id: 2, name: "Kinderen", color: "blue", hasPin: false, householdId: 1, maxAge: 9 }]];
    devices = [
      { ...woonkamer, lockedProfileId: 2, pairedBy: null },
      { ...zolder, pairedBy: { userId: 4, username: "anna" } },
      { ...zolder, id: 9, name: "Keuken", pairedBy: { userId: 5, username: null } },
    ];
    start();
    const tv = await row("Woonkamer");
    expect(await within(tv).findByText("Locked to Kinderen")).toBeTruthy();
    expect(within(tv).getByText("Paired by an administrator")).toBeTruthy();
    const other = await row("Zolder");
    expect(within(other).queryByText(/Locked to/)).toBeNull();
    expect(within(other).getByText("Paired by anna")).toBeTruthy();
    expect(within(await row("Keuken")).getByText("Paired by a removed user")).toBeTruthy();
  });

  it("still says a TV is locked when the profiles don't load", async () => {
    devices = [{ ...woonkamer, lockedProfileId: 2 }];
    start();
    const tv = await row("Woonkamer");
    await waitFor(() => expect(calls).toContain("GET /profiles"));
    expect(within(tv).getByText("Locked to one profile")).toBeTruthy();
  });

  it("leaves the lock out when the profiles don't load", async () => {
    start();
    fireEvent.click(within(await row("Woonkamer")).getByRole("button", { name: "Change Woonkamer" }));
    const dialog = await screen.findByRole("dialog", { name: "Change device" });
    await waitFor(() => expect(calls).toContain("GET /profiles"));
    expect(within(dialog).queryByRole("combobox", { name: "Profile on this TV" })).toBeNull();
  });

  it("closes at once without changes", async () => {
    start();
    fireEvent.click(within(await row("Woonkamer")).getByRole("button", { name: "Change Woonkamer" }));
    const dialog = await screen.findByRole("dialog", { name: "Change device" });
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});
