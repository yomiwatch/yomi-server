import { cleanup, screen, waitFor } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { anna, mountApp } from "../browse/test-server";
import { guardTarget } from "../router";
import * as next from "../state/next";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const stored = { stored: anna, profiles: [anna] };

describe("guard", () => {
  it("sends a user who must change the password to /new-password from anywhere", () => {
    const store = { get: () => null, set: () => {}, remove: () => {} };
    expect(guardTarget("mustChange", "/", store)).toBe("/new-password");
    expect(guardTarget("mustChange", "/account/devices", store)).toBe("/new-password");
    expect(guardTarget("mustChange", "/new-password?next=/admin/", store)).toBeUndefined();
    expect(guardTarget("mustChange", "/login?next=/admin/users", store)).toBe("/new-password?next=%2Fadmin%2Fusers");
    expect(guardTarget("mustChange", "/login?next=//evil.example/", store)).toBe("/new-password");
  });

  it("keeps /web/admin/x as a route of this app, not a full page load", () => {
    const store = { get: () => null, set: () => {}, remove: () => {} };
    expect(guardTarget("ready", "/login?next=/web/admin/x", store)).toBe("/admin/x");
    expect(guardTarget("ready", "/login?next=/admin/x", store)).toEqual({ assign: "/admin/x" });
  });

  it("renders /new-password for a must-change user without calling the TV server", async () => {
    const calls = mountApp("/", () => undefined, { ...stored, mustChangePassword: true });
    expect(await screen.findByRole("heading", { name: "Choose a new password" })).toBeTruthy();
    expect(window.location.pathname).toBe("/web/new-password");
    expect(calls.some((c) => c.path === "/api/v1/server")).toBe(false);
  });
});

describe("NewPassword", () => {
  async function fill(user: ReturnType<typeof userEvent.setup>) {
    await user.type(await screen.findByLabelText("Temporary password"), "temp-password-1");
    await user.type(screen.getByLabelText("New password"), "brand-new-pass-2");
    await user.type(screen.getByLabelText("Repeat new password"), "brand-new-pass-2");
    await user.click(screen.getByRole("button", { name: "Save" }));
  }

  it("changes the password and opens next under /admin/ with location.assign", async () => {
    const assign = vi.spyOn(next.nav, "assign").mockImplementation(() => {});
    const calls = mountApp("/new-password?next=/admin/", () => undefined, { ...stored, mustChangePassword: true });
    await fill(userEvent.setup());
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/admin/"));
    expect(calls.find((c) => c.path === "/api/v1/web/me/password")?.body).toEqual({
      currentPassword: "temp-password-1",
      newPassword: "brand-new-pass-2",
    });
  });

  it("continues the normal flow without next", async () => {
    const assign = vi.spyOn(next.nav, "assign").mockImplementation(() => {});
    mountApp("/new-password", () => undefined, { ...stored, mustChangePassword: true });
    await fill(userEvent.setup());
    await waitFor(() => expect(window.location.pathname).toBe("/web"));
    expect(assign).not.toHaveBeenCalled();
  });

  it("follows a /web/ next through the router", async () => {
    mountApp("/new-password?next=/web/account/password", () => undefined, { ...stored, mustChangePassword: true });
    await fill(userEvent.setup());
    await waitFor(() => expect(window.location.pathname).toBe("/web/account/password"));
  });
});

describe("sign-in with next", () => {
  it("carries next through to /new-password for a must-change user", async () => {
    mountApp("/login?next=/admin/", () => undefined, { ...stored, mustChangePassword: true });
    await screen.findByRole("heading", { name: "Choose a new password" });
    expect(window.location.search).toBe("?next=%2Fadmin%2F");
  });

  it("offers sign-out on the new-password page", async () => {
    const calls = mountApp("/new-password", () => undefined, { ...stored, mustChangePassword: true });
    await userEvent.setup().click(await screen.findByRole("button", { name: "Sign out" }));
    await waitFor(() => expect(calls.some((c) => c.path === "/api/v1/web/logout")).toBe(true));
    await waitFor(() => expect(window.location.pathname).toBe("/web/login"));
  });

  it("opens an /admin/ next after signing in", async () => {
    const assign = vi.spyOn(next.nav, "assign").mockImplementation(() => {});
    mountApp("/login?next=/admin/users", () => undefined, { signedOut: true, isAdmin: true });
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Username"), "family");
    await user.type(screen.getByLabelText("Password"), "secret12");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/admin/users"));
  });

  it("goes straight to next when already signed in", async () => {
    const assign = vi.spyOn(next.nav, "assign").mockImplementation(() => {});
    mountApp("/login?next=/admin/", () => undefined, { ...stored, isAdmin: true });
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/admin/"));
  });

  it("ignores an unsafe next", async () => {
    const assign = vi.spyOn(next.nav, "assign").mockImplementation(() => {});
    mountApp("/login?next=//evil.example/", () => undefined, stored);
    await waitFor(() => expect(window.location.pathname).toBe("/web"));
    expect(assign).not.toHaveBeenCalled();
  });
});

describe("Admin link", () => {
  it("shows in the account navigation for an administrator only", async () => {
    mountApp("/account/devices", () => ({ devices: [] }), { ...stored, isAdmin: true });
    const link = (await screen.findAllByRole("link", { name: "Admin" }))[0] as HTMLAnchorElement;
    expect(link.getAttribute("href")).toBe("/admin/");
  });

  it("is absent for others", async () => {
    mountApp("/account/devices", () => ({ devices: [] }), stored);
    await screen.findAllByRole("link", { name: "Devices" });
    expect(screen.queryByRole("link", { name: "Admin" })).toBeNull();
  });

  it("shows in the profile menu for an administrator", async () => {
    mountApp("/", () => ({ continueWatching: [], recentlyAdded: [], genres: [] }), { ...stored, isAdmin: true });
    await userEvent.setup().click(await screen.findByRole("button", { name: /profile menu|Anna/i }));
    expect(screen.getByRole("link", { name: "Admin" }).getAttribute("href")).toBe("/admin/");
  });
});
