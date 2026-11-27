import { cleanup, fireEvent, render, screen, within } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import Layout from "./Layout";

afterEach(cleanup);

describe("Layout and Nav", () => {
  it("links every section and marks the current one", () => {
    const onSignOut = vi.fn();
    render(() => (
      <Layout current="devices" user="jesse" serverName="Home server" version="1.2.3" onSignOut={onSignOut}>
        <p>content</p>
      </Layout>
    ));
    const nav = screen.getByRole("navigation", { name: "Administration" });
    const hrefs = within(nav).getAllByRole("link").map((a) => a.getAttribute("href"));
    expect(hrefs).toEqual(["/admin/", "/admin/libraries", "/admin/profiles", "/admin/users", "/admin/devices", "/admin/settings", "/web/account"]);
    expect(screen.queryByRole("link", { name: "Administrators" })).toBeNull();
    expect(screen.getByRole("link", { name: "Devices" }).getAttribute("aria-current")).toBe("page");
    expect(screen.getByRole("link", { name: "Overview" }).getAttribute("aria-current")).toBeNull();
    // My account is the web app's page: a full page load, not the router.
    const account = screen.getByRole("link", { name: "jesse" });
    expect(account.getAttribute("href")).toBe("/web/account");
    expect(account.getAttribute("title")).toBe("My account");
    expect(account.getAttribute("rel")).toBe("external");
    expect(screen.getByRole("img", { name: "Yomi" }).getAttribute("src")).toContain("yomi-logo");
    expect(screen.getByText("Home server")).toBeTruthy();
    expect(screen.getByText("Version 1.2.3")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
    expect(onSignOut).toHaveBeenCalledTimes(1);
    expect(screen.getByText("content")).toBeTruthy();
  });
});
