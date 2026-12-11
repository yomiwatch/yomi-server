import { fireEvent, screen, waitFor } from "@solidjs/testing-library";
import { beforeEach, describe, expect, it } from "vitest";
import type { Settings, SubtitleProvider } from "../../api/types";
import { baseSettings, open, srv, useFakeServer, type Reply } from "./testServer";

useFakeServer();

type Row = SubtitleProvider;

const opensubtitles: Row = {
  id: "opensubtitles",
  name: "OpenSubtitles.com",
  enabled: true,
  available: true,
  configured: true,
  quota: true,
  remaining: 14,
};
const gone: Row = {
  id: "gone",
  name: "Gone Subs",
  enabled: false,
  available: false,
  configured: true,
  quota: false,
  remaining: null,
};
const fresh: Row = {
  id: "fresh",
  name: "Fresh Subs",
  enabled: false,
  available: true,
  configured: false,
  quota: false,
  remaining: null,
};

let providers: Row[];

/** What the server does with a PUT /subtitles/providers body (roughly). */
function applyProviders(b: { order?: string[]; enabled?: Record<string, boolean> }): Row[] {
  let list = providers.map((p) => ({ ...p, enabled: b.enabled?.[p.id] ?? p.enabled }));
  if (b.order) list = [...b.order.map((id) => list.find((p) => p.id === id)!), ...list.filter((p) => !b.order!.includes(p.id))];
  providers = list;
  return list;
}

beforeEach(() => {
  srv.settings = { ...baseSettings, subtitleLanguages: [], subtitleTimes: ["03:00", "15:00"] };
  providers = [opensubtitles, gone, fresh];
  srv.routes["GET /subtitles/providers"] = () => [200, providers];
  srv.routes["PUT /subtitles/providers"] = (b) => [200, applyProviders(b as Parameters<typeof applyProviders>[0])];
  srv.routes["GET /subtitles/status"] = () => [200, { enabled: true, downloadedToday: 3, remaining: 17, nextRun: 0, running: false }];
});

function start(extra: Partial<Settings> = {}) {
  srv.settings = { ...srv.settings, ...extra };
  open("settings/subtitles");
}

async function loaded() {
  await screen.findByLabelText("Add a language");
  await screen.findByText("OpenSubtitles.com");
}

/** The providers' names in the order shown. */
function rowNames(): string[] {
  const card = screen.getByRole("region", { name: "Providers" });
  return [...card.querySelectorAll(".provider-name")].map((el) => el.textContent ?? "");
}

const button = (name: string) => screen.getByRole("button", { name }) as HTMLButtonElement;

describe("Subtitles: languages and times", () => {
  it("loads them", async () => {
    start({ subtitleLanguages: ["nl"] });
    await loaded();
    expect(screen.getByRole("heading", { level: 1, name: "Subtitles" })).toBeTruthy();
    expect(screen.getByText("Dutch")).toBeTruthy();
    expect(screen.getByText("03:00")).toBeTruthy();
    expect(screen.getByText("15:00")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
  });

  it("saves only the changed fields with PUT /settings", async () => {
    start();
    await loaded();
    fireEvent.change(screen.getByLabelText("Add a language"), { target: { value: "en" } });
    fireEvent.input(screen.getByLabelText("Add a time"), { target: { value: "22:30" } });
    fireEvent.click(button("Add time"));
    fireEvent.click(button("Remove 03:00"));
    fireEvent.click(button("Save"));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ subtitleLanguages: ["en"], subtitleTimes: ["15:00", "22:30"] }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(srv.calls).not.toContain("PUT /subtitles/providers");
  });

  it("shows the audio check switch on by default and saves it off", async () => {
    start();
    await loaded();
    const sw = screen.getByRole("switch", { name: "Check against the audio" });
    expect(sw.getAttribute("aria-checked")).toBe("true");
    expect(screen.getByText("For videos without a built-in subtitle. Reads the audio once per video; turn off on slow hardware.")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
    fireEvent.click(sw);
    fireEvent.click(button("Save"));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ subtitleAudioSync: false }));
  });

  it("shows the audio check off as saved", async () => {
    start({ subtitleAudioSync: false });
    await loaded();
    expect(screen.getByRole("switch", { name: "Check against the audio" }).getAttribute("aria-checked")).toBe("false");
  });

  it("removes a language", async () => {
    start({ subtitleLanguages: ["nl", "en"] });
    await loaded();
    fireEvent.click(button("Remove Dutch"));
    fireEvent.click(button("Save"));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ subtitleLanguages: ["en"] }));
  });

  it("adds a time with Enter, without saving the form", async () => {
    start();
    await loaded();
    const input = screen.getByLabelText("Add a time");
    fireEvent.input(input, { target: { value: "22:30" } });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(screen.getByText("22:30")).toBeTruthy();
    expect(srv.calls).not.toContain("PUT /settings");
    expect(screen.getByRole("region", { name: "Search times" })).toBeTruthy();
    expect(screen.getByRole("region", { name: "Languages" })).toBeTruthy();
  });

  it("refuses a time that is not filled in", async () => {
    start();
    await loaded();
    fireEvent.click(button("Add time"));
    expect(await screen.findByText("Fill in 1 to 6 times, like 03:00.")).toBeTruthy();
  });

  it("shows today's downloads", async () => {
    start();
    await loaded();
    expect(await screen.findByText("Downloaded today: 3 / 20")).toBeTruthy();
  });

  it("leaves the status out while subtitles are off", async () => {
    srv.routes["GET /subtitles/status"] = () => [409, { error: "off", code: "subtitles_off" }];
    start();
    await loaded();
    await waitFor(() => expect(srv.calls).toContain("GET /subtitles/status"));
    expect(screen.queryByText(/Downloaded today/)).toBeNull();
  });
});

describe("Subtitles: providers", () => {
  it("lists them in order with their state", async () => {
    start();
    await loaded();
    expect(rowNames()).toEqual(["OpenSubtitles.com", "Gone Subs", "Fresh Subs"]);
    expect(screen.getByText("14 downloads left")).toBeTruthy();
    expect(screen.getByText("Not available in this build")).toBeTruthy();
    expect(screen.getByText("Not set up")).toBeTruthy();
    expect(screen.getByRole("switch", { name: "OpenSubtitles.com" }).getAttribute("aria-checked")).toBe("true");
    expect(screen.getByRole("switch", { name: "Fresh Subs" }).getAttribute("aria-checked")).toBe("false");
  });

  it("disables the switch of a provider that is not available", async () => {
    start();
    await loaded();
    expect((screen.getByRole("switch", { name: "Gone Subs" }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("switch", { name: "Fresh Subs" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("disables up on the first row and down on the last", async () => {
    start();
    await loaded();
    expect(button("Move OpenSubtitles.com up").disabled).toBe(true);
    expect(button("Move OpenSubtitles.com down").disabled).toBe(false);
    expect(button("Move Gone Subs up").disabled).toBe(false);
    expect(button("Move Gone Subs down").disabled).toBe(false);
    expect(button("Move Fresh Subs up").disabled).toBe(false);
    expect(button("Move Fresh Subs down").disabled).toBe(true);
  });

  it("disables both with one provider", async () => {
    providers = [opensubtitles];
    start();
    await loaded();
    expect(button("Move OpenSubtitles.com up").disabled).toBe(true);
    expect(button("Move OpenSubtitles.com down").disabled).toBe(true);
  });

  it("saves the order and the switches with the page's Save", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("switch", { name: "Fresh Subs" }));
    fireEvent.click(button("Move OpenSubtitles.com down"));
    expect(rowNames()).toEqual(["Gone Subs", "OpenSubtitles.com", "Fresh Subs"]);
    expect(screen.getByText("You have unsaved changes")).toBeTruthy();
    fireEvent.click(button("Save"));
    await waitFor(() =>
      expect(srv.bodies["PUT /subtitles/providers"]).toEqual({
        order: ["gone", "opensubtitles", "fresh"],
        enabled: { fresh: true },
      }),
    );
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(srv.calls).not.toContain("PUT /settings");
    expect(rowNames()).toEqual(["Gone Subs", "OpenSubtitles.com", "Fresh Subs"]);
    expect(screen.getByRole("switch", { name: "Fresh Subs" }).getAttribute("aria-checked")).toBe("true");
  });

  it("sends the settings first, then the providers", async () => {
    start();
    await loaded();
    fireEvent.change(screen.getByLabelText("Add a language"), { target: { value: "en" } });
    fireEvent.click(screen.getByRole("switch", { name: "OpenSubtitles.com" }));
    fireEvent.click(button("Save"));
    await waitFor(() => expect(srv.bodies["PUT /subtitles/providers"]).toEqual({ order: ["opensubtitles", "gone", "fresh"], enabled: { opensubtitles: false } }));
    expect(srv.bodies["PUT /settings"]).toEqual({ subtitleLanguages: ["en"] });
    const puts = srv.calls.filter((c) => c.startsWith("PUT"));
    expect(puts).toEqual(["PUT /settings", "PUT /subtitles/providers"]);
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
  });

  it("does not send the providers when the settings fail", async () => {
    srv.routes["PUT /settings"] = () => [400, { error: "bad", code: "invalid_subtitle_languages" }];
    start();
    await loaded();
    fireEvent.change(screen.getByLabelText("Add a language"), { target: { value: "en" } });
    fireEvent.click(screen.getByRole("switch", { name: "OpenSubtitles.com" }));
    fireEvent.click(button("Save"));
    expect(await screen.findByText("Check the highlighted fields.")).toBeTruthy();
    expect(srv.calls).not.toContain("PUT /subtitles/providers");
    // The input stays.
    expect(screen.getByRole("switch", { name: "OpenSubtitles.com" }).getAttribute("aria-checked")).toBe("false");
  });

  it("keeps the saved settings when the providers fail, and retries only the providers", async () => {
    let fail = true;
    srv.routes["PUT /subtitles/providers"] = (b): Reply =>
      fail ? [400, { error: "no", code: "provider_unavailable" }] : [200, applyProviders(b as Parameters<typeof applyProviders>[0])];
    start();
    await loaded();
    fireEvent.change(screen.getByLabelText("Add a language"), { target: { value: "en" } });
    fireEvent.click(screen.getByRole("switch", { name: "Fresh Subs" }));
    fireEvent.click(button("Save"));
    expect(await screen.findByText("This provider isn't available in this build.")).toBeTruthy();
    expect(srv.settings.subtitleLanguages).toEqual(["en"]);
    expect(screen.getByText("English")).toBeTruthy();
    expect(screen.getByText("You have unsaved changes")).toBeTruthy();
    expect(screen.getByRole("switch", { name: "Fresh Subs" }).getAttribute("aria-checked")).toBe("true");
    fail = false;
    srv.calls = [];
    fireEvent.click(button("Save"));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(srv.calls.filter((c) => c.startsWith("PUT"))).toEqual(["PUT /subtitles/providers"]);
    expect(srv.bodies["PUT /subtitles/providers"]).toEqual({ order: ["opensubtitles", "gone", "fresh"], enabled: { fresh: true } });
  });

  it("shows a failed providers save in the bar", async () => {
    srv.routes["PUT /subtitles/providers"] = () => [400, { error: "no", code: "provider_unavailable" }];
    start();
    await loaded();
    fireEvent.click(screen.getByRole("switch", { name: "Fresh Subs" }));
    fireEvent.click(button("Save"));
    expect(await screen.findByText("This provider isn't available in this build.")).toBeTruthy();
    expect(screen.getByText("You have unsaved changes")).toBeTruthy();
  });

  it("Discard puts the order and the switches back", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("switch", { name: "OpenSubtitles.com" }));
    fireEvent.click(button("Move Fresh Subs up"));
    expect(rowNames()).toEqual(["OpenSubtitles.com", "Fresh Subs", "Gone Subs"]);
    fireEvent.click(button("Discard"));
    expect(rowNames()).toEqual(["OpenSubtitles.com", "Gone Subs", "Fresh Subs"]);
    expect(screen.getByRole("switch", { name: "OpenSubtitles.com" }).getAttribute("aria-checked")).toBe("true");
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });

  it("moving back is not a change", async () => {
    start();
    await loaded();
    fireEvent.click(button("Move OpenSubtitles.com down"));
    fireEvent.click(button("Move OpenSubtitles.com up"));
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });
});

describe("Subtitles: managing providers", () => {
  it("has no Set up button and links to Providers", async () => {
    start();
    await loaded();
    expect(screen.queryByRole("button", { name: "Set up" })).toBeNull();
    expect(screen.getByRole("link", { name: "Manage providers" }).getAttribute("href")).toBe("/admin/settings/providers");
    expect(srv.calls).not.toContain("GET /providers");
  });

  it("says so when no provider is added, and hides the list", async () => {
    providers = [];
    start();
    await screen.findByLabelText("Add a language");
    expect(await screen.findByText("No subtitle provider added yet.")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Manage providers" }).getAttribute("href")).toBe("/admin/settings/providers");
    expect(document.querySelector(".provider-list")).toBeNull();
    expect(screen.queryByText("Yomi tries the providers that are on, from top to bottom.")).toBeNull();
  });
});
