import { cleanup, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Detail } from "@yomiwatch/sdk/api/types";
import { item, mountApp } from "./test-server";
import { placePanel } from "./TracksPanel";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  localStorage.clear();
});

describe("placePanel", () => {
  const view = { width: 1280, height: 800 };
  const header = 84;
  const button = (top: number, left = 100) => ({ top, bottom: top + 44, left, right: left + 180 });

  it("opens below the button when the panel fits there", () => {
    expect(placePanel(button(200), { width: 560, height: 300 }, view, header)).toEqual({ up: false, top: 252, bottom: null, left: 100, maxHeight: 536 });
  });

  it("prefers below with reasonable room (260px), scrolling inside, even when the panel is taller", () => {
    // bottom 520: 800 - 520 - 8 - 12 = 260 below, far more above.
    expect(placePanel(button(476), { width: 560, height: 452 }, view, header)).toEqual({ up: false, top: 528, bottom: null, left: 100, maxHeight: 260 });
  });

  it("flips upward only when below is under the threshold and above is larger", () => {
    // 800 - 644 - 20 = 136 below; above down to the header: 600 - 8 - 84 = 508.
    expect(placePanel(button(600), { width: 560, height: 300 }, view, header)).toEqual({ up: true, top: null, bottom: 208, left: 100, maxHeight: 508 });
    // 220 below is under 240 but the small panel fits: stays below.
    expect(placePanel(button(516), { width: 560, height: 200 }, view, header).up).toBe(false);
  });

  it("never reaches above the header when opening upward", () => {
    const p = placePanel(button(600), { width: 560, height: 2000 }, view, header);
    expect(p.up).toBe(true);
    expect(view.height - p.bottom! - p.maxHeight).toBeGreaterThanOrEqual(header);
    // Without a header in view the viewport margin is kept.
    expect(placePanel(button(600), { width: 560, height: 2000 }, view, 0).maxHeight).toBe(580);
  });

  it("stays below when above has less room", () => {
    const p = placePanel(button(240), { width: 560, height: 900 }, view, header);
    expect(p.up).toBe(false);
    expect(p.maxHeight).toBe(496);
  });

  it("keeps the panel inside the viewport horizontally", () => {
    expect(placePanel(button(200, 1100), { width: 560, height: 300 }, view, header).left).toBe(1280 - 12 - 560);
    expect(placePanel(button(200, 1100), { width: 2000, height: 300 }, view, header).left).toBe(12);
  });
});

describe("audio & subtitles on the title page", () => {
  const movie: Detail = {
    ...item(4),
    durationS: 3600,
    audio: [
      { index: 1, codec: "aac", language: "eng", channels: 2, default: true },
      { index: 2, codec: "aac", language: "nld", channels: 6, default: false },
    ],
    subtitles: [{ index: 3, codec: "subrip", language: "nld", image: false, default: false, forced: false }],
  };
  const open = async () => {
    const user = userEvent.setup();
    mountApp("/title/4", (c) => (c.path === "/api/v1/items/4" ? movie : undefined));
    const button = await screen.findByRole("button", { name: "Audio & subtitles" });
    await user.click(button);
    return { user, button, panel: await screen.findByRole("dialog", { name: "Audio & subtitles" }) };
  };

  it("shows audio and subtitles side by side, the current choices marked, focus on the chosen audio", async () => {
    const { panel } = await open();
    expect(panel.querySelector(".tracks-lists")?.classList.contains("tracks-two")).toBe(true);
    const audio = within(panel).getByRole("group", { name: "Audio" });
    const subs = within(panel).getByRole("group", { name: "Subtitles" });
    const english = within(audio).getByRole("button", { name: /English/, pressed: true });
    expect(within(subs).getByRole("button", { name: "Off", pressed: true })).toBeTruthy();
    expect(document.activeElement).toBe(english);
    expect(panel.getAttribute("aria-modal")).toBeNull();
  });

  it("marks a new choice and remembers it", async () => {
    const { user, panel } = await open();
    await user.click(within(panel).getByRole("button", { name: /Dutch 5\.1/ }));
    const subs = within(panel).getByRole("group", { name: "Subtitles" });
    await user.click(within(subs).getByRole("button", { name: "Dutch" }));
    expect(within(panel).getByRole("button", { name: /Dutch 5\.1/, pressed: true })).toBeTruthy();
    expect(within(subs).getByRole("button", { name: "Dutch", pressed: true })).toBeTruthy();
    expect(within(subs).getByRole("button", { name: "Off", pressed: false })).toBeTruthy();
  });

  it("scrolling inside the panel does not place it again; scrolling the page does", async () => {
    const { panel } = await open();
    const rect = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect");
    panel.querySelector(".tracks-lists")!.dispatchEvent(new Event("scroll"));
    expect(rect).not.toHaveBeenCalled();
    document.dispatchEvent(new Event("scroll"));
    expect(rect).toHaveBeenCalled();
    rect.mockRestore();
  });

  it("Escape closes it and returns the focus to the button", async () => {
    const { user, button } = await open();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(button);
    expect(button.getAttribute("aria-expanded")).toBe("false");
  });

  it("the close button closes it and returns the focus", async () => {
    const { user, button, panel } = await open();
    await user.click(within(panel).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(button);
  });

  it("Tab past the last choice leaves and closes it", async () => {
    const { user, panel } = await open();
    within(within(panel).getByRole("group", { name: "Subtitles" })).getByRole("button", { name: "Dutch" }).focus();
    await user.tab();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("is a bottom sheet with a close button on a phone", async () => {
    vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("max-width"), media: q, addEventListener() {}, removeEventListener() {} }));
    const { user, button, panel } = await open();
    expect(panel.getAttribute("aria-modal")).toBe("true");
    expect(within(panel).getByRole("group", { name: "Audio" })).toBeTruthy();
    await user.click(within(panel).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(button);
  });
});
