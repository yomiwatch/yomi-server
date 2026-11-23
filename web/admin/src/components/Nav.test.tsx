import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import userEvent from "@testing-library/user-event";
import Layout from "./Layout";

afterEach(cleanup);

describe("Layout and Nav", () => {
  it("links every section and marks the current one", () => {
    const onSignOut = vi.fn();
    render(() => (
      <Layout current="devices" user="jesse" serverName="Thuisserver" version="1.2.3" onSignOut={onSignOut}>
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
    expect(screen.getByText("Thuisserver")).toBeTruthy();
    expect(screen.getByText("Version 1.2.3")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
    expect(onSignOut).toHaveBeenCalledTimes(1);
    expect(screen.getByText("content")).toBeTruthy();
  });

  it("has a menu button that opens the navigation", () => {
    render(() => (
      <Layout current="overview" user="jesse" serverName="S" version="1" onSignOut={() => {}}>
        <p>content</p>
      </Layout>
    ));
    const menu = screen.getByRole("button", { name: "Menu" });
    expect(menu.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(menu);
    expect(menu.getAttribute("aria-expanded")).toBe("true");
  });
});

describe("phone menu", () => {
  it("traps focus while open and closes on Escape", async () => {
    const user = userEvent.setup();
    render(() => (
      <Layout current="overview" user="jesse" serverName="S" version="1" onSignOut={() => {}}>
        <button type="button">In page</button>
      </Layout>
    ));
    const menu = screen.getByRole("button", { name: "Menu" });
    await user.click(menu);
    const signOut = screen.getByRole("button", { name: "Sign out" });
    signOut.focus();
    await user.tab();
    expect(document.activeElement).toBe(menu);
    await user.tab({ shift: true });
    expect(document.activeElement).toBe(signOut);
    await user.keyboard("{Escape}");
    expect(menu.getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(menu);
  });
});
