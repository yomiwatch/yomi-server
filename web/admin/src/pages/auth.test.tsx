import { cleanup, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import { forgetServerInfo } from "../auth";
import { resetPageFocus } from "../components/page";
import { setLang } from "../i18n";
import { refreshStatus } from "../status";
import type { SessionState, SessionUser } from "../api/types";
import { nav } from "../webApp";

type Reply = [number, unknown?];
type Call = { method: string; path: string; body: unknown };

let routes: Record<string, (body: unknown) => Reply>;
let calls: Call[];

/** The signed-in admin as GET /session and POST /setup give it. */
const sessionUser: SessionUser = { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false };

const unauthorized: Reply = [401, { error: "not signed in", code: "admin_unauthorized" }];

/** A GET /session answer: set up, onboarding done, signed in as `me` unless overridden. */
function session(over: Partial<SessionState> = {}): Reply {
  const s: SessionState = { setUp: true, onboardingDone: true, user: sessionUser, ...over };
  return [200, s];
}

const signedOutSession = () => session({ user: null });
const freshServer = () => session({ setUp: false, onboardingDone: false, user: null });

/** A signed-in server with onboarding done; override routes per test. */
function signedInRoutes(): Record<string, (body: unknown) => Reply> {
  return {
    "GET /session": () => session(),
    "GET /settings": () => [200, { serverName: "Home server", onboardingDone: true }],
    "GET /status": () => [200, { version: "1.2.3" }],
    "POST /api/v1/web/logout": () => [204],
  };
}

// The full-page navigations to the web app (jsdom cannot navigate).
let assign: ReturnType<typeof vi.fn>;

beforeEach(() => {
  calls = [];
  routes = signedInRoutes();
  assign = vi.fn();
  vi.spyOn(nav, "assign").mockImplementation(assign);
  // The router scrolls after navigating; jsdom does not implement it.
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const path = url.replace("/admin/api/v1", "");
    const method = init.method ?? "GET";
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ method, path, body });
    const handler = routes[`${method} ${path}`];
    const [status, data] = handler ? handler(body) : [404, { error: "not found", code: "not_found" }];
    if (status === 204) return new Response(null, { status });
    return new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  forgetServerInfo();
  setLang("en");
  localStorage.clear();
  resetPageFocus();
  document.title = "";
});

function start(path: string) {
  window.history.replaceState(null, "", path);
  const user = userEvent.setup();
  render(() => <App />);
  return user;
}

async function at(path: string) {
  await waitFor(() => expect(window.location.pathname).toBe(path));
}

function called(method: string, path: string): Call[] {
  return calls.filter((c) => c.method === method && c.path === path);
}

describe("startup", () => {
  it("asks GET /session once, not GET /setup and GET /me one after the other", async () => {
    start("/admin/devices");
    expect(await screen.findByRole("heading", { level: 1, name: "Devices" })).toBeTruthy();
    expect(await screen.findByText("Version 1.2.3")).toBeTruthy();
    expect(called("GET", "/session")).toHaveLength(1);
    expect(called("GET", "/setup")).toHaveLength(0);
    expect(called("GET", "/me")).toHaveLength(0);
    expect(called("GET", "/settings")).toHaveLength(1);
    expect(called("GET", "/status")).toHaveLength(1);
  });

});

describe("autocomplete", () => {
  const ac = (label: string) => screen.getByLabelText(label).getAttribute("autocomplete");

  it("names the account fields in the first start form (for password managers)", async () => {
    routes = { "GET /session": freshServer };
    start("/admin/setup");
    await screen.findByRole("heading", { name: "Welcome to Yomi" });
    expect(ac("Username")).toBe("username");
    expect(ac("Password")).toBe("new-password");
    expect(ac("Repeat password")).toBe("new-password");
  });
});

describe("first start", () => {
  it("shows the setup screen on a fresh server and creates the account", async () => {
    routes = {
      "GET /session": freshServer,
      "POST /setup": () => [201, { user: sessionUser }],
    };
    const user = start("/admin/");
    expect(await screen.findByRole("heading", { name: "Welcome to Yomi" })).toBeTruthy();
    await at("/admin/setup");
    expect(screen.queryByLabelText("Server name")).toBeNull();
    expect(screen.queryByLabelText("Admin screen language")).toBeNull();
    await user.type(screen.getByLabelText("Username"), "jesse");
    await user.type(screen.getByLabelText("Password"), "secret1234");
    await user.type(screen.getByLabelText("Repeat password"), "secret1234");
    await user.click(screen.getByRole("button", { name: "Create account and continue" }));
    await at("/admin/setup/languages");
    // The server names itself Yomi and derives the languages from `language`
    // until the next step saves them.
    expect(called("POST", "/setup")[0].body).toEqual({ username: "jesse", password: "secret1234", language: "en" });
  });

  it("checks the password before calling the server", async () => {
    routes = { "GET /session": freshServer };
    const user = start("/admin/setup");
    await screen.findByRole("heading", { name: "Welcome to Yomi" });
    await user.type(screen.getByLabelText("Username"), "jesse");
    await user.type(screen.getByLabelText("Password"), "short");
    await user.type(screen.getByLabelText("Repeat password"), "short");
    await user.click(screen.getByRole("button", { name: "Create account and continue" }));
    expect(await screen.findByText("A password needs at least 10 characters.")).toBeTruthy();
    await user.clear(screen.getByLabelText("Password"));
    await user.type(screen.getByLabelText("Password"), "secret1234");
    await user.click(screen.getByRole("button", { name: "Create account and continue" }));
    expect(await screen.findByText("The passwords don't match.")).toBeTruthy();
    expect(called("POST", "/setup")).toHaveLength(0);
  });

  it("shows a server error by code and keeps the input", async () => {
    routes = {
      "GET /session": freshServer,
      "POST /setup": () => [400, { error: "bad username", code: "invalid_username" }],
    };
    const user = start("/admin/setup");
    await screen.findByRole("heading", { name: "Welcome to Yomi" });
    await user.type(screen.getByLabelText("Username"), "J!");
    await user.type(screen.getByLabelText("Password"), "secret1234");
    await user.type(screen.getByLabelText("Repeat password"), "secret1234");
    await user.click(screen.getByRole("button", { name: "Create account and continue" }));
    expect(await screen.findByText(/A username has 2 to 32 characters/)).toBeTruthy();
    expect((screen.getByLabelText("Username") as HTMLInputElement).value).toBe("J!");
  });

  it("reserves the line of a form error above the button, so the button doesn't move", async () => {
    routes = {
      "GET /session": freshServer,
      "POST /setup": () => [500, { error: "boom", code: "internal_error" }],
    };
    const user = start("/admin/setup");
    await screen.findByRole("heading", { name: "Welcome to Yomi" });
    const submit = screen.getByRole("button", { name: "Create account and continue" });
    const slot = submit.previousElementSibling as HTMLElement;
    expect(slot.classList.contains("field-error")).toBe(true);
    expect(slot.textContent).toBe("");
    await user.type(screen.getByLabelText("Username"), "jesse");
    await user.type(screen.getByLabelText("Password"), "secret1234");
    await user.type(screen.getByLabelText("Repeat password"), "secret1234");
    await user.click(submit);
    await waitFor(() => expect(within(slot).getByRole("alert")).toBeTruthy());
    expect(submit.previousElementSibling).toBe(slot);
  });

  it("mentions the underscore in the username hint", async () => {
    routes = { "GET /session": freshServer };
    start("/admin/setup");
    await screen.findByRole("heading", { name: "Welcome to Yomi" });
    expect(screen.getByText(/digits, dot, underscore or hyphen/)).toBeTruthy();
  });

  it("goes to the web app's sign-in when someone else finished the first start", async () => {
    routes = {
      "GET /session": freshServer,
      "POST /setup": () => {
        routes["GET /session"] = signedOutSession;
        return [409, { error: "already set up", code: "already_set_up" }];
      },
    };
    const user = start("/admin/setup");
    await screen.findByRole("heading", { name: "Welcome to Yomi" });
    await user.type(screen.getByLabelText("Username"), "jesse");
    await user.type(screen.getByLabelText("Password"), "secret1234");
    await user.type(screen.getByLabelText("Repeat password"), "secret1234");
    await user.click(screen.getByRole("button", { name: "Create account and continue" }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/web/login?next=%2Fadmin%2F"));
  });
});

describe("signing in through the web app", () => {
  it("sends a browser without a session to the web app's sign-in, back to this page", async () => {
    routes["GET /session"] = signedOutSession;
    start("/admin/users");
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/web/login?next=%2Fadmin%2Fusers"));
    expect(assign).toHaveBeenCalledTimes(1);
  });

  it("keeps the query of the page to return to", async () => {
    routes["GET /session"] = signedOutSession;
    start("/admin/libraries?unrated=1");
    await waitFor(() => expect(assign).toHaveBeenCalledWith(`/web/login?next=${encodeURIComponent("/admin/libraries?unrated=1")}`));
  });

  it("returns to the overview from /admin without a slash", async () => {
    routes["GET /session"] = signedOutSession;
    start("/admin");
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/web/login?next=%2Fadmin%2F"));
  });

  it("treats a 401 from GET /session as signed out", async () => {
    routes["GET /session"] = () => unauthorized;
    start("/admin/");
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/web/login?next=%2Fadmin%2F"));
  });

  it("sends a user who must change the password to the web app's new-password page", async () => {
    routes["GET /session"] = () => session({ user: { ...sessionUser, mustChangePassword: true } });
    start("/admin/devices");
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/web/new-password?next=%2Fadmin%2Fdevices"));
    expect(screen.queryByRole("heading", { name: "Devices" })).toBeNull();
  });

  it("goes to sign-in on a 401 from any call, back to the page", async () => {
    routes["GET /devices"] = () => unauthorized;
    start("/admin/devices");
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/web/login?next=%2Fadmin%2Fdevices"));
  });

  it("goes to the new-password page on password_change_required from any call", async () => {
    routes["GET /devices"] = () => [403, { error: "change it", code: "password_change_required" }];
    start("/admin/devices");
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/web/new-password?next=%2Fadmin%2Fdevices"));
  });

  it("sends a signed-in admin with onboarding pending from /setup to the languages step", async () => {
    routes["GET /session"] = () => session({ onboardingDone: false });
    start("/admin/setup");
    await at("/admin/setup/languages");
    expect(assign).not.toHaveBeenCalled();
  });

  it("sends a signed-in admin with onboarding pending to the languages step", async () => {
    routes["GET /session"] = () => session({ onboardingDone: false });
    start("/admin/");
    await at("/admin/setup/languages");
    expect(assign).not.toHaveBeenCalled();
  });
});

describe("no access", () => {
  const tom: SessionUser = { id: 3, username: "tom", isAdmin: false, mustChangePassword: false };

  it("tells a user without the server admin right who they are, with the web app and sign-out", async () => {
    routes["GET /session"] = () => session({ user: tom });
    const user = start("/admin/users");
    expect(await screen.findByRole("heading", { name: "No access" })).toBeTruthy();
    expect(screen.getByText(/who has no server admin right\./).textContent).toBe("You're signed in as tom, who has no server admin right.");
    expect(screen.getByRole("link", { name: "To the web app" }).getAttribute("href")).toBe("/web/");
    expect(screen.queryByRole("navigation", { name: "Administration" })).toBeNull();
    expect(screen.queryByRole("heading", { name: "Users" })).toBeNull();
    expect(assign).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Sign out" }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/web/login"));
    expect(called("POST", "/api/v1/web/logout")).toHaveLength(1);
  });

  it("is in Dutch too", async () => {
    setLang("nl");
    routes["GET /session"] = () => session({ user: tom });
    start("/admin/");
    expect(await screen.findByRole("heading", { name: "Geen toegang" })).toBeTruthy();
    expect(screen.getByText(/zonder serverbeheer/).textContent).toBe("Je bent ingelogd als tom, zonder serverbeheer.");
    expect(screen.getByRole("button", { name: "Uitloggen" })).toBeTruthy();
  });

  it("shows when a call answers admin_required (the right was taken away)", async () => {
    routes["GET /devices"] = () => [403, { error: "no", code: "admin_required" }];
    start("/admin/devices");
    expect(await screen.findByRole("heading", { name: "No access" })).toBeTruthy();
    expect(screen.getByText(/who has no server admin right\./).textContent).toBe("You're signed in as jesse, who has no server admin right.");
  });
});

describe("signing out", () => {
  it("signs out through the web app and goes to its sign-in", async () => {
    const user = start("/admin/devices");
    await screen.findByRole("heading", { level: 1, name: "Devices" });
    const nav = screen.getByRole("navigation", { name: "Administration" });
    await user.click(within(nav).getByRole("button", { name: "Sign out" }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/web/login"));
    const out = called("POST", "/api/v1/web/logout");
    expect(out).toHaveLength(1);
    expect(called("POST", "/logout")).toHaveLength(0);
  });

  it("still leaves when the sign-out call fails", async () => {
    routes["POST /api/v1/web/logout"] = () => [500, { error: "boom", code: "internal_error" }];
    const user = start("/admin/devices");
    await screen.findByRole("heading", { level: 1, name: "Devices" });
    const nav = screen.getByRole("navigation", { name: "Administration" });
    await user.click(within(nav).getByRole("button", { name: "Sign out" }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/web/login"));
  });
});

describe("server name in the navigation", () => {
  const navServer = () => document.querySelector(".nav-server")?.firstElementChild?.textContent;

  it("shows Yomi when the settings can't be loaded and retries on the next page", async () => {
    routes["GET /settings"] = () => [500, { error: "boom", code: "internal_error" }];
    const user = start("/admin/devices");
    await screen.findByRole("heading", { level: 1, name: "Devices" });
    await waitFor(() => expect(called("GET", "/settings")).toHaveLength(1));
    await waitFor(() => expect(navServer()).toBe("Yomi"));
    routes["GET /settings"] = () => [200, { serverName: "Home server", onboardingDone: true }];
    await user.click(screen.getByRole("link", { name: "Profiles" }));
    await waitFor(() => expect(navServer()).toBe("Home server"));
  });

  it("retries the server name on the next status poll", async () => {
    routes["GET /settings"] = () => [500, { error: "boom", code: "internal_error" }];
    start("/admin/settings/network");
    await screen.findByRole("heading", { name: "Network" });
    await waitFor(() => expect(navServer()).toBe("Yomi"));
    const before = called("GET", "/settings").length;
    routes["GET /settings"] = () => [200, { serverName: "Home server", onboardingDone: true }];
    routes["GET /status"] = () => [200, { version: "1.2.4" }];
    await refreshStatus();
    await waitFor(() => expect(navServer()).toBe("Home server"));
    expect(called("GET", "/settings").length).toBeGreaterThan(before);
  });

  it("does not load the server name again once it is known", async () => {
    const user = start("/admin/devices");
    await waitFor(() => expect(navServer()).toBe("Home server"));
    await user.click(screen.getByRole("link", { name: "Profiles" }));
    await screen.findByRole("heading", { level: 1, name: "Profiles" });
    expect(called("GET", "/settings")).toHaveLength(1);
  });
});
