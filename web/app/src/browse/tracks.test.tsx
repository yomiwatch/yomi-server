import { cleanup, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Detail } from "@yomiwatch/sdk/api/types";
import { item, json, mountApp, type Call } from "./test-server";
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

  /** A server that keeps the per-title choice and answers the detail's tracks from it. */
  const choosing = (start: Detail["tracks"]) => {
    let tracks = start;
    let choice: { audioLanguage: string; subtitleLanguage: string } | null = null;
    return mountApp("/title/4", (c) => {
      if (c.path === "/api/v1/items/4/track-choice" && c.method === "PUT") {
        choice = c.body as typeof choice;
        tracks = { audioIndex: choice!.audioLanguage === "nld" ? 2 : 1, subtitleIndex: choice!.subtitleLanguage === "nld" ? 3 : null, source: "title" };
        return json(204, null);
      }
      if (c.path === "/api/v1/items/4/track-choice" && c.method === "DELETE") {
        tracks = start;
        return json(204, null);
      }
      if (c.path === "/api/v1/items/4") return { ...movie, tracks };
      return undefined;
    });
  };
  const choices = (calls: Call[]) => calls.filter((c) => c.path === "/api/v1/items/4/track-choice");
  const openPanel = async () => {
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Audio & subtitles" }));
    return { user, panel: await screen.findByRole("dialog", { name: "Audio & subtitles" }) };
  };

  it("shows the server's tracks as the current choice", async () => {
    choosing({ audioIndex: 2, subtitleIndex: 3, source: "profile" });
    const { panel } = await openPanel();
    expect(within(panel).getByRole("button", { name: /Dutch 5\.1/, pressed: true })).toBeTruthy();
    const subs = within(panel).getByRole("group", { name: "Subtitles" });
    expect(within(subs).getByRole("button", { name: "Dutch", pressed: true })).toBeTruthy();
    expect(within(panel).queryByRole("button", { name: "Use profile default" })).toBeNull();
  });

  it("a pick stores the picked tracks' languages for the title and reloads", async () => {
    const calls = choosing({ audioIndex: 1, subtitleIndex: null, source: "profile" });
    const { user, panel } = await openPanel();
    await user.click(within(panel).getByRole("button", { name: /Dutch 5\.1/ }));
    await waitFor(() =>
      expect(choices(calls)[0]).toMatchObject({ method: "PUT", body: { audioLanguage: "nld", subtitleLanguage: "" } }),
    );
    await waitFor(() => expect(calls.filter((c) => c.path === "/api/v1/items/4" && c.method === "GET").length).toBeGreaterThanOrEqual(2));
    const subs = within(panel).getByRole("group", { name: "Subtitles" });
    await user.click(within(subs).getByRole("button", { name: "Dutch" }));
    await waitFor(() =>
      expect(choices(calls).at(-1)?.body).toEqual({ audioLanguage: "nld", subtitleLanguage: "nld" }),
    );
    await waitFor(() => expect(within(subs).getByRole("button", { name: "Dutch", pressed: true })).toBeTruthy());
    expect(within(panel).getByRole("button", { name: /Dutch 5\.1/, pressed: true })).toBeTruthy();
    expect(localStorage.length).toBe(0);
  });

  it("offers \"Use profile default\" only for a per-title choice; it clears the choice", async () => {
    const calls = choosing({ audioIndex: 1, subtitleIndex: null, source: "profile" });
    const { user, panel } = await openPanel();
    expect(within(panel).queryByRole("button", { name: "Use profile default" })).toBeNull();
    await user.click(within(panel).getByRole("button", { name: /Dutch 5\.1/ }));
    const reset = await within(panel).findByRole("button", { name: "Use profile default" });
    await user.click(reset);
    await waitFor(() => expect(choices(calls).at(-1)?.method).toBe("DELETE"));
    await waitFor(() => expect(within(panel).queryByRole("button", { name: "Use profile default" })).toBeNull());
    expect(within(panel).getByRole("button", { name: /English/, pressed: true })).toBeTruthy();
  });

  it("an untagged subtitle can't be remembered: it says so and shows the server's choice", async () => {
    const untagged: Detail = { ...movie, subtitles: [{ index: 5, codec: "subrip", language: "und", image: false, default: false, forced: false }] };
    const calls = mountApp("/title/4", (c) => (c.path === "/api/v1/items/4" ? { ...untagged, tracks: { audioIndex: 1, subtitleIndex: null, source: "profile" } } : undefined));
    const { user, panel } = await openPanel();
    const subs = within(panel).getByRole("group", { name: "Subtitles" });
    await user.click(within(subs).getByRole("button", { name: /und|Undetermined|Unknown/ }));
    expect(await within(panel).findByText("Couldn't remember this choice")).toBeTruthy();
    expect(within(subs).getByRole("button", { name: "Off", pressed: true })).toBeTruthy();
    expect(choices(calls)).toHaveLength(0);
  });

  it("keeps the pick when it was saved but the reload failed", async () => {
    let saved = false;
    mountApp("/title/4", (c) => {
      if (c.path === "/api/v1/items/4/track-choice") {
        saved = true;
        return json(204, null);
      }
      if (c.path === "/api/v1/items/4") return saved ? json(500, { code: "internal_error" }) : { ...movie, tracks: { audioIndex: 1, subtitleIndex: null, source: "profile" } };
      return undefined;
    });
    const { user, panel } = await openPanel();
    await user.click(within(panel).getByRole("button", { name: /Dutch 5\.1/ }));
    await waitFor(() => expect(saved).toBe(true));
    await new Promise((r) => setTimeout(r, 50));
    expect(within(panel).getByRole("button", { name: /Dutch 5\.1/, pressed: true })).toBeTruthy();
    expect(within(panel).queryByText("Couldn't remember this choice")).toBeNull();
    // The choice is stored for the title, so it can be cleared.
    expect(within(panel).getByRole("button", { name: "Use profile default" })).toBeTruthy();
  });

  it("an earlier pick's reload does not undo a newer pick", async () => {
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    let puts = 0;
    let tracks: Detail["tracks"] = { audioIndex: 1, subtitleIndex: null, source: "profile" };
    mountApp("/title/4", async (c) => {
      if (c.path === "/api/v1/items/4/track-choice") {
        // The first save hangs until released, after the second is saved and reloaded.
        if (++puts === 1) await gate;
        else {
          const b = c.body as { audioLanguage: string; subtitleLanguage: string };
          tracks = { audioIndex: b.audioLanguage === "nld" ? 2 : 1, subtitleIndex: b.subtitleLanguage === "nld" ? 3 : null, source: "title" };
        }
        return json(204, null);
      }
      if (c.path === "/api/v1/items/4") return { ...movie, tracks };
      return undefined;
    });
    const { user, panel } = await openPanel();
    await user.click(within(panel).getByRole("button", { name: /Dutch 5\.1/ }));
    const subs = within(panel).getByRole("group", { name: "Subtitles" });
    await user.click(within(subs).getByRole("button", { name: "Dutch" }));
    release();
    await waitFor(() => expect(puts).toBe(2));
    await waitFor(() => expect(within(subs).getByRole("button", { name: "Dutch", pressed: true })).toBeTruthy());
    await new Promise((r) => setTimeout(r, 50));
    expect(within(subs).getByRole("button", { name: "Dutch", pressed: true })).toBeTruthy();
  });

  it("a failed save says so and shows the server's choice again", async () => {
    mountApp("/title/4", (c) => {
      if (c.path === "/api/v1/items/4/track-choice") return json(500, { code: "internal_error" });
      if (c.path === "/api/v1/items/4") return { ...movie, tracks: { audioIndex: 1, subtitleIndex: null, source: "profile" } };
      return undefined;
    });
    const { user, panel } = await openPanel();
    await user.click(within(panel).getByRole("button", { name: /Dutch 5\.1/ }));
    expect(await within(panel).findByText("Couldn't remember this choice")).toBeTruthy();
    expect(within(panel).getByRole("button", { name: /English/, pressed: true })).toBeTruthy();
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
