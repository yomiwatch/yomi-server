import { cleanup, fireEvent, render, screen, within } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import { setLang } from "../i18n";
import Layout from "./Layout";
import Nav from "./Nav";
import { settingsSections } from "../settingsSections";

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
    expect(hrefs).toEqual(["/admin/", "/admin/movies", "/admin/series", "/admin/libraries", "/admin/profiles", "/admin/users", "/admin/devices", "/admin/settings", "/web/account"]);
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

  it("lists Movies and Series after Overview", () => {
    render(() => (
      <Layout current="overview" user="jesse" serverName="Home" version="1" onSignOut={() => {}}>
        <p>x</p>
      </Layout>
    ));
    const nav = screen.getByRole("navigation", { name: "Administration" });
    const names = () => within(nav).getAllByRole("link").map((a) => a.textContent);
    expect(names().slice(0, 5)).toEqual(["Overview", "Movies", "Series", "Libraries", "Profiles"]);
    setLang("nl");
    try {
      expect(names()[1]).toBe("Films");
    } finally {
      setLang("en");
    }
  });
});

describe("Nav settings submenu", () => {
  const props = { user: "jesse", serverName: "Home", version: "1", onSignOut: () => {} };

  it("lists the settings pages under Settings and marks the current one", () => {
    render(() => <Nav current="settings" currentSection="subtitles" {...props} />);
    const nav = screen.getByRole("navigation", { name: "Administration" });
    const sub = nav.querySelector(".nav-sublist")!;
    const links = within(sub as HTMLElement).getAllByRole("link");
    expect(links.map((a) => a.getAttribute("href"))).toEqual(settingsSections.map((s) => `/admin/settings/${s}`));
    expect(links.map((a) => a.textContent)).toEqual(["General", "Providers", "Metadata", "Subtitles", "Segments", "Transcoding", "Network"]);
    expect(links.map((a) => a.getAttribute("aria-current"))).toEqual([null, null, null, "page", null, null, null]);
    expect(screen.getByRole("link", { name: "Settings" }).getAttribute("aria-current")).toBe("true");
  });

  it("shows no sub-links on other sections", () => {
    render(() => <Nav current="movies" {...props} />);
    expect(document.querySelector(".nav-sublist")).toBeNull();
  });
});
