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
    expect(href(menu, "Home")).toBe("/web");
    expect(href(menu, "Movies")).toBe("/web/movies");
    expect(href(menu, "Series")).toBe("/web/series");
    expect(href(menu, "Favorites")).toBe("/web/favorites");
    const tabs = screen.getByRole("navigation", { name: "Tabs" });
    expect(href(tabs, "Home")).toBe("/web");
    expect(href(tabs, "Movies")).toBe("/web/movies");
    expect(href(tabs, "Series")).toBe("/web/series");
    expect(href(tabs, "Search")).toBe("/web/search");
    expect(href(tabs, "Favorites")).toBe("/web/favorites");
    expect(within(tabs).getByRole("link", { name: "Home" }).getAttribute("aria-current")).toBe("page");
  });

  it("account menu hides 'Household' for a non-manager", async () => {
    const user = userEvent.setup();
    mountApp("/", routes, { canManage: false });
    await user.click(await screen.findByRole("button", { name: "Profile Anna, open menu" }));
    expect(screen.getByRole("link", { name: "Devices" }).getAttribute("href")).toBe("/web/account/devices");
    // Password management stays on the account page, not in this menu.
    expect(screen.queryByRole("link", { name: "Password" })).toBeNull();
    expect(screen.getByRole("button", { name: "Sign out" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Household" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Switch profile" })).toBeNull();
  });

  it("account menu offers 'Household' to a manager and 'Switch profile' with several profiles", async () => {
    const user = userEvent.setup();
    mountApp("/", routes, { canManage: true, profiles: [anna, bob] });
    await screen.findByRole("heading", { name: "Who's watching?" });
    await user.click(screen.getByRole("button", { name: "Anna" }));
    await user.click(await screen.findByRole("button", { name: "Profile Anna, open menu" }));
    expect(screen.getByRole("link", { name: "Household" }).getAttribute("href")).toBe("/web/account/household");
    // Switch profile comes first, as on the TV.
    const items = screen.getByRole("button", { name: "Switch profile" }).closest("ul")!.querySelectorAll("li");
    expect(items[0].textContent).toBe("Switch profile");
    await user.click(screen.getByRole("button", { name: "Switch profile" }));
    expect(await screen.findByRole("heading", { name: "Who's watching?" })).toBeTruthy();
  });

  it("'Switch profile' on an account page opens the profile choice", async () => {
    const user = userEvent.setup();
    mountApp("/", routes, { canManage: true, profiles: [anna, bob] });
    await user.click(await screen.findByRole("button", { name: "Anna" }));
    await user.click(await screen.findByRole("button", { name: "Profile Anna, open menu" }));
    await user.click(screen.getByRole("link", { name: "Household" }));
    await waitFor(() => expect(window.location.pathname).toBe("/web/account/household"));
    await user.click(await screen.findByRole("button", { name: "Profile Anna, open menu" }));
    await user.click(screen.getByRole("button", { name: "Switch profile" }));
    expect(await screen.findByRole("heading", { name: "Who's watching?" })).toBeTruthy();
    expect(window.location.pathname).toBe("/web/profiles");
  });

  it("search field navigates to /search?q=", async () => {
    const user = userEvent.setup();
    mountApp("/", (c) => (c.path.startsWith("/api/v1/search") ? { items: [] } : routes(c)));
    const field = await screen.findByRole("searchbox", { name: "Search" });
    await user.type(field, "ring");
    await waitFor(() => expect(window.location.pathname + window.location.search).toBe("/web/search?q=ring"));
  });
});
