import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { Internet, Settings, Status } from "../api/types";
import { forgetServerInfo } from "../auth";
import { setLang } from "../i18n";

type Reply = [number, unknown?];

let routes: Record<string, (body: unknown) => Reply>;
let bodies: Record<string, unknown>;
let internet: Internet;

const baseInternet: Internet = {
  available: true,
  reason: "",
  enabled: false,
  port: 0,
  suggestedPort: 8098,
  internalPort: 8098,
  lanIp: "192.168.1.10",
  publicIp: "203.0.113.7",
  hostname: "abc.yomi.direct",
  webUrl: "https://abc.yomi.direct:8098",
  active: false,
  lastError: "",
  publicCheck: "",
  openInvitations: 0,
  openPasswordLinks: 0,
  adminAvailable: false,
  adminEnabled: false,
  adminChangeable: true,
  vps: false,
};

const settings: Settings = {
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
    address: "192.168.1.10:8098",
    hostname: "abc.yomi.direct",
    certificateExpiresAt: "2027-02-21T10:00:00Z",
    lastError: "",
    lastErrorDetail: null,
  },
  scans: [],
  enrichment: { running: false, done: 0, total: 0 },
};

beforeEach(() => {
  bodies = {};
  internet = { ...baseInternet };
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }],
    "GET /settings": () => [200, settings],
    "GET /status": () => [200, status],
    "GET /rating-systems": () => [200, []],
    "GET /internet": () => [200, internet],
    "PUT /internet/admin": (b) => {
      internet = { ...internet, adminEnabled: (b as { enabled: boolean }).enabled };
      return [200, internet];
    },
    "PUT /internet": (b) => {
      const body = b as { enabled: boolean; port?: number };
      internet = { ...internet, enabled: body.enabled, port: body.enabled ? body.port! : 0 };
      return [200, internet];
    },
  };
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const key = `${init.method ?? "GET"} ${url.replace("/admin/api/v1", "")}`;
    if (typeof init.body === "string") bodies[key] = JSON.parse(init.body);
    const [code, data] = routes[key]?.(bodies[key]) ?? [404, { error: "not found", code: "not_found" }];
    return new Response(JSON.stringify(data), { status: code, headers: { "Content-Type": "application/json" } });
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  forgetServerInfo();
  setLang("en");
  localStorage.clear();
});

async function start() {
  window.history.replaceState(null, "", "/admin/settings/network");
  render(() => <App />);
  return screen.findByRole("heading", { name: "Reachable via the internet" });
}

const turnOn = () => screen.getByRole("switch", { name: /Reachable via the internet/ });

const adminSwitch = () => screen.getByRole("switch", { name: /Admin screen from outside/ });

describe("InternetSection", () => {
  it("keeps the admin switch off while internet access is off, with its warning", async () => {
    await start();
    await screen.findByText(/Lets anyone who knows the address/);
    expect((adminSwitch() as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText("Turn on internet access first to use this.")).toBeTruthy();
  });

  it("turns the admin switch on", async () => {
    internet = { ...internet, enabled: true, port: 8098, adminAvailable: true };
    await start();
    await screen.findByText(/Lets anyone who knows the address/);
    fireEvent.click(adminSwitch());
    await waitFor(() => expect(bodies["PUT /internet/admin"]).toEqual({ enabled: true }));
    await waitFor(() => expect(adminSwitch().getAttribute("aria-checked")).toBe("true"));
  });

  it("disables the admin switch when viewed from outside", async () => {
    internet = { ...internet, enabled: true, port: 8098, adminAvailable: true, adminEnabled: true, adminChangeable: false };
    await start();
    await screen.findByText(/Lets anyone who knows the address/);
    expect((adminSwitch() as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText("Only from the home network.")).toBeTruthy();
  });

  it("shows the admin switch with an own address too", async () => {
    internet = { ...internet, available: false, reason: "custom", adminAvailable: true };
    await start();
    expect(await screen.findByText(/You use your own address/)).toBeTruthy();
    expect((adminSwitch() as HTMLButtonElement).disabled).toBe(false);
  });

  it("shows the forwarding rule with the LAN IP and the internal port", async () => {
    await start();
    expect(await screen.findByText(/8098 \(TCP\)/)).toBeTruthy();
    expect(screen.getByText(/192\.168\.1\.10:8098/)).toBeTruthy();
    expect((screen.getByLabelText("External port") as HTMLInputElement).value).toBe("8098");
  });

  it("checks reachability and shows plain results", async () => {
    routes["POST /internet/check"] = () => [200, { publicIp: "", outside: "timeout", loopback: "skipped" }];
    await start();
    fireEvent.click(await screen.findByRole("button", { name: "Check" }));
    expect(await screen.findByText(/No answer on port 8098/)).toBeTruthy();
    expect(bodies["POST /internet/check"]).toEqual({ port: 8098 });
    expect(screen.queryByText(/NAT loopback/)).toBeNull();
  });

  it("warns before turning on when NAT loopback failed", async () => {
    routes["POST /internet/check"] = () => [200, { publicIp: "203.0.113.7", outside: "ok", loopback: "failed" }];
    await start();
    fireEvent.click(await screen.findByRole("button", { name: "Check" }));
    expect(await screen.findByText("Reachable from outside on 203.0.113.7:8098.")).toBeTruthy();
    fireEvent.click(turnOn());
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/web version then may not work through abc\.yomi\.direct/)).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Turn on" }));
    await waitFor(() => expect(bodies["PUT /internet"]).toEqual({ enabled: true, port: 8098 }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("warns without a check too, but does not block", async () => {
    await start();
    await screen.findByRole("button", { name: "Check" });
    fireEvent.click(turnOn());
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/may not work through/)).toBeTruthy();
    expect(within(dialog).getByRole("button", { name: "Turn on" })).toBeTruthy();
  });

  it("lists open links to share again when the port changes the address", async () => {
    internet = { ...baseInternet, openInvitations: 2, openPasswordLinks: 1 };
    await start();
    fireEvent.input(await screen.findByLabelText("External port"), { target: { value: "443" } });
    fireEvent.click(turnOn());
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/Share 2 open invitations again/)).toBeTruthy();
    expect(within(dialog).getByText(/Share 1 password link again/)).toBeTruthy();
    expect(within(dialog).getByText(/Home-screen icons/)).toBeTruthy();
    expect(within(dialog).getByText(/https:\/\/abc\.yomi\.direct\./)).toBeTruthy();
  });

  it("does not list links when the address stays the same", async () => {
    internet = { ...baseInternet, openInvitations: 2 };
    await start();
    await screen.findByRole("button", { name: "Check" });
    fireEvent.click(turnOn());
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).queryByText(/open invitations/)).toBeNull();
  });

  it("explains that the own address needs nothing extra", async () => {
    internet = { ...baseInternet, available: false, reason: "custom" };
    await start();
    expect(await screen.findByText("You use your own address; nothing extra is needed for that.")).toBeTruthy();
    expect(screen.queryByRole("switch", { name: /Reachable via the internet/ })).toBeNull();
  });

  it("turns internet access off after confirmation", async () => {
    internet = { ...baseInternet, enabled: true, port: 8098 };
    await start();
    const sw = await screen.findByRole("switch", { name: /Reachable via the internet/ });
    expect(sw.getAttribute("aria-checked")).toBe("true");
    fireEvent.click(sw);
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/Friends outside your home can no longer watch\. Also remove the port forwarding rule for port 8098 from your router/)).toBeTruthy();
    expect(bodies["PUT /internet"]).toBeUndefined();
    fireEvent.click(within(dialog).getByRole("button", { name: "Turn off" }));
    await waitFor(() => expect(bodies["PUT /internet"]).toEqual({ enabled: false }));
  });

  it("shows that Connect confirmed it, with the address and public IP", async () => {
    internet = { ...baseInternet, enabled: true, port: 9443, active: true, webUrl: "https://abc.yomi.direct:9443" };
    await start();
    expect(await screen.findByText("Reachable at https://abc.yomi.direct:9443 (203.0.113.7).")).toBeTruthy();
  });

  it("shows Connect's refusal in plain words", async () => {
    internet = { ...baseInternet, enabled: true, port: 8098, active: false, publicIp: "", lastError: "no_public_ip" };
    await start();
    expect(await screen.findByText("On, but Yomi Connect says: no public IPv4 address of your own (CGNAT or DS-Lite).")).toBeTruthy();
  });

  it("shows a failed update while the confirmed address stays", async () => {
    internet = { ...baseInternet, enabled: true, port: 8098, active: true, lastError: "rate_limited" };
    await start();
    expect(
      await screen.findByText(
        "Reachable at https://abc.yomi.direct:8098 (203.0.113.7), but the last update failed. Yomi Connect says: too many updates; it tries again later.",
      ),
    ).toBeTruthy();
  });

  it("says when Connect has not confirmed it yet or was not reached", async () => {
    internet = { ...baseInternet, enabled: true, port: 8098, publicIp: "" };
    await start();
    expect(await screen.findByText("On, waiting for Yomi Connect to confirm it.")).toBeTruthy();
    cleanup();
    internet = { ...baseInternet, enabled: true, port: 8098, publicIp: "", lastError: "address_failed" };
    await start();
    expect(await screen.findByText("On, but Yomi Connect couldn't be reached yet. It tries again by itself.")).toBeTruthy();
    cleanup();
    internet = { ...baseInternet, enabled: true, port: 8098, active: true, lastError: "address_failed" };
    await start();
    expect(
      await screen.findByText(
        "Reachable at https://abc.yomi.direct:8098 (203.0.113.7), but Yomi Connect couldn't be reached for the last update. It tries again by itself.",
      ),
    ).toBeTruthy();
  });

  it("says why Connect has not published the public address yet", async () => {
    internet = { ...baseInternet, enabled: true, port: 9443, publicIp: "", publicCheck: "no_proof" };
    await start();
    expect(
      await screen.findByText(
        "On, but not reachable from the internet yet: Yomi Connect couldn't confirm that this server answers on port 9443 of your public address (the device that answers is not this server; check which device the router forwards the port to). Until then the address only works at home. It checks again by itself.",
      ),
    ).toBeTruthy();
    cleanup();
    internet = { ...baseInternet, enabled: true, port: 9443, publicIp: "", publicCheck: "something_new" };
    await start();
    expect(await screen.findByText(/^On, but not reachable from the internet yet: .*\(something went wrong \(something_new\)\)\./)).toBeTruthy();
  });

  it("says so in Dutch when the check failed", async () => {
    setLang("nl");
    internet = { ...baseInternet, enabled: true, port: 8098, publicIp: "", publicCheck: "refused" };
    window.history.replaceState(null, "", "/admin/settings/network");
    render(() => <App />);
    expect(
      await screen.findByText(
        "Aan, maar nog niet bereikbaar via internet: Yomi Connect kon niet bevestigen dat deze server antwoordt op poort 8098 van je publieke adres (de poort is dicht; controleer het doorsturen van de poort in je router). Tot dan werkt het adres alleen thuis. Het wordt vanzelf opnieuw gecontroleerd.",
      ),
    ).toBeTruthy();
  });

  it("names the abuse contact when Connect blocked the server", async () => {
    internet = { ...baseInternet, enabled: true, port: 8098, publicIp: "", lastError: "server_blocked" };
    await start();
    expect(
      await screen.findByText("On, but Yomi Connect says: this server has been blocked by Yomi Connect; contact abuse@yomi.watch."),
    ).toBeTruthy();
  });

  it("never shows a raw key for an unknown code", async () => {
    internet = { ...baseInternet, enabled: true, port: 8098, publicIp: "", lastError: "something_new" };
    await start();
    expect(await screen.findByText("On, but Yomi Connect says: something went wrong (something_new).")).toBeTruthy();
  });

  it("shows nothing about Connect while off", async () => {
    internet = { ...baseInternet, lastError: "no_public_ip" };
    await start();
    await screen.findByRole("button", { name: "Check" });
    expect(screen.queryByText(/Yomi Connect says/)).toBeNull();
  });

  it("shows the state in Dutch", async () => {
    setLang("nl");
    internet = { ...baseInternet, enabled: true, port: 8098, active: false, publicIp: "", lastError: "no_public_ip" };
    window.history.replaceState(null, "", "/admin/settings/network");
    render(() => <App />);
    expect(await screen.findByText("Aan, maar Yomi Connect zegt: geen eigen publiek IPv4-adres (CGNAT of DS-Lite).")).toBeTruthy();
  });

  it("shows internet_unavailable via its code", async () => {
    routes["PUT /internet"] = () => [409, { error: "x", code: "internet_unavailable", reason: "connect_unsupported" }];
    await start();
    await screen.findByRole("button", { name: "Check" });
    fireEvent.click(turnOn());
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Turn on" }));
    expect(await within(dialog).findByText("Internet access isn’t possible with this address setting.")).toBeTruthy();
  });

  it("shows rate_limited from the check via its code", async () => {
    routes["POST /internet/check"] = () => [429, { error: "x", code: "rate_limited" }];
    await start();
    fireEvent.click(await screen.findByRole("button", { name: "Check" }));
    expect(await screen.findByText("Too many attempts. Wait a while and try again.")).toBeTruthy();
  });

  it("speaks Dutch", async () => {
    setLang("nl");
    window.history.replaceState(null, "", "/admin/settings/network");
    render(() => <App />);
    expect(await screen.findByRole("heading", { name: "Bereikbaar via internet" })).toBeTruthy();
    expect(await screen.findByText(/Stuur in je router externe poort 8098 \(TCP\) door naar 192\.168\.1\.10:8098/)).toBeTruthy();
  });

  it("shows only the VPS text in VPS mode, without switches", async () => {
    internet = { ...internet, vps: true, enabled: true, port: 443, adminAvailable: true, adminEnabled: true, adminChangeable: false };
    await start();
    expect(await screen.findByText(/This server runs on a VPS: it is always reachable over the internet, and the admin screen is available from outside\. Both are fixed\./)).toBeTruthy();
    const section = screen.getByRole("heading", { name: "Reachable via the internet" }).closest("section")!;
    expect(within(section).queryByRole("switch")).toBeNull();
    expect(screen.queryByText("Admin screen from outside")).toBeNull();
    expect(screen.queryByText("Only from the home network.")).toBeNull();
  });
});
