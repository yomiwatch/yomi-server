import { cleanup, render, screen } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import Layout from "./Layout";
import { resetPageFocus } from "./page";

/** Pretends the window is `width` px wide for matchMedia max-width queries. */
function viewport(width: number) {
  const listeners = new Set<() => void>();
  vi.stubGlobal("matchMedia", (query: string) => {
    const max = /max-width:\s*([\d.]+)px/.exec(query);
    return {
      matches: max ? width <= Number(max[1]) : false,
      media: query,
      addEventListener: (_: string, l: () => void) => listeners.add(l),
      removeEventListener: (_: string, l: () => void) => listeners.delete(l),
    };
  });
}

function renderLayout() {
  return render(() => (
    <Layout current="profiles" user="jesse" serverName="S" version="1" onSignOut={() => {}}>
      <h1>Profiles</h1>
      <button type="button">In page</button>
    </Layout>
  ));
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  resetPageFocus();
  document.title = "";
});

describe("Layout at 390 px", () => {
  it("shows a top bar with the page title and a menu button, and hides the side nav", () => {
    viewport(390);
    renderLayout();
    const menu = screen.getByRole("button", { name: "Menu" });
    expect(menu.getAttribute("aria-expanded")).toBe("false");
    expect(menu.getAttribute("aria-controls")).toBe("main-nav");
    expect(screen.getByRole("banner").textContent).toContain("Profiles");
    expect(screen.queryByRole("navigation")).toBeNull();
  });

  it("opens the navigation as a sheet and closes it with Escape", async () => {
    viewport(390);
    const user = userEvent.setup();
    renderLayout();
    const menu = screen.getByRole("button", { name: "Menu" });
    await user.click(menu);
    expect(menu.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByRole("navigation")).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(menu.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByRole("navigation")).toBeNull();
    expect(document.activeElement).toBe(menu);
  });

  it("closes the menu when a link is followed", async () => {
    viewport(390);
    const user = userEvent.setup();
    renderLayout();
    await user.click(screen.getByRole("button", { name: "Menu" }));
    screen.getByRole("link", { name: "Profiles" }).addEventListener("click", (e) => e.preventDefault());
    await user.click(screen.getByRole("link", { name: "Profiles" }));
    expect(screen.queryByRole("navigation")).toBeNull();
  });
});

describe("phone menu focus", () => {
  it("traps focus while open and returns it to the menu button on Escape", async () => {
    viewport(390);
    const user = userEvent.setup();
    renderLayout();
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

describe("phone menu sheet", () => {
  it("moves focus to the first link and makes the page inert while open", async () => {
    viewport(390);
    const user = userEvent.setup();
    renderLayout();
    const menu = screen.getByRole("button", { name: "Menu" });
    const main = document.getElementById("main")!;
    expect(main.hasAttribute("inert")).toBe(false);
    await user.click(menu);
    expect(document.activeElement).toBe(screen.getByRole("link", { name: "Overview" }));
    expect(main.hasAttribute("inert")).toBe(true);
    await user.click(menu);
    expect(menu.getAttribute("aria-expanded")).toBe("false");
    expect(main.hasAttribute("inert")).toBe(false);
    expect(document.activeElement).toBe(menu);
  });

  it("handles Escape and Tab when focus fell back to the body", async () => {
    viewport(390);
    const user = userEvent.setup();
    renderLayout();
    const menu = screen.getByRole("button", { name: "Menu" });
    await user.click(menu);
    (document.activeElement as HTMLElement).blur();
    expect(document.activeElement).toBe(document.body);
    await user.tab();
    expect(document.activeElement).toBe(menu);
    (document.activeElement as HTMLElement).blur();
    await user.keyboard("{Escape}");
    expect(menu.getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(menu);
  });
});

describe("Layout at 1280 px", () => {
  it("shows the side nav and no menu button", () => {
    viewport(1280);
    renderLayout();
    expect(screen.getByRole("navigation")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Menu" })).toBeNull();
  });

  it("has a skip link to the content", () => {
    viewport(1280);
    renderLayout();
    expect(screen.getByRole("link", { name: "Skip to content" }).getAttribute("href")).toBe("#main");
    expect(document.getElementById("main")).toBeTruthy();
  });

  it("moves focus to the content without a history entry when the skip link is used", async () => {
    viewport(1280);
    const user = userEvent.setup();
    renderLayout();
    const before = window.location.href;
    const length = window.history.length;
    const skip = screen.getByRole("link", { name: "Skip to content" });
    skip.focus();
    await user.keyboard("{Enter}");
    expect(document.activeElement).toBe(document.getElementById("main"));
    expect(window.location.href).toBe(before);
    expect(window.history.length).toBe(length);
  });
});

describe("page title and focus", () => {
  it("sets the document title and leaves focus alone on the first page", () => {
    viewport(1280);
    renderLayout();
    expect(document.title).toBe("Profiles – Yomi");
    expect(document.activeElement).toBe(document.body);
  });

  it("moves focus to the page heading on a later page", () => {
    viewport(1280);
    const first = renderLayout();
    first.unmount();
    renderLayout();
    const h1 = screen.getByRole("heading", { level: 1, name: "Profiles" });
    expect(document.activeElement).toBe(h1);
    expect(h1.getAttribute("tabindex")).toBe("-1");
  });
});
