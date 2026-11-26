import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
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
    const hrefs = screen.getAllByRole("link").map((a) => a.getAttribute("href"));
    for (const h of ["/admin/", "/admin/libraries", "/admin/profiles", "/admin/administrators", "/admin/devices", "/admin/settings", "/admin/account"]) {
      expect(hrefs).toContain(h);
    }
    expect(screen.getByRole("link", { name: "Devices" }).getAttribute("aria-current")).toBe("page");
    expect(screen.getByRole("link", { name: "Overview" }).getAttribute("aria-current")).toBeNull();
    expect(screen.getByRole("link", { name: "jesse" }).getAttribute("href")).toBe("/admin/account");
    expect(screen.getByText("Home server")).toBeTruthy();
    expect(screen.getByText("Version 1.2.3")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
    expect(onSignOut).toHaveBeenCalledTimes(1);
    expect(screen.getByText("content")).toBeTruthy();
  });
});
