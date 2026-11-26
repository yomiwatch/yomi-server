import { cleanup, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { anna, bob, mountApp } from "./test-server";

const emptyHome = () => ({ continueWatching: [], recentlyAdded: [] });
const routes = (call: { path: string }) => (call.path === "/api/v1/home" ? emptyHome() : undefined);

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("shell", () => {
  it("desktop menu and mobile tab bar both render the sections", async () => {
    mountApp("/", routes);
    const menu = await screen.findByRole("navigation", { name: "Main menu" });
    const href = (nav: HTMLElement, name: string) => within(nav).getByRole("link", { name }).getAttribute("href");
    expect(href(menu, "Home")).toBe("/");
    expect(href(menu, "Movies")).toBe("/films");
    expect(href(menu, "Series")).toBe("/series");
    expect(href(menu, "Favorites")).toBe("/favorieten");
    const tabs = screen.getByRole("navigation", { name: "Tabs" });
    expect(href(tabs, "Home")).toBe("/");
    expect(href(tabs, "Movies")).toBe("/films");
    expect(href(tabs, "Series")).toBe("/series");
    expect(href(tabs, "Search")).toBe("/zoeken");
    expect(href(tabs, "Favorites")).toBe("/favorieten");
    expect(within(tabs).getByRole("link", { name: "Home" }).getAttribute("aria-current")).toBe("page");
  });

  it("account menu hides 'Manage household' for a non-manager", async () => {
    const user = userEvent.setup();
    mountApp("/", routes, { canManage: false });
    await user.click(await screen.findByRole("button", { name: "Profile Anna, open menu" }));
    expect(screen.getByRole("link", { name: "Devices" }).getAttribute("href")).toBe("/account/apparaten");
    expect(screen.getByRole("link", { name: "Password" }).getAttribute("href")).toBe("/account/wachtwoord");
    expect(screen.getByRole("button", { name: "Sign out" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Manage household" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Other profile" })).toBeNull();
  });

  it("account menu offers 'Manage household' to a manager and 'Other profile' with several profiles", async () => {
    const user = userEvent.setup();
    mountApp("/", routes, { canManage: true, profiles: [anna, bob] });
    await screen.findByRole("heading", { name: "Who's watching?" });
    await user.click(screen.getByRole("button", { name: "Anna" }));
    await user.click(await screen.findByRole("button", { name: "Profile Anna, open menu" }));
    expect(screen.getByRole("link", { name: "Manage household" }).getAttribute("href")).toBe("/account/huishouden");
    await user.click(screen.getByRole("button", { name: "Other profile" }));
    expect(await screen.findByRole("heading", { name: "Who's watching?" })).toBeTruthy();
  });

  it("search field navigates to /zoeken?q=", async () => {
    const user = userEvent.setup();
    mountApp("/", (c) => (c.path.startsWith("/api/v1/search") ? { items: [] } : routes(c)));
    const field = await screen.findByRole("searchbox", { name: "Search" });
    await user.type(field, "ring");
    await waitFor(() => expect(window.location.pathname + window.location.search).toBe("/zoeken?q=ring"));
  });
});
