import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { HardwareResult, RatingSystem, Settings, Status } from "../api/types";
import { setLang } from "../i18n";
import { forgetServerInfo } from "../auth";

type Reply = [number, unknown?];

let routes: Record<string, (body: unknown) => Reply | Promise<Reply>>;
let calls: string[];
let bodies: Record<string, unknown>;
let settings: Settings;
let signals: Record<string, AbortSignal | undefined>;

const baseSettings: Settings = {
  serverName: "Home server",
  hasOwnTmdbKey: false,
  tmdbKeySource: "builtin",
  customUrl: "",
  customUrlEffective: "",
  customUrlSource: "",
  addressMode: "connect",
  ratingCountry: "NL",
  metadataLanguage: "nl-NL",
  hardwareMode: "auto",
  maxTranscodes: 2,
  maxTranscodesSource: "default",
  uploadMbps: 0,
  transcodeDir: "/transcode",
  onboardingDone: true,
};

const status: Status = {
  ok: true,
  problems: [],
  version: "1.2.3",
  counts: { movies: 1, series: 1, episodes: 1 },
  watching: [],
  hardware: { kind: "cpu", h264: true, hevc: false, speed4K: 0.5, mode: "auto" },
  connect: {
    state: "registered",
    registered: true,
    address: "192.168.1.20:8443",
    hostname: "abc.yomi.direct",
    certificateExpiresAt: "2027-02-21T10:00:00Z",
    lastError: "",
    lastErrorDetail: null,
  },
  scans: [],
  enrichment: { running: false, done: 0, total: 0 },
};

const ratingSystems: RatingSystem[] = [
  { country: "NL", name: "Kijkwijzer", levels: [{ label: "AL", age: 0 }, { label: "6", age: 6 }] },
  { country: "US", name: "MPA", levels: [{ label: "G", age: 0 }, { label: "PG-13", age: 13 }] },
];

/** What the server does with a PUT /settings body (roughly). */
function applyChanges(b: Record<string, unknown>): Settings {
  const { tmdbKey, maxTranscodes, uploadMbps, ...rest } = b;
  settings = { ...settings, ...(rest as Partial<Settings>) };
  if (typeof tmdbKey === "string") {
    settings.hasOwnTmdbKey = tmdbKey !== "";
    settings.tmdbKeySource = tmdbKey !== "" ? "own" : "builtin";
  }
  if (maxTranscodes === null) settings = { ...settings, maxTranscodes: 2, maxTranscodesSource: "default" };
  else if (typeof maxTranscodes === "number") settings = { ...settings, maxTranscodes, maxTranscodesSource: "setting" };
  if (uploadMbps === null) settings = { ...settings, uploadMbps: 0 };
  else if (typeof uploadMbps === "number") settings = { ...settings, uploadMbps };
  return settings;
}

beforeEach(() => {
  calls = [];
  bodies = {};
  signals = {};
  settings = { ...baseSettings };
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }],
    "GET /settings": () => [200, settings],
    "GET /status": () => [200, status],
    "PUT /settings": (b) => [200, applyChanges(b as Record<string, unknown>)],
    "GET /rating-systems": () => [200, ratingSystems],
  };
  // The router scrolls after navigating; jsdom does not implement it.
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const path = url.replace("/admin/api/v1", "");
    const method = init.method ?? "GET";
    const key = `${method} ${path}`;
    calls.push(key);
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    if (body !== undefined) bodies[key] = body;
    const handler = routes[key];
    signals[key] = init.signal ?? undefined;
    const reply = handler ? handler(body) : ([404, { error: "not found", code: "not_found" }] as Reply);
    // Like fetch: an abort rejects the call.
    const aborted = new Promise<never>((_res, rej) =>
      init.signal?.addEventListener("abort", () => rej(new DOMException("aborted", "AbortError"))),
    );
    const [code, data] = await Promise.race([reply, aborted]);
    return new Response(code === 204 ? null : JSON.stringify(data), { status: code, headers: { "Content-Type": "application/json" } });
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  forgetServerInfo();
  setLang("en");
  localStorage.clear();
});

function start() {
  window.history.replaceState(null, "", "/admin/settings");
  render(() => <App />);
}

async function loaded(): Promise<HTMLInputElement> {
  return (await screen.findByLabelText("Server name")) as HTMLInputElement;
}

describe("Settings", () => {
  it("asks GET /settings and GET /status once on a full load", async () => {
    start();
    await loaded();
    expect(await screen.findByText("Version 1.2.3")).toBeTruthy();
    expect(calls.filter((c) => c === "GET /settings")).toHaveLength(1);
    expect(calls.filter((c) => c === "GET /status")).toHaveLength(1);
  });

  it("loads the settings", async () => {
    start();
    expect((await loaded()).value).toBe("Home server");
    expect((screen.getByLabelText("Language of titles and descriptions") as HTMLSelectElement).value).toBe("nl-NL");
    expect((screen.getByLabelText("Transcodes at the same time (max.)") as HTMLInputElement).value).toBe("2");
    expect((screen.getByLabelText("Temporary folder") as HTMLInputElement).value).toBe("/transcode");
    expect((screen.getByLabelText("Temporary folder") as HTMLInputElement).readOnly).toBe(true);
    expect((screen.getByRole("radio", { name: /Use the built-in key/ }) as HTMLInputElement).checked).toBe(true);
    expect((screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }) as HTMLInputElement).checked).toBe(true);
    expect(await screen.findByText("abc.yomi.direct")).toBeTruthy();
    expect(screen.getByText("Connected")).toBeTruthy();
    // Nothing changed: no save bar.
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
    expect(screen.queryByRole("button", { name: "Save address" })).toBeNull();
  });

  it("sends only maxTranscodes when only that changed", async () => {
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("Transcodes at the same time (max.)"), { target: { value: "3" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ maxTranscodes: 3 }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
  });

  it("shows an unset upload speed as empty", async () => {
    start();
    await loaded();
    expect((screen.getByLabelText("Upload speed at home (Mbit/s)") as HTMLInputElement).value).toBe("");
    expect(screen.getByText(/Not filled in: friends outside your home/)).toBeTruthy();
  });

  it("shows a set upload speed", async () => {
    settings = { ...baseSettings, uploadMbps: 25 };
    start();
    await loaded();
    expect((screen.getByLabelText("Upload speed at home (Mbit/s)") as HTMLInputElement).value).toBe("25");
    expect(screen.queryByText(/Not filled in: friends outside your home/)).toBeNull();
  });

  it("saves the upload speed with the form", async () => {
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("Upload speed at home (Mbit/s)"), { target: { value: "25" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ uploadMbps: 25 }));
  });

  it("clears the upload speed", async () => {
    settings = { ...baseSettings, uploadMbps: 25 };
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("Upload speed at home (Mbit/s)"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ uploadMbps: null }));
  });

  it("shows a server error on the upload field", async () => {
    routes["PUT /settings"] = () => [400, { error: "bad", code: "invalid_upload_speed" }];
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("Upload speed at home (Mbit/s)"), { target: { value: "20000" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Fill in a whole number of Mbit/s, from 1 to 10000.")).toBeTruthy();
  });

  it("shows the Docker setting and sends null for Use Docker setting", async () => {
    settings = { ...baseSettings, maxTranscodes: 4, maxTranscodesSource: "setting" };
    start();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Use Docker setting" }));
    // The Docker hint comes first; the remote hint stays after it.
    expect(
      screen.getByText("After saving, the Docker setting applies (or the default of 2). Viewers outside your home use at most one fewer, so one stays free for home (with 1 they may use it)."),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ maxTranscodes: null }));
  });

  it("says when the limit comes from the Docker setting", async () => {
    settings = { ...baseSettings, maxTranscodes: 3, maxTranscodesSource: "env" };
    start();
    await loaded();
    expect(screen.getByText("From the Docker setting. Viewers outside your home use at most one fewer, so one stays free for home (with 1 they may use it).")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Use Docker setting" })).toBeNull();
  });

  it("shows busy during the hardware test and then the new kind", async () => {
    let finish!: (r: Reply) => void;
    routes["POST /hardware/test"] = () => new Promise<Reply>((resolve) => (finish = resolve));
    start();
    await loaded();
    await screen.findByRole("option", { name: "Automatic (found: CPU)" });
    const button = screen.getByRole("button", { name: "Test hardware again" });
    fireEvent.click(button);
    await waitFor(() => expect(button.getAttribute("aria-busy")).toBe("true"));
    expect(screen.getByText("Testing… this can take up to 2 minutes.")).toBeTruthy();
    const result: HardwareResult = { kind: "qsv", device: "/dev/dri/renderD128", h264: true, hevc: true, tonemap: true, speed4K: 3 };
    finish([200, result]);
    expect(await screen.findByRole("option", { name: "Automatic (found: Intel Quick Sync)" })).toBeTruthy();
    expect(button.getAttribute("aria-busy")).toBeNull();
    expect(calls).toContain("POST /hardware/test");
  });

  it("stops the hardware test when leaving the page", async () => {
    let finish!: (r: Reply) => void;
    routes["POST /hardware/test"] = () => new Promise<Reply>((resolve) => (finish = resolve));
    start();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Test hardware again" }));
    await waitFor(() => expect(calls).toContain("POST /hardware/test"));
    expect(signals["POST /hardware/test"]?.aborted).toBe(false);
    const statusPolls = () => calls.filter((c) => c === "GET /status").length;
    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    await screen.findByRole("heading", { level: 1, name: "Devices" });
    expect(signals["POST /hardware/test"]?.aborted).toBe(true);
    const before = statusPolls();
    finish([200, { kind: "qsv", device: "", h264: true, hevc: true, tonemap: true, speed4K: 3 }]);
    await new Promise((r) => setTimeout(r, 20));
    // No refresh of the status that a finished test would ask for.
    expect(statusPolls()).toBe(before);
  });

  it("translates a hardware test timeout", async () => {
    routes["POST /hardware/test"] = () => [504, { error: "hardware test timed out", code: "hardware_test_timeout" }];
    start();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Test hardware again" }));
    expect(await screen.findByText("The hardware test took too long. The previous result stays in use.")).toBeTruthy();
  });

  it("shows invalid_custom_url translated with the server's reason", async () => {
    routes["PUT /settings"] = () => [400, { error: "custom URL is invalid: must use https", code: "invalid_custom_url" }];
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "http://media.example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("This address isn't valid.")).toBeTruthy();
    expect(screen.getByText("custom URL is invalid: must use https")).toBeTruthy();
    expect(screen.getByLabelText("HTTPS address").getAttribute("aria-invalid")).toBe("true");
    expect(bodies["PUT /settings"]).toEqual({ addressMode: "custom", customUrl: "http://media.example.com" });
    // Still unsaved: the bar stays.
    expect(screen.getByText("You have unsaved changes")).toBeTruthy();
  });

  it("saves an own address with the one Save, together with other changes", async () => {
    start();
    fireEvent.input(await loaded(), { target: { value: "Attic" } });
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: " https://media.example.com " } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(bodies["PUT /settings"]).toEqual({ serverName: "Attic", addressMode: "custom", customUrl: "https://media.example.com" }),
    );
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(screen.queryByText("Takes effect after a restart of the server.")).toBeNull();
    expect((screen.getByRole("radio", { name: /Own address/ }) as HTMLInputElement).checked).toBe(true);
  });

  it("sends only the address mode when switching to Automatic", async () => {
    settings = { ...baseSettings, addressMode: "custom", customUrl: "https://tv.example.com", customUrlEffective: "https://tv.example.com", customUrlSource: "setting" };
    start();
    await loaded();
    expect((screen.getByRole("radio", { name: /Own address/ }) as HTMLInputElement).checked).toBe(true);
    fireEvent.click(screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ addressMode: "connect" }));
  });

  it("asks before switching to Not set up and goes back on Cancel", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Not set up/ }));
    let dialog = await screen.findByRole("dialog", { name: "Turn off the address?" });
    expect(within(dialog).getByText(/Paired TVs can't connect/)).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect((screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }) as HTMLInputElement).checked).toBe(true);
    expect(screen.queryByText("You have unsaved changes")).toBeNull();

    fireEvent.click(screen.getByRole("radio", { name: /Not set up/ }));
    dialog = await screen.findByRole("dialog", { name: "Turn off the address?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Turn off" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect((screen.getByRole("radio", { name: /Not set up/ }) as HTMLInputElement).checked).toBe(true);
    expect(calls).not.toContain("PUT /settings");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ addressMode: "unset" }));
  });

  it("hides Not set up on a VPS", async () => {
    routes["GET /internet"] = () => [200, { vps: true, available: true, reason: "", enabled: true, adminEnabled: true }];
    start();
    await loaded();
    await waitFor(() => expect(screen.queryByRole("radio", { name: /Not set up/ })).toBeNull());
    expect(screen.getByRole("radio", { name: /Automatic via Yomi Connect/ })).toBeTruthy();
  });

  it("warns on a VPS that a wrong own address makes the admin screen unreachable", async () => {
    routes["GET /internet"] = () => [200, { vps: true, available: true, reason: "", enabled: true, adminEnabled: true }];
    start();
    await loaded();
    await waitFor(() => expect(screen.queryByRole("radio", { name: /Not set up/ })).toBeNull());
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "https://media.example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    let dialog = await screen.findByRole("dialog", { name: "Use this address?" });
    expect(within(dialog).getByText(/admin screen can no longer be reached/)).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls).not.toContain("PUT /settings");

    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    dialog = await screen.findByRole("dialog", { name: "Use this address?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Use this address" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ addressMode: "custom", customUrl: "https://media.example.com" }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
  });

  it("shows Not set up and sets up an address without asking", async () => {
    settings = { ...baseSettings, addressMode: "unset" };
    routes["GET /status"] = () => [
      200,
      { ...status, connect: { ...status.connect!, state: "not_set_up", registered: false, hostname: "", address: "", certificateExpiresAt: null } },
    ];
    start();
    await loaded();
    expect((screen.getByRole("radio", { name: /Not set up/ }) as HTMLInputElement).checked).toBe(true);
    expect(await screen.findByText("Not set up", { selector: ".settings-status-value" })).toBeTruthy();
    expect(screen.queryByText("Not registered")).toBeNull();
    fireEvent.click(screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }));
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ addressMode: "connect" }));
  });

  it("shows the setup progress while Yomi Connect starts", async () => {
    routes["GET /status"] = () => [
      200,
      { ...status, connect: { ...status.connect!, state: "starting", registered: false, hostname: "", certificateExpiresAt: null } },
    ];
    start();
    await loaded();
    expect(await screen.findByText("Setting up…")).toBeTruthy();
    expect(screen.getByText("Requesting certificate…")).toBeTruthy();
    expect(screen.queryByText("Not registered")).toBeNull();
  });

  it("shows the TMDB attribution", async () => {
    start();
    await loaded();
    expect(screen.getByText("This product uses the TMDB API but is not endorsed or certified by TMDB.")).toBeTruthy();
  });

  it("sends an own TMDB key and removes it after confirming", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own key/ }));
    // Not a sign-in password: browsers mustn't offer the admin's password here.
    expect(screen.getByLabelText("TMDB API key").getAttribute("autocomplete")).toBe("new-password");
    fireEvent.input(screen.getByLabelText("TMDB API key"), { target: { value: "abc123" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ tmdbKey: "abc123" }));
    expect(await screen.findByText("In use: your own key.")).toBeTruthy();
    expect((screen.getByLabelText("TMDB API key") as HTMLInputElement).value).toBe("");

    fireEvent.click(await screen.findByRole("button", { name: "Remove own key" }));
    const dialog = await screen.findByRole("dialog", { name: "Remove own key?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove own key" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ tmdbKey: "" }));
    expect(await screen.findByText("In use: the built-in key.")).toBeTruthy();
    expect((screen.getByRole("radio", { name: /Use the built-in key/ }) as HTMLInputElement).checked).toBe(true);
  });

  it("asks before switching away from a saved own key, and keeps it on cancel", async () => {
    settings = { ...baseSettings, hasOwnTmdbKey: true, tmdbKeySource: "own" };
    start();
    await loaded();
    expect((screen.getByRole("radio", { name: /Own key/ }) as HTMLInputElement).checked).toBe(true);
    fireEvent.click(screen.getByRole("radio", { name: /Use the built-in key/ }));
    const dialog = await screen.findByRole("dialog", { name: "Remove own key?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect((screen.getByRole("radio", { name: /Own key/ }) as HTMLInputElement).checked).toBe(true);
    expect(calls).not.toContain("PUT /settings");
  });

  it("translates a Yomi Connect error and shows the detail", async () => {
    routes["GET /status"] = () => [
      200,
      { ...status, connect: { ...status.connect!, state: "error", registered: false, lastError: "register_failed", lastErrorDetail: "HTTP 502" } },
    ];
    start();
    await loaded();
    expect(await screen.findByText("Registering with Yomi Connect failed.")).toBeTruthy();
    expect(screen.getByText("HTTP 502")).toBeTruthy();
    expect(screen.getByText("Connection problem")).toBeTruthy();
  });

  it("says the server's clock is wrong, and by how much", async () => {
    routes["GET /status"] = () => [
      200,
      {
        ...status,
        connect: { ...status.connect!, state: "error", lastError: "clock_wrong", lastErrorDetail: "invalid_signature", clockOffsetSeconds: -540 },
      },
    ];
    start();
    await loaded();
    expect(await screen.findByText(/^This server's clock is 9 minutes slow, so Yomi Connect refuses its requests\./)).toBeTruthy();
  });

  it("asks for an address instead of clearing it when Own address is chosen with an empty field", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Enter the HTTPS address, or choose another option.")).toBeTruthy();
    expect(screen.getByLabelText("HTTPS address").getAttribute("aria-invalid")).toBe("true");
    expect(calls).not.toContain("PUT /settings");
  });

  it("refreshes the status after saving the address", async () => {
    start();
    await loaded();
    await waitFor(() => expect(calls).toContain("GET /status"));
    const polls = () => calls.filter((c) => c === "GET /status").length;
    const before = polls();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "https://media.example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByText("Settings saved.");
    await waitFor(() => expect(polls()).toBe(before + 1));
  });

  it("does not show an earlier removal error when the confirmation opens again", async () => {
    settings = { ...baseSettings, hasOwnTmdbKey: true, tmdbKeySource: "own" };
    routes["PUT /settings"] = () => [500, { error: "boom", code: "internal_error" }];
    start();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Remove own key" }));
    let dialog = await screen.findByRole("dialog", { name: "Remove own key?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove own key" }));
    expect(await within(dialog).findByRole("alert")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    fireEvent.click(screen.getByRole("button", { name: "Remove own key" }));
    dialog = await screen.findByRole("dialog", { name: "Remove own key?" });
    expect(within(dialog).queryByRole("alert")).toBeNull();
  });

  it("does not nest field wrappers", async () => {
    start();
    await loaded();
    expect(document.querySelector(".field .field")).toBeNull();
  });
});

describe("Settings custom URL in effect", () => {
  it("shows a custom URL from the environment read-only and never sends the address", async () => {
    settings = { ...baseSettings, addressMode: "custom", customUrlEffective: "https://env.example.org", customUrlSource: "env" };
    routes["GET /status"] = () => [200, { ...status, connect: null }];
    start();
    const name = await loaded();
    expect((screen.getByRole("radio", { name: /Own address/ }) as HTMLInputElement).checked).toBe(true);
    const field = screen.getByLabelText("HTTPS address") as HTMLInputElement;
    expect(field.value).toBe("https://env.example.org");
    expect(field.readOnly).toBe(true);
    expect(screen.getByText("Set in the Docker/Unraid container settings (YOMI_CUSTOM_URL).")).toBeTruthy();
    expect((screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }) as HTMLInputElement).disabled).toBe(true);
    expect((screen.getByRole("radio", { name: /Not set up/ }) as HTMLInputElement).disabled).toBe(true);
    expect(await screen.findByText("Not used (own address)")).toBeTruthy();
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
    fireEvent.input(name, { target: { value: "Attic" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ serverName: "Attic" }));
  });

  it("says a stored address rejected at startup is invalid instead of promising a restart", async () => {
    settings = {
      ...baseSettings,
      addressMode: "custom",
      customUrl: "http://insecure.example.com",
      customUrlEffective: "",
      customUrlSource: "",
      customUrlRejected: true,
    };
    start();
    await loaded();
    const field = screen.getByLabelText("HTTPS address") as HTMLInputElement;
    expect(field.value).toBe("http://insecure.example.com");
    expect(
      screen.getByText("This address was refused at startup because it is invalid, so Yomi isn't using it. Enter a valid https address and save it."),
    ).toBeTruthy();
    expect(field.getAttribute("aria-invalid")).toBe("true");
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });

  it("does not show a missing Yomi Connect registration as a problem while an own address is in effect", async () => {
    settings = {
      ...baseSettings,
      addressMode: "custom",
      customUrl: "https://tv.example.com",
      customUrlEffective: "https://tv.example.com",
      customUrlSource: "setting",
    };
    routes["GET /status"] = () => [
      200,
      { ...status, connect: { ...status.connect!, state: "error", registered: false, hostname: "", lastError: "register_failed", lastErrorDetail: "HTTP 502" } },
    ];
    start();
    await loaded();
    expect(await screen.findByText("Not used (own address)")).toBeTruthy();
    expect(screen.queryByText("Not registered")).toBeNull();
    expect(screen.queryByText("Registering with Yomi Connect failed.")).toBeNull();
    expect(screen.getByText("https://tv.example.com", { selector: "code" })).toBeTruthy();
  });
});

describe("Settings save bar", () => {
  it("appears only when something changed, and Discard puts the saved values back", async () => {
    start();
    const name = await loaded();
    expect(screen.queryByRole("region", { name: "You have unsaved changes" })).toBeNull();
    fireEvent.input(name, { target: { value: "Attic" } });
    const bar = await screen.findByRole("region", { name: "You have unsaved changes" });
    expect(within(bar).getByText("You have unsaved changes")).toBeTruthy();
    expect(within(bar).getByRole("button", { name: "Save" })).toBeTruthy();
    fireEvent.click(within(bar).getByRole("button", { name: "Discard" }));
    expect((screen.getByLabelText("Server name") as HTMLInputElement).value).toBe("Home server");
    // The focus goes back to the changed control, not to the top of the page.
    expect(document.activeElement).toBe(name);
    await waitFor(() => expect(screen.queryByRole("region", { name: "You have unsaved changes" })).toBeNull());
    expect(calls).not.toContain("PUT /settings");
    // Back as it was: leaving doesn't ask.
    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Devices" })).toBeTruthy();
  });

  it("disappears when the change is undone by hand", async () => {
    start();
    const name = await loaded();
    fireEvent.input(name, { target: { value: "Attic" } });
    await screen.findByText("You have unsaved changes");
    fireEvent.input(name, { target: { value: "Home server" } });
    await waitFor(() => expect(screen.queryByText("You have unsaved changes")).toBeNull());
  });

  it("discards an unsaved address too", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "https://yomi.example.org" } });
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect((screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }) as HTMLInputElement).checked).toBe(true);
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });

  it("says it saved and hides Save afterwards", async () => {
    start();
    fireEvent.input(await loaded(), { target: { value: "Attic" } });
    const save = screen.getByRole("button", { name: "Save" });
    save.focus();
    fireEvent.click(save);
    const notice = await screen.findByText("Settings saved.");
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
    // The focus doesn't get lost with the button.
    expect(document.activeElement).toBe(notice);
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });
});

describe("Settings save bar field errors", () => {
  it("focuses the first invalid field and says so in the bar", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    const save = screen.getByRole("button", { name: "Save" });
    save.focus();
    fireEvent.click(save);
    expect(await screen.findByText("Enter the HTTPS address, or choose another option.")).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByLabelText("HTTPS address"));
    const bar = screen.getByRole("region", { name: "You have unsaved changes" });
    expect(within(bar).getByText("Check the highlighted fields.")).toBeTruthy();
  });

  it("focuses a field the server refused", async () => {
    routes["PUT /settings"] = () => [400, { error: "bad name", code: "invalid_server_name" }];
    start();
    const name = await loaded();
    fireEvent.input(name, { target: { value: "x" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(name.getAttribute("aria-invalid")).toBe("true"));
    expect(document.activeElement).toBe(name);
    expect(screen.getByText("Check the highlighted fields.")).toBeTruthy();
  });
});

describe("Settings language of the admin pages", () => {
  it("comes right after the server name in General, without a card of its own", async () => {
    start();
    await loaded();
    const general = screen.getByRole("region", { name: "General" });
    const fields = [...general.querySelectorAll("input, select")];
    expect(fields[0]).toBe(screen.getByLabelText("Server name"));
    expect(fields[1]).toBe(screen.getByLabelText("Language of the admin pages"));
    expect(screen.queryByRole("heading", { name: "Language" })).toBeNull();
  });

  it("switches the language at once, remembers it and sets it on <html>", async () => {
    start();
    await loaded();
    const select = screen.getByLabelText("Language of the admin pages") as HTMLSelectElement;
    expect(select.value).toBe("en");
    expect(screen.getByRole("option", { name: "Nederlands" }).getAttribute("lang")).toBe("nl");
    fireEvent.change(select, { target: { value: "nl" } });
    expect(await screen.findByRole("heading", { level: 1, name: "Instellingen" })).toBeTruthy();
    expect(localStorage.getItem("yomi.lang")).toBe("nl");
    expect(document.documentElement.lang).toBe("nl");
    // Not a setting of the server: no save bar.
    expect(screen.queryByRole("region", { name: "Je hebt niet-opgeslagen wijzigingen" })).toBeNull();
    expect(calls).not.toContain("PUT /settings");
  });
});

describe("Settings video conversion", () => {
  const convert = () => screen.getByLabelText("Convert video") as HTMLSelectElement;
  const choose = (value: string) => fireEvent.change(convert(), { target: { value } });

  it("is a choice in the conversion select, on (automatic) by default, also when the server doesn't say", async () => {
    settings = { ...baseSettings };
    delete settings.transcodeVideo;
    start();
    await loaded();
    expect(screen.queryByRole("switch", { name: "Convert video" })).toBeNull();
    expect([...convert().options].map((o) => o.value)).toEqual(["auto", "cpu", "off"]);
    expect(convert().value).toBe("auto");
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });

  it("choosing Off disables the limit field and saves only transcodeVideo", async () => {
    settings = { ...baseSettings, transcodeVideo: true };
    start();
    await loaded();
    choose("off");
    expect(convert().value).toBe("off");
    expect(screen.getByText(/are only copied/i)).toBeTruthy();
    expect((screen.getByLabelText("Transcodes at the same time (max.)") as HTMLInputElement).disabled).toBe(true);
    const bar = await screen.findByRole("region", { name: "You have unsaved changes" });
    fireEvent.click(within(bar).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ transcodeVideo: false }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(convert().value).toBe("off");
  });

  it("shows Off as saved; choosing CPU only turns conversion back on with that mode", async () => {
    settings = { ...baseSettings, transcodeVideo: false };
    start();
    await loaded();
    expect(convert().value).toBe("off");
    expect((screen.getByLabelText("Transcodes at the same time (max.)") as HTMLInputElement).disabled).toBe(true);
    choose("cpu");
    expect((screen.getByLabelText("Transcodes at the same time (max.)") as HTMLInputElement).disabled).toBe(false);
    const bar = await screen.findByRole("region", { name: "You have unsaved changes" });
    fireEvent.click(within(bar).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ transcodeVideo: true, hardwareMode: "cpu" }));
  });

  it("Discard turns Off back", async () => {
    settings = { ...baseSettings, transcodeVideo: false };
    start();
    await loaded();
    choose("auto");
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(convert().value).toBe("off");
  });

  it("speaks Dutch", async () => {
    setLang("nl");
    start();
    await screen.findByLabelText("Servernaam");
    const select = screen.getByLabelText("Omzetten") as HTMLSelectElement;
    expect([...select.options].map((o) => o.textContent)).toContain("Uit");
  });
});

describe("Settings metadata language", () => {
  const select = async () => (await screen.findByLabelText("Language of titles and descriptions")) as HTMLSelectElement;

  it("shows the metadata language with a hint", async () => {
    settings = { ...baseSettings, metadataLanguage: "de-DE" };
    start();
    await loaded();
    expect((await select()).value).toBe("de-DE");
    expect(screen.getByRole("option", { name: "German (Germany)" })).toBeTruthy();
    expect(screen.getByRole("option", { name: "English (United States)" })).toBeTruthy();
    expect(screen.getByRole("option", { name: "Portuguese (Brazil)" })).toBeTruthy();
    expect(
      screen.getByText("English is used for anything that is missing in this language. Changing it fetches all titles and descriptions again in the background."),
    ).toBeTruthy();
  });

  it("sends only the chosen metadata language", async () => {
    start();
    await loaded();
    fireEvent.change(await select(), { target: { value: "fr-FR" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ metadataLanguage: "fr-FR" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Save" })).toBeNull());
    expect((await select()).value).toBe("fr-FR");
  });

  it("keeps a stored language that is not in the list", async () => {
    settings = { ...baseSettings, metadataLanguage: "is-IS" };
    start();
    await loaded();
    expect((await select()).value).toBe("is-IS");
  });

  it("shows a refused language at the field", async () => {
    routes["PUT /settings"] = () => [400, { error: "bad", code: "invalid_metadata_language" }];
    start();
    await loaded();
    const s = await select();
    fireEvent.change(s, { target: { value: "fr-FR" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(s.getAttribute("aria-invalid")).toBe("true"));
    expect(screen.getByText("Choose a language from the list.")).toBeTruthy();
  });

  it("speaks Dutch", async () => {
    setLang("nl");
    settings = { ...baseSettings, metadataLanguage: "de-DE" };
    start();
    const s = (await screen.findByLabelText("Taal van titels en beschrijvingen")) as HTMLSelectElement;
    expect(s.value).toBe("de-DE");
    expect(screen.getByRole("option", { name: "Duits (Duitsland)" })).toBeTruthy();
    expect(
      screen.getByText("Wat in deze taal ontbreekt, komt in het Engels. Na een wijziging worden alle titels en beschrijvingen op de achtergrond opnieuw opgehaald."),
    ).toBeTruthy();
  });
});

describe("Settings rating country", () => {
  it("offers the rating systems and sends the chosen country", async () => {
    start();
    await loaded();
    const select = (await screen.findByLabelText("Age ratings")) as HTMLSelectElement;
    await screen.findByRole("option", { name: "United States (MPA)" });
    expect(select.value).toBe("NL");
    expect(screen.getByRole("option", { name: "Netherlands (Kijkwijzer)" })).toBeTruthy();
    fireEvent.change(select, { target: { value: "US" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ ratingCountry: "US" }));
  });

  it("shares the rating systems another page is loading instead of asking again", async () => {
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    routes["GET /rating-systems"] = async () => {
      await gate;
      return [200, ratingSystems] as Reply;
    };
    window.history.replaceState(null, "", "/admin/profiles");
    render(() => <App />);
    await waitFor(() => expect(calls).toContain("GET /rating-systems"));
    fireEvent.click(await screen.findByRole("link", { name: "Settings" }));
    await loaded();
    release();
    expect(await screen.findByRole("option", { name: "United States (MPA)" })).toBeTruthy();
    expect(calls.filter((c) => c === "GET /rating-systems")).toHaveLength(1);
  });

  it("still shows the current country when the rating systems can't be loaded", async () => {
    routes["GET /rating-systems"] = () => [500, { error: "boom", code: "internal_error" }];
    start();
    await loaded();
    const select = (await screen.findByLabelText("Age ratings")) as HTMLSelectElement;
    expect(select.value).toBe("NL");
    expect(screen.getByRole("option", { name: "Netherlands" })).toBeTruthy();
    expect(screen.getByText("The list of countries couldn't be loaded.")).toBeTruthy();
    routes["GET /rating-systems"] = () => [200, ratingSystems];
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("option", { name: "United States (MPA)" })).toBeTruthy();
    expect(screen.queryByText("The list of countries couldn't be loaded.")).toBeNull();
  });
});

describe("Settings without a TMDB key", () => {
  it("does not claim a built-in key works when there is none", async () => {
    settings = { ...baseSettings, tmdbKeySource: "" };
    start();
    await loaded();
    expect(screen.queryByText("Works right away, nothing to set up.")).toBeNull();
    expect(screen.queryByRole("radio", { name: /Use the built-in key/ })).toBeNull();
    expect((screen.getByRole("radio", { name: /No key/ }) as HTMLInputElement).checked).toBe(true);
    expect(screen.getByText("No TMDB key available: covers and descriptions are missing. Enter your own key.")).toBeTruthy();
  });

  it("asks for the key when Own key is chosen with an empty field", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own key/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Enter your TMDB key.")).toBeTruthy();
    expect(screen.getByLabelText("TMDB API key").getAttribute("aria-invalid")).toBe("true");
    expect(calls).not.toContain("PUT /settings");
  });
});

describe("Settings unsaved changes", () => {
  it("asks before leaving with unsaved changes and stays on Keep editing", async () => {
    start();
    const name = await loaded();
    fireEvent.input(name, { target: { value: "Attic" } });
    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    const ask = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(ask).getByRole("button", { name: "Keep editing" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(window.location.pathname).toBe("/admin/settings");
    expect((screen.getByLabelText("Server name") as HTMLInputElement).value).toBe("Attic");

    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    const again = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(again).getByRole("button", { name: "Discard" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Devices" })).toBeTruthy();
    expect(window.location.pathname).toBe("/admin/devices");
  });

  it("asks for an unsaved address too", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "https://yomi.example.org" } });
    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    expect(await screen.findByRole("dialog", { name: "Discard changes?" })).toBeTruthy();
  });

  it("leaves without asking when nothing changed", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Devices" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("leaves without asking after saving", async () => {
    start();
    fireEvent.input(await loaded(), { target: { value: "Attic" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Devices" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("settings toggles update check", async () => {
    settings = { ...baseSettings, updateCheck: true };
    start();
    await loaded();
    const sw = screen.getByRole("switch", { name: "Check for updates" });
    expect(sw.getAttribute("aria-checked")).toBe("true");
    expect(screen.getByText("Once a day Yomi asks yomi.watch for the newest version. Nothing about you or your library is sent.")).toBeTruthy();
    fireEvent.click(sw);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ updateCheck: false }));
  });

  it("announce on the local network: shown on, sends false when turned off", async () => {
    settings = { ...baseSettings, announceLan: undefined };
    start();
    await loaded();
    const sw = screen.getByRole("switch", { name: "Announce on the local network" });
    expect(sw.getAttribute("aria-checked")).toBe("true");
    expect(screen.getByText("Lets the Yomi app on a phone find this server on your home network.")).toBeTruthy();
    fireEvent.click(sw);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ announceLan: false }));
  });

  it("hides the announce switch on a VPS", async () => {
    routes["GET /internet"] = () => [200, { vps: true, available: true, reason: "", enabled: true, adminEnabled: true }];
    start();
    await loaded();
    await waitFor(() => expect(screen.queryByRole("radio", { name: /Not set up/ })).toBeNull());
    expect(screen.queryByRole("switch", { name: "Announce on the local network" })).toBeNull();
  });

  it("treats a missing updateCheck as on", async () => {
    start();
    await loaded();
    expect(screen.getByRole("switch", { name: "Check for updates" }).getAttribute("aria-checked")).toBe("true");
  });
});

describe("Settings: subtitles", () => {
  const subs = { openSubtitlesKeySet: false, openSubtitlesUser: "", openSubtitlesPasswordSet: false, subtitleLanguages: [] as string[], subtitleTimes: ["03:00", "15:00"] };

  function withSubs(extra: Partial<Settings> = {}) {
    settings = { ...baseSettings, ...subs, ...extra };
    routes["PUT /settings"] = (b) => {
      const { openSubtitlesKey, openSubtitlesPassword, ...rest } = b as Record<string, unknown>;
      settings = { ...settings, ...(rest as Partial<Settings>) };
      if (typeof openSubtitlesKey === "string") settings.openSubtitlesKeySet = openSubtitlesKey !== "";
      if (typeof openSubtitlesPassword === "string") settings.openSubtitlesPasswordSet = openSubtitlesPassword !== "";
      return [200, settings];
    };
  }

  it("shows secrets as set or not set, never their value", async () => {
    withSubs({ openSubtitlesKeySet: true, openSubtitlesUser: "me", openSubtitlesPasswordSet: true, subtitleLanguages: ["nl"] });
    start();
    await loaded();
    const key = screen.getByLabelText("OpenSubtitles API key") as HTMLInputElement;
    expect(key.value).toBe("");
    expect(key.type).toBe("password");
    expect(screen.getAllByText("A key is saved. Leave empty to keep it.").length).toBeGreaterThan(0);
    expect((screen.getByLabelText("Username") as HTMLInputElement).value).toBe("me");
    expect(screen.getByText("Dutch")).toBeTruthy();
    expect(screen.getByText("03:00")).toBeTruthy();
    expect(screen.getByText("15:00")).toBeTruthy();
  });

  it("saves only the changed subtitle fields", async () => {
    withSubs();
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("OpenSubtitles API key"), { target: { value: " k3y " } });
    fireEvent.input(screen.getByLabelText("Username"), { target: { value: "me" } });
    fireEvent.input(screen.getByLabelText("Password"), { target: { value: "pw" } });
    fireEvent.change(screen.getByLabelText("Add a language"), { target: { value: "en" } });
    fireEvent.input(screen.getByLabelText("Add a time"), { target: { value: "22:30" } });
    fireEvent.click(screen.getByRole("button", { name: "Add time" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove 03:00" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(bodies["PUT /settings"]).toEqual({
        openSubtitlesKey: "k3y",
        openSubtitlesUser: "me",
        openSubtitlesPassword: "pw",
        subtitleLanguages: ["en"],
        subtitleTimes: ["15:00", "22:30"],
      }),
    );
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect((screen.getByLabelText("OpenSubtitles API key") as HTMLInputElement).value).toBe("");
  });

  it("removes a language", async () => {
    withSubs({ subtitleLanguages: ["nl", "en"] });
    start();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Remove Dutch" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ subtitleLanguages: ["en"] }));
  });

  it("shows the server's error at the key", async () => {
    withSubs();
    routes["PUT /settings"] = () => [400, { error: "bad", code: "invalid_opensubtitles_credentials" }];
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("OpenSubtitles API key"), { target: { value: "a b" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/key, user name or password isn't valid/)).toBeTruthy();
  });

  it("tests the login and shows the quota", async () => {
    withSubs({ openSubtitlesKeySet: true });
    routes["POST /subtitles/test"] = () => [200, { remaining: 17 }];
    routes["GET /subtitles/status"] = () => [200, { enabled: true, downloadedToday: 3, remaining: 17, nextRun: 0, running: false }];
    start();
    await loaded();
    expect(await screen.findByText("Downloaded today: 3 / 20")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Test" }));
    expect(await screen.findByText("Logged in. Downloads left today: 17.")).toBeTruthy();
  });

  it("shows a failed test", async () => {
    withSubs({ openSubtitlesKeySet: true });
    routes["POST /subtitles/test"] = () => [502, { error: "login refused", code: "subtitles_failed" }];
    start();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Test" }));
    expect(await screen.findByText(/OpenSubtitles refused the login/)).toBeTruthy();
  });

  it("clears the user name and removes the password", async () => {
    withSubs({ openSubtitlesUser: "me", openSubtitlesPasswordSet: true });
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("Username"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ openSubtitlesUser: "" }));
    fireEvent.click(await screen.findByRole("button", { name: "Remove password" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ openSubtitlesPassword: "" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Remove password" })).toBeNull());
  });

  it("adds a time with Enter, without saving the form", async () => {
    withSubs();
    start();
    await loaded();
    const input = screen.getByLabelText("Add a time");
    fireEvent.input(input, { target: { value: "22:30" } });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(screen.getByText("22:30")).toBeTruthy();
    expect(calls).not.toContain("PUT /settings");
    expect(screen.getByRole("group", { name: "Search at" })).toBeTruthy();
    expect(screen.getByRole("group", { name: "Languages" })).toBeTruthy();
  });

  it("loads the status once a key is saved", async () => {
    withSubs();
    routes["GET /subtitles/status"] = () => [200, { enabled: true, downloadedToday: 1, remaining: 4, nextRun: 0, running: false }];
    start();
    await loaded();
    expect(calls).not.toContain("GET /subtitles/status");
    fireEvent.input(screen.getByLabelText("OpenSubtitles API key"), { target: { value: "k" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Downloaded today: 1 / 5")).toBeTruthy();
  });

  it("does not ask for the status without a key", async () => {
    withSubs();
    start();
    await loaded();
    expect(calls).not.toContain("GET /subtitles/status");
    expect((screen.getByRole("button", { name: "Test" }) as HTMLButtonElement).disabled).toBe(true);
  });
});
