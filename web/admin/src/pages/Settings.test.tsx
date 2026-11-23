import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { HardwareResult, Settings, Status } from "../api/types";
import { setLang } from "../i18n";
import { forgetServerInfo } from "../auth";

type Reply = [number, unknown?];

let routes: Record<string, (body: unknown) => Reply | Promise<Reply>>;
let calls: string[];
let bodies: Record<string, unknown>;
let settings: Settings;
let signals: Record<string, AbortSignal | undefined>;

const baseSettings: Settings = {
  serverName: "Thuisserver",
  language: "nl-NL",
  hasOwnTmdbKey: false,
  tmdbKeySource: "builtin",
  customUrl: "",
  customUrlEffective: "",
  customUrlSource: "",
  hardwareMode: "auto",
  maxTranscodes: 2,
  maxTranscodesSource: "default",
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
    registered: true,
    address: "192.168.1.20:8443",
    hostname: "abc.s.yomi.watch",
    certificateExpiresAt: "2027-02-21T10:00:00Z",
    lastError: "",
    lastErrorDetail: null,
  },
  scans: [],
  enrichment: { running: false, done: 0, total: 0 },
};

/** What the server does with a PUT /settings body (roughly). */
function applyChanges(b: Record<string, unknown>): Settings {
  const { tmdbKey, maxTranscodes, ...rest } = b;
  settings = { ...settings, ...(rest as Partial<Settings>) };
  if (typeof tmdbKey === "string") {
    settings.hasOwnTmdbKey = tmdbKey !== "";
    settings.tmdbKeySource = tmdbKey !== "" ? "own" : "builtin";
  }
  if (maxTranscodes === null) settings = { ...settings, maxTranscodes: 2, maxTranscodesSource: "default" };
  else if (typeof maxTranscodes === "number") settings = { ...settings, maxTranscodes, maxTranscodesSource: "setting" };
  return settings;
}

beforeEach(() => {
  calls = [];
  bodies = {};
  signals = {};
  settings = { ...baseSettings };
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, admin: { id: 1, username: "jesse", mustChangePassword: false, createdAt: "2026-01-02T10:00:00Z", lastLoginAt: null }, mustChangePassword: false }],
    "GET /settings": () => [200, settings],
    "GET /status": () => [200, status],
    "PUT /settings": (b) => [200, applyChanges(b as Record<string, unknown>)],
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
    expect((await loaded()).value).toBe("Thuisserver");
    expect((screen.getByLabelText("Language of titles and descriptions") as HTMLSelectElement).value).toBe("nl-NL");
    expect((screen.getByLabelText("Transcodes at the same time (max.)") as HTMLInputElement).value).toBe("2");
    expect((screen.getByLabelText("Temporary folder") as HTMLInputElement).value).toBe("/transcode");
    expect((screen.getByLabelText("Temporary folder") as HTMLInputElement).readOnly).toBe(true);
    expect((screen.getByRole("radio", { name: /Use the built-in key/ }) as HTMLInputElement).checked).toBe(true);
    expect((screen.getByRole("radio", { name: /Automatic \(recommended\)/ }) as HTMLInputElement).checked).toBe(true);
    expect(await screen.findByText("abc.s.yomi.watch")).toBeTruthy();
    expect(screen.getByText("Connected")).toBeTruthy();
  });

  it("sends only maxTranscodes when only that changed", async () => {
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("Transcodes at the same time (max.)"), { target: { value: "3" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ maxTranscodes: 3 }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
  });

  it("shows the Docker setting and sends null for Use Docker setting", async () => {
    settings = { ...baseSettings, maxTranscodes: 4, maxTranscodesSource: "setting" };
    start();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Use Docker setting" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /settings"]).toEqual({ maxTranscodes: null }));
  });

  it("says when the limit comes from the Docker setting", async () => {
    settings = { ...baseSettings, maxTranscodes: 3, maxTranscodesSource: "env" };
    start();
    await loaded();
    expect(screen.getByText("From the Docker setting")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Use Docker setting" })).toBeNull();
  });

  it("shows busy during the hardware test and then the new kind", async () => {
    let finish!: (r: Reply) => void;
    routes["POST /hardware/test"] = () => new Promise<Reply>((resolve) => (finish = resolve));
    start();
    await loaded();
    await screen.findByRole("option", { name: "Automatic · found: CPU" });
    const button = screen.getByRole("button", { name: "Test hardware again" });
    fireEvent.click(button);
    await waitFor(() => expect(button.getAttribute("aria-busy")).toBe("true"));
    expect(screen.getByText("Testing… this can take up to 2 minutes.")).toBeTruthy();
    const result: HardwareResult = { kind: "qsv", device: "/dev/dri/renderD128", h264: true, hevc: true, tonemap: true, speed4K: 3 };
    finish([200, result]);
    expect(await screen.findByRole("option", { name: "Automatic · found: Intel Quick Sync" })).toBeTruthy();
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
    fireEvent.click(screen.getByRole("link", { name: "Administrators" }));
    await screen.findByRole("heading", { name: "Administrators" });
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
    fireEvent.click(screen.getByRole("radio", { name: /Use your own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "http://media.example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Save address" }));
    expect(await screen.findByText("This address isn't valid.")).toBeTruthy();
    expect(screen.getByText("custom URL is invalid: must use https")).toBeTruthy();
    expect(bodies["PUT /settings"]).toEqual({ customUrl: "http://media.example.com" });
  });

  it("says a saved custom URL takes effect after a restart", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Use your own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "https://media.example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Save address" }));
    expect(await screen.findByText("Takes effect after a restart of the server.")).toBeTruthy();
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
      { ...status, connect: { ...status.connect!, registered: false, lastError: "register_failed", lastErrorDetail: "HTTP 502" } },
    ];
    start();
    await loaded();
    expect(await screen.findByText("Registering with Yomi Connect failed.")).toBeTruthy();
    expect(screen.getByText("HTTP 502")).toBeTruthy();
  });

  it("asks for an address instead of clearing it when Own address is chosen with an empty field", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Use your own address/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save address" }));
    expect(await screen.findByText("Enter the HTTPS address, or choose Automatic.")).toBeTruthy();
    expect(screen.getByLabelText("HTTPS address").getAttribute("aria-invalid")).toBe("true");
    expect(calls).not.toContain("PUT /settings");
  });

  it("refreshes the status after saving the address", async () => {
    start();
    await loaded();
    await waitFor(() => expect(calls).toContain("GET /status"));
    const polls = () => calls.filter((c) => c === "GET /status").length;
    const before = polls();
    fireEvent.click(screen.getByRole("radio", { name: /Use your own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "https://media.example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Save address" }));
    await screen.findByText("Takes effect after a restart of the server.");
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
  it("shows a custom URL from the environment read-only and disables saving the address", async () => {
    settings = { ...baseSettings, customUrlEffective: "https://env.example.org", customUrlSource: "env" };
    routes["GET /status"] = () => [200, { ...status, connect: null }];
    start();
    await loaded();
    expect((screen.getByRole("radio", { name: /Use your own address/ }) as HTMLInputElement).checked).toBe(true);
    const field = screen.getByLabelText("HTTPS address") as HTMLInputElement;
    expect(field.value).toBe("https://env.example.org");
    expect(field.readOnly).toBe(true);
    expect(screen.getByText("Set in the Docker/Unraid container settings (YOMI_CUSTOM_URL).")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Save address" }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("radio", { name: /Automatic \(recommended\)/ }) as HTMLInputElement).disabled).toBe(true);
    expect(await screen.findByText("Not used (own address)")).toBeTruthy();
    expect(screen.queryByText("Takes effect after a restart of the server.")).toBeNull();
  });

  it("says a stored address that differs from the one in use takes effect after a restart", async () => {
    settings = {
      ...baseSettings,
      customUrl: "https://new.example.com",
      customUrlEffective: "https://old.example.com",
      customUrlSource: "setting",
    };
    start();
    await loaded();
    expect((screen.getByLabelText("HTTPS address") as HTMLInputElement).value).toBe("https://new.example.com");
    expect(screen.getByText("Takes effect after a restart of the server.")).toBeTruthy();
  });

  it("says a stored address rejected at startup is invalid instead of promising a restart", async () => {
    settings = {
      ...baseSettings,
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
    expect(screen.queryByText("Takes effect after a restart of the server.")).toBeNull();
  });

  it("does not show a missing Yomi Connect registration as a problem while an own address is in effect", async () => {
    settings = {
      ...baseSettings,
      customUrl: "https://tv.example.com",
      customUrlEffective: "https://tv.example.com",
      customUrlSource: "setting",
    };
    routes["GET /status"] = () => [
      200,
      { ...status, connect: { ...status.connect!, registered: false, hostname: "", lastError: "register_failed", lastErrorDetail: "HTTP 502" } },
    ];
    start();
    await loaded();
    expect(await screen.findByText("Not used (own address)")).toBeTruthy();
    expect(screen.queryByText("Not registered")).toBeNull();
    expect(screen.queryByText("Registering with Yomi Connect failed.")).toBeNull();
    expect(screen.getByText("https://tv.example.com", { selector: "code" })).toBeTruthy();
    expect(screen.queryByText("Takes effect after a restart of the server.")).toBeNull();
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
    fireEvent.input(name, { target: { value: "Zolder" } });
    fireEvent.click(screen.getByRole("link", { name: "Administrators" }));
    const ask = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(ask).getByRole("button", { name: "Keep editing" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(window.location.pathname).toBe("/admin/settings");
    expect((screen.getByLabelText("Server name") as HTMLInputElement).value).toBe("Zolder");

    fireEvent.click(screen.getByRole("link", { name: "Administrators" }));
    const again = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(again).getByRole("button", { name: "Discard" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Administrators" })).toBeTruthy();
    expect(window.location.pathname).toBe("/admin/administrators");
  });

  it("asks for an unsaved address too", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Use your own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "https://yomi.example.org" } });
    fireEvent.click(screen.getByRole("link", { name: "Administrators" }));
    expect(await screen.findByRole("dialog", { name: "Discard changes?" })).toBeTruthy();
  });

  it("leaves without asking when nothing changed", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("link", { name: "Administrators" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Administrators" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("leaves without asking after saving", async () => {
    start();
    fireEvent.input(await loaded(), { target: { value: "Zolder" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    fireEvent.click(screen.getByRole("link", { name: "Administrators" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Administrators" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});
