import { cleanup, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { WebDevice } from "../api/types";
import { anna, bob, json, mountApp, type Call, type Handler } from "../browse/test-server";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const iso = (daysAgo: number) => new Date(Date.now() - daysAgo * 86_400_000).toISOString();

function device(id: number, over: Partial<WebDevice>): WebDevice {
  return {
    id,
    name: `Device ${id}`,
    kind: "tv",
    lockedProfileId: null,
    lockedProfileName: null,
    lastSeen: iso(0),
    current: false,
    username: null,
    canRemove: true,
    canLock: false,
    ...over,
  };
}

const living = device(1, { name: "Philips OLED living room" });
const bedroom = device(2, { name: "Tv bedroom", lockedProfileId: 2, lockedProfileName: "Bob", lastSeen: iso(1) });
const mac = device(3, { name: "Chrome op MacBook", kind: "browser", current: true, username: "family" });

const household = {
  household: { id: 1, name: "Jansen" },
  ages: [],
  profiles: [anna, bob].map((p) => ({ ...p, maxAge: null })),
  users: [],
  invitations: [],
};

function server(devices: WebDevice[], extra: Handler = () => undefined): { calls: Call[]; handler: Handler } {
  const calls: Call[] = [];
  const handler: Handler = (call) => {
    calls.push(call);
    if (call.path === "/api/v1/web/devices") return { devices };
    if (call.path === "/api/v1/web/household") return household;
    return extra(call);
  };
  return { calls, handler };
}

const stored = { stored: anna, profiles: [anna, bob] };

describe("devices", () => {
  it("lists devices with their info lines", async () => {
    const s = server([living, bedroom, mac]);
    mountApp("/account/devices", s.handler, stored);
    expect(await screen.findByRole("heading", { name: "Paired devices" })).toBeTruthy();
    const rows = (await screen.findAllByRole("listitem")).filter((li) => li.closest(".device-list"));
    expect(rows).toHaveLength(3);
    expect(rows[0].textContent).toContain("Philips OLED living room");
    expect(rows[0].textContent).toContain("TV · all profiles · last used today");
    expect(rows[1].textContent).toContain("TV · locked to profile Bob · last used yesterday");
    expect(rows[2].textContent).toContain("Browser · this device");
  });

  it("unpairing asks first and sends DELETE", async () => {
    const user = userEvent.setup();
    const s = server([living], (c) => (c.method === "DELETE" ? json(204, null) : undefined));
    mountApp("/account/devices", s.handler, stored);
    await user.click(await screen.findByRole("button", { name: "Unpair Philips OLED living room" }));
    expect(s.calls.some((c) => c.method === "DELETE")).toBe(false);
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Unpair" }));
    await waitFor(() => expect(s.calls.some((c) => c.method === "DELETE" && c.path === "/api/v1/web/devices/1")).toBe(true));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("cancelling the question sends nothing", async () => {
    const user = userEvent.setup();
    const s = server([living]);
    mountApp("/account/devices", s.handler, stored);
    await user.click(await screen.findByRole("button", { name: "Unpair Philips OLED living room" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(s.calls.some((c) => c.method === "DELETE")).toBe(false);
  });

  it("the question closes on Escape, keeps Tab inside and ignores the backdrop", async () => {
    const user = userEvent.setup();
    mountApp("/account/devices", server([living]).handler, stored);
    const opener = await screen.findByRole("button", { name: "Unpair Philips OLED living room" });
    await user.click(opener);
    const dialog = await screen.findByRole("dialog");
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Cancel" }));
    for (let i = 0; i < 6; i++) {
      await user.tab();
      expect(dialog.contains(document.activeElement)).toBe(true);
    }
    await user.click(dialog.parentElement as HTMLElement);
    expect(screen.queryByRole("dialog")).not.toBeNull();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(opener);
  });

  it("removing this browser signs out", async () => {
    const user = userEvent.setup();
    const s = server([mac], (c) => (c.method === "DELETE" ? json(204, null) : undefined));
    mountApp("/account/devices", s.handler, stored);
    await user.click(await screen.findByRole("button", { name: "Unpair Chrome op MacBook" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Unpair" }));
    await waitFor(() => expect(window.location.pathname).toBe("/web/login"));
  });

  it("a manager can lock a TV to a profile", async () => {
    const user = userEvent.setup();
    const s = server([{ ...living, canLock: true }], (c) => (c.method === "PUT" ? json(204, null) : undefined));
    mountApp("/account/devices", s.handler, { ...stored, canManage: true });
    const select = await screen.findByRole("combobox", { name: "Profile of Philips OLED living room" });
    await waitFor(() => expect(within(select).getAllByRole("option")).toHaveLength(3));
    expect(within(select).getAllByRole("option")[0].textContent).toBe("All profiles");
    await user.selectOptions(select, "Bob");
    await waitFor(() =>
      expect(s.calls.find((c) => c.method === "PUT")).toMatchObject({ path: "/api/v1/web/devices/1", body: { lockedProfileId: 2 } }),
    );
  });

  it("a failing household fetch keeps the device list and shows an error by the lock", async () => {
    const s = server([{ ...living, canLock: true }]);
    const base = s.handler;
    s.handler = (c: Call) => (c.path === "/api/v1/web/household" ? json(500, { code: "internal_error" }) : base(c));
    mountApp("/account/devices", s.handler, { ...stored, canManage: true });
    expect(await screen.findByText("Philips OLED living room")).toBeTruthy();
    expect((await screen.findByRole("alert")).textContent).toContain("Your server ran into a problem");
    expect(screen.queryByRole("combobox")).toBeNull();
    expect(screen.getByRole("button", { name: "Unpair Philips OLED living room" })).toBeTruthy();
  });

  it("a failing devices fetch shows the error with a retry", async () => {
    const s = server([living]);
    const base = s.handler;
    let fail = true;
    s.handler = (c: Call) => (c.path === "/api/v1/web/devices" && fail ? json(500, { code: "internal_error" }) : base(c));
    mountApp("/account/devices", s.handler, stored);
    expect((await screen.findByRole("alert")).textContent).toContain("Your server ran into a problem");
    fail = false;
    await userEvent.setup().click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("Philips OLED living room")).toBeTruthy();
  });

  it("opens without a chosen profile", async () => {
    const s = server([living]);
    mountApp("/account/devices", s.handler, { profiles: [anna, bob] });
    expect(await screen.findByText("Philips OLED living room")).toBeTruthy();
    expect(window.location.pathname).toBe("/web/account/devices");
  });
});

describe("password", () => {
  async function fill(user: ReturnType<typeof userEvent.setup>, current: string, next: string, again: string) {
    await user.type(await screen.findByLabelText("Current password"), current);
    await user.type(screen.getByLabelText("New password"), next);
    await user.type(screen.getByLabelText("Repeat new password"), again);
    await user.click(screen.getByRole("button", { name: "Save" }));
  }
  const put = (calls: Call[]) => calls.filter((c) => c.method === "PUT" && c.path === "/api/v1/web/me/password");

  it("wrong current password shows the error and stays signed in", async () => {
    const user = userEvent.setup();
    const s = server([], (c) => (c.method === "PUT" ? json(401, { code: "invalid_credentials" }) : undefined));
    mountApp("/account/password", s.handler, stored);
    await fill(user, "wrong", "new-password", "new-password");
    expect((await screen.findByRole("alert")).textContent).toContain("current password");
    expect(window.location.pathname).toBe("/web/account/password");
    expect(screen.getByLabelText("Current password")).toBeTruthy();
  });

  it("rate limited shows its message", async () => {
    const user = userEvent.setup();
    const s = server([], (c) => (c.method === "PUT" ? json(429, { code: "rate_limited" }) : undefined));
    mountApp("/account/password", s.handler, stored);
    await fill(user, "old", "new-password", "new-password");
    expect((await screen.findByRole("alert")).textContent).toContain("Too many attempts");
    expect(window.location.pathname).toBe("/web/account/password");
  });

  it("mismatched new passwords never reach the server", async () => {
    const user = userEvent.setup();
    const s = server([]);
    mountApp("/account/password", s.handler, stored);
    await fill(user, "old", "new-password", "other-password");
    expect((await screen.findByRole("alert")).textContent).toContain("do not match");
    expect(put(s.calls)).toHaveLength(0);
  });

  it("success shows the confirmation", async () => {
    const user = userEvent.setup();
    const s = server([], (c) => (c.method === "PUT" ? json(204, null) : undefined));
    mountApp("/account/password", s.handler, stored);
    await fill(user, "old", "new-password", "new-password");
    expect((await screen.findByRole("status")).textContent).toContain("Your password has been changed");
    expect(put(s.calls)[0].body).toEqual({ currentPassword: "old", newPassword: "new-password" });
    expect((screen.getByLabelText("Current password") as HTMLInputElement).value).toBe("");
  });

  it("shows the minimum length hint", async () => {
    mountApp("/account/password", server([]).handler, stored);
    expect(await screen.findByText("At least 10 characters.")).toBeTruthy();
  });
});

describe("account menu", () => {
  function narrow(matches: boolean) {
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches,
      media: query,
      addEventListener: () => {},
      removeEventListener: () => {},
    }));
  }

  it("on a phone lists the pages", async () => {
    narrow(true);
    mountApp("/account", server([]).handler, { ...stored, canManage: true });
    const nav = await screen.findByRole("navigation", { name: "Account" });
    const href = (name: string) => within(nav).getByRole("link", { name }).getAttribute("href");
    expect(href("Devices")).toBe("/web/account/devices");
    expect(href("Manage household")).toBe("/web/account/household");
    expect(href("Password")).toBe("/web/account/password");
    expect(within(nav).getByRole("button", { name: "Sign out" })).toBeTruthy();
    expect(screen.getByText("Signed in as")).toBeTruthy();
    expect(window.location.pathname).toBe("/web/account");
  });

  it("on a phone lists 'Manage household' for a server admin without the manage right", async () => {
    narrow(true);
    mountApp("/account", server([]).handler, { ...stored, isAdmin: true });
    const nav = await screen.findByRole("navigation", { name: "Account" });
    expect(within(nav).getByRole("link", { name: "Manage household" }).getAttribute("href")).toBe("/web/account/household");
  });

  it("on a phone hides 'Manage household' from a non-manager", async () => {
    narrow(true);
    mountApp("/account", server([]).handler, stored);
    await screen.findByRole("navigation", { name: "Account" });
    expect(screen.queryByRole("link", { name: "Manage household" })).toBeNull();
  });

  it("on a desktop /account goes to the devices", async () => {
    narrow(false);
    mountApp("/account", server([living]).handler, stored);
    await waitFor(() => expect(window.location.pathname).toBe("/web/account/devices"));
    expect(await screen.findByText("Philips OLED living room")).toBeTruthy();
    expect(screen.getByRole("navigation", { name: "Account" })).toBeTruthy();
  });
});
