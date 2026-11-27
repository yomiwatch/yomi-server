import { cleanup, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import { forgetServerInfo, safeAppPath } from "../auth";
import { resetPageFocus } from "../components/page";
import { setLang } from "../i18n";
import { refreshStatus } from "../status";
import type { Admin, Session, SessionState, SessionUser } from "../api/types";

type Reply = [number, unknown?];
type Call = { method: string; path: string; body: unknown };

let routes: Record<string, (body: unknown) => Reply>;
let calls: Call[];

const me: Admin = {
  id: 1,
  username: "jesse",
  mustChangePassword: false,
  createdAt: "2026-01-02T10:00:00Z",
  lastLoginAt: "2026-11-20T10:00:00Z",
};

/** `me` as GET /session and POST /setup give it. */
const sessionUser: SessionUser = { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false };

const sessions: Session[] = [
  { id: 7, createdAt: "2026-11-01T10:00:00Z", lastSeenAt: "2026-11-23T10:00:00Z", userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Safari/537.36", staySignedIn: true, current: true },
  { id: 8, createdAt: "2026-10-01T10:00:00Z", lastSeenAt: "2026-11-02T10:00:00Z", userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1", staySignedIn: false, current: false },
];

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
    "GET /me/sessions": () => [200, sessions],
    "POST /logout": () => [204],
  };
}

function signedOutRoutes(): Record<string, (body: unknown) => Reply> {
  return { ...signedInRoutes(), "GET /session": signedOutSession };
}

beforeEach(() => {
  calls = [];
  routes = signedInRoutes();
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
    start("/admin/account");
    expect(await screen.findByRole("heading", { name: "My account" })).toBeTruthy();
    expect(await screen.findByText("Version 1.2.3")).toBeTruthy();
    expect(called("GET", "/session")).toHaveLength(1);
    expect(called("GET", "/setup")).toHaveLength(0);
    expect(called("GET", "/me")).toHaveLength(0);
    expect(called("GET", "/settings")).toHaveLength(1);
    expect(called("GET", "/status")).toHaveLength(1);
  });

  it("treats a 401 from GET /session as signed out", async () => {
    routes["GET /session"] = () => unauthorized;
    start("/admin/");
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeTruthy();
  });
});

describe("autocomplete", () => {
  const ac = (label: string) => screen.getByLabelText(label).getAttribute("autocomplete");

  it("is off in the first start form, except for the account (for password managers)", async () => {
    routes = { "GET /session": freshServer };
    start("/admin/setup");
    await screen.findByRole("heading", { name: "Welcome to Yomi" });
    expect(ac("Server name")).toBe("off");
    expect(ac("Username")).toBe("username");
    expect(ac("Password")).toBe("new-password");
    expect(ac("Repeat password")).toBe("new-password");
  });

  it("stays on in the sign-in form, for password managers", async () => {
    routes = signedOutRoutes();
    start("/admin/signin");
    await screen.findByRole("heading", { name: "Sign in" });
    expect(ac("Username")).toBe("username");
    expect(ac("Password")).toBe("current-password");
  });

  it("helps password managers when changing the password", async () => {
    start("/admin/account");
    await screen.findByRole("heading", { name: "My account" });
    expect(ac("Current password")).toBe("current-password");
    expect(ac("New password")).toBe("new-password");
    expect(ac("Repeat new password")).toBe("new-password");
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
    const name = screen.getByLabelText("Server name") as HTMLInputElement;
    expect(name.value).toBe("Yomi");
    await user.type(screen.getByLabelText("Username"), "jesse");
    await user.type(screen.getByLabelText("Password"), "secret1234");
    await user.type(screen.getByLabelText("Repeat password"), "secret1234");
    await user.click(screen.getByRole("button", { name: "Create account and continue" }));
    await at("/admin/setup/library");
    // Without rating systems (GET /rating-systems failed) the server
    // derives the rating country from the language.
    expect(called("POST", "/setup")[0].body).toEqual({
      serverName: "Yomi",
      username: "jesse",
      password: "secret1234",
      language: "en",
      metadataLanguage: "en-US",
    });
  });

  describe("language and region", () => {
    const ratingSystems = ["NL", "US", "GB", "DE", "FR", "BE"].map((country) => ({ country, name: `${country} system`, levels: [] }));
    const browser = (languages: string[]) => vi.spyOn(navigator, "languages", "get").mockReturnValue(languages);
    afterEach(() => vi.restoreAllMocks());

    async function fill(user: ReturnType<typeof userEvent.setup>) {
      await user.type(screen.getByLabelText(/Username|Gebruikersnaam/), "jesse");
      await user.type(screen.getByLabelText(/^(Password|Wachtwoord)$/), "secret1234");
      await user.type(screen.getByLabelText(/Repeat password|Herhaal wachtwoord/), "secret1234");
    }

    it("is prefilled from the browser and sent along", async () => {
      browser(["de-AT", "de", "en"]);
      routes = {
        "GET /session": freshServer,
        "GET /rating-systems": () => [200, ratingSystems],
        "POST /setup": () => [201, { user: sessionUser }],
      };
      const user = start("/admin/setup");
      const region = await screen.findByRole("group", { name: "Language and region" });
      expect((within(region).getByLabelText("Admin screen language") as HTMLSelectElement).value).toBe("en");
      expect((within(region).getByLabelText("Language of titles and descriptions") as HTMLSelectElement).value).toBe("de-DE");
      const rating = (await within(region).findByLabelText("Age ratings")) as HTMLSelectElement;
      await waitFor(() => expect(rating.value).toBe("DE"));
      expect(within(rating).getByRole("option", { name: "Germany (DE system)" })).toBeTruthy();
      await fill(user);
      await user.click(screen.getByRole("button", { name: "Create account and continue" }));
      await at("/admin/setup/library");
      expect(called("POST", "/setup")[0].body).toEqual({
        serverName: "Yomi",
        username: "jesse",
        password: "secret1234",
        language: "en",
        metadataLanguage: "de-DE",
        ratingCountry: "DE",
      });
    });

    it("sends what was changed", async () => {
      browser(["nl-BE"]);
      routes = {
        "GET /session": freshServer,
        "GET /rating-systems": () => [200, ratingSystems],
        "POST /setup": () => [201, { user: sessionUser }],
      };
      const user = start("/admin/setup");
      const region = await screen.findByRole("group", { name: "Language and region" });
      const rating = (await within(region).findByLabelText("Age ratings")) as HTMLSelectElement;
      await waitFor(() => expect(rating.value).toBe("BE"));
      expect((within(region).getByLabelText("Language of titles and descriptions") as HTMLSelectElement).value).toBe("nl-BE");
      await user.selectOptions(within(region).getByLabelText("Language of titles and descriptions"), "fr-FR");
      await user.selectOptions(rating, "FR");
      await fill(user);
      await user.click(screen.getByRole("button", { name: "Create account and continue" }));
      await at("/admin/setup/library");
      expect(called("POST", "/setup")[0].body).toMatchObject({ language: "en", metadataLanguage: "fr-FR", ratingCountry: "FR" });
    });

    it("switches the admin screen's language live", async () => {
      browser(["en-US"]);
      routes = {
        "GET /session": freshServer,
        "GET /rating-systems": () => [200, ratingSystems],
        "POST /setup": () => [201, { user: sessionUser }],
      };
      const user = start("/admin/setup");
      const region = await screen.findByRole("group", { name: "Language and region" });
      await user.selectOptions(within(region).getByLabelText("Admin screen language"), "nl");
      expect(await screen.findByRole("heading", { name: "Welkom bij Yomi" })).toBeTruthy();
      expect(screen.getByRole("group", { name: "Taal en regio" })).toBeTruthy();
      expect(localStorage.getItem("yomi.lang")).toBe("nl");
      // The browser's own suggestions stay.
      expect((screen.getByLabelText("Taal van titels en beschrijvingen") as HTMLSelectElement).value).toBe("en-US");
      await fill(user);
      await user.click(screen.getByRole("button", { name: "Account maken en verder" }));
      await at("/admin/setup/library");
      expect(called("POST", "/setup")[0].body).toMatchObject({ language: "nl", metadataLanguage: "en-US", ratingCountry: "US" });
    });

    it("shows a refused metadata language at its field", async () => {
      browser(["en-US"]);
      routes = {
        "GET /session": freshServer,
        "GET /rating-systems": () => [200, ratingSystems],
        "POST /setup": () => [400, { error: "bad", code: "invalid_metadata_language" }],
      };
      const user = start("/admin/setup");
      const select = (await screen.findByLabelText("Language of titles and descriptions")) as HTMLSelectElement;
      await fill(user);
      await user.click(screen.getByRole("button", { name: "Create account and continue" }));
      await waitFor(() => expect(select.getAttribute("aria-invalid")).toBe("true"));
      expect(screen.getByText("Choose a language from the list.")).toBeTruthy();
    });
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

  it("goes to sign-in with a notice when someone else finished the first start", async () => {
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
    await at("/admin/signin");
    expect(await screen.findByText("This server has already been set up. Sign in instead.")).toBeTruthy();
  });
});

describe("sign-in", () => {
  it("shows the sign-in screen when signed out and returns to the intended page", async () => {
    routes = signedOutRoutes();
    routes["POST /login"] = () => [200, { admin: me, mustChangePassword: false }];
    const user = start("/admin/libraries");
    const signInHeading = await screen.findByRole("heading", { name: "Sign in" });
    await at("/admin/signin");
    // The first page of a load: title set, focus left where the browser has it.
    expect(document.title).toBe("Sign in – Yomi");
    expect(document.activeElement).not.toBe(signInHeading);
    const stay = screen.getByLabelText("Stay signed in on this device") as HTMLInputElement;
    expect(stay.checked).toBe(true);
    routes["GET /session"] = () => session();
    await user.type(screen.getByLabelText("Username"), "jesse");
    await user.type(screen.getByLabelText("Password"), "secret1234");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    await at("/admin/libraries");
    expect(called("POST", "/login")[0].body).toEqual({ username: "jesse", password: "secret1234", staySignedIn: true });
    const heading = await screen.findByRole("heading", { level: 1, name: "Libraries" });
    // A client-side page change: focus on the new page's heading, title updated.
    await waitFor(() => expect(document.activeElement).toBe(heading));
    expect(document.title).toBe("Libraries – Yomi");
    expect(await screen.findByText("Home server")).toBeTruthy();
    expect(await screen.findByText("Version 1.2.3")).toBeTruthy();
  });

  it("shows the translated error for a wrong password and keeps the username", async () => {
    routes = signedOutRoutes();
    routes["POST /login"] = () => [401, { error: "invalid credentials", code: "invalid_credentials" }];
    const user = start("/admin/signin");
    await screen.findByRole("heading", { name: "Sign in" });
    await user.type(screen.getByLabelText("Username"), "jesse");
    await user.type(screen.getByLabelText("Password"), "wrongpass");
    await user.click(screen.getByLabelText("Stay signed in on this device"));
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByText("Wrong username or password.")).toBeTruthy();
    expect((screen.getByLabelText("Username") as HTMLInputElement).value).toBe("jesse");
    expect(called("POST", "/login")[0].body).toEqual({ username: "jesse", password: "wrongpass", staySignedIn: false });
    expect(window.location.pathname).toBe("/admin/signin");
  });

  it("shows the rate limit message on 429", async () => {
    routes = signedOutRoutes();
    routes["POST /login"] = () => [429, { error: "too many", code: "rate_limited" }];
    const user = start("/admin/signin");
    await screen.findByRole("heading", { name: "Sign in" });
    await user.type(screen.getByLabelText("Username"), "jesse");
    await user.type(screen.getByLabelText("Password"), "secret1234");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByText("Too many attempts. Wait a while and try again.")).toBeTruthy();
  });

  it("explains a forgotten password", async () => {
    routes = signedOutRoutes();
    start("/admin/signin");
    await screen.findByRole("heading", { name: "Sign in" });
    expect(screen.getByText("Forgot your password?")).toBeTruthy();
    expect(screen.getByText("yomi-server reset-password <username>")).toBeTruthy();
  });

  it("sends a signed-in admin with onboarding pending to the library step", async () => {
    routes["GET /session"] = () => session({ onboardingDone: false });
    start("/admin/");
    await at("/admin/setup/library");
  });
});

describe("forced password change", () => {
  it("goes to /password and back to the previous page after the change", async () => {
    let changed = false;
    routes["GET /session"] = () => session({ user: { ...sessionUser, mustChangePassword: !changed } });
    routes["PUT /me/password"] = () => {
      changed = true;
      return [204];
    };
    const user = start("/admin/devices");
    expect(await screen.findByRole("heading", { name: "Choose a new password" })).toBeTruthy();
    await at("/admin/password");
    await user.type(screen.getByLabelText("Temporary password"), "temp-pass");
    await user.type(screen.getByLabelText("New password"), "secret1234");
    await user.type(screen.getByLabelText("Repeat new password"), "secret1234");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    await at("/admin/devices");
    expect(called("PUT", "/me/password")[0].body).toEqual({ currentPassword: "temp-pass", newPassword: "secret1234" });
    expect(await screen.findByRole("heading", { name: "Devices" })).toBeTruthy();
  });

  it("continues without an error when the refresh after a successful change fails once", async () => {
    let changed = false;
    let failSetup = 0;
    routes["GET /session"] = () =>
      failSetup-- > 0
        ? [503, { error: "down", code: "internal_error" }]
        : session({ user: { ...sessionUser, mustChangePassword: !changed } });
    routes["PUT /me/password"] = () => {
      changed = true;
      failSetup = 1;
      return [204];
    };
    const user = start("/admin/devices");
    await screen.findByRole("heading", { name: "Choose a new password" });
    await user.type(screen.getByLabelText("Temporary password"), "temp-pass");
    await user.type(screen.getByLabelText("New password"), "secret1234");
    await user.type(screen.getByLabelText("Repeat new password"), "secret1234");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    await at("/admin/devices");
    expect(await screen.findByRole("heading", { name: "Devices" })).toBeTruthy();
    expect(called("PUT", "/me/password")).toHaveLength(1);
  });

  it("moves to /password when an API call answers password_change_required", async () => {
    routes["GET /me/sessions"] = () => [403, { error: "change it", code: "password_change_required" }];
    start("/admin/account");
    await at("/admin/password");
    expect(await screen.findByRole("heading", { name: "Choose a new password" })).toBeTruthy();
  });
});

describe("session expiry", () => {
  it("goes to sign-in on a 401 anywhere and comes back after signing in", async () => {
    routes["GET /me/sessions"] = () => unauthorized;
    routes["POST /login"] = () => [200, { admin: me, mustChangePassword: false }];
    const user = start("/admin/account");
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeTruthy();
    await at("/admin/signin");
    routes["GET /me/sessions"] = () => [200, sessions];
    await user.type(screen.getByLabelText("Username"), "jesse");
    await user.type(screen.getByLabelText("Password"), "secret1234");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    await at("/admin/account");
    expect(await screen.findByRole("heading", { name: "My account" })).toBeTruthy();
  });

  it("only remembers paths inside the app", () => {
    expect(safeAppPath("/libraries?x=1")).toBe("/libraries?x=1");
    expect(safeAppPath("//evil.example/")).toBeUndefined();
    expect(safeAppPath("https://evil.example/")).toBeUndefined();
    expect(safeAppPath("/\\evil.example")).toBeUndefined();
    expect(safeAppPath("libraries")).toBeUndefined();
    expect(safeAppPath("/signin")).toBeUndefined();
  });
});

describe("my account", () => {
  it("lists sessions, marks this device and signs out everywhere else after confirming", async () => {
    routes["DELETE /me/sessions?others=true"] = () => [204];
    const user = start("/admin/account");
    expect(await screen.findByRole("heading", { name: "My account" })).toBeTruthy();
    expect(await screen.findByText("Chrome on Mac")).toBeTruthy();
    expect(screen.getByText("Safari on iPhone")).toBeTruthy();
    expect(screen.getByText("This device")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Sign out everywhere else" }));
    const dialog = await screen.findByRole("dialog");
    expect(called("DELETE", "/me/sessions?others=true")).toHaveLength(0);
    await user.click(within(dialog).getByRole("button", { name: "Sign out everywhere else" }));
    await waitFor(() => expect(called("DELETE", "/me/sessions?others=true")).toHaveLength(1));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("does not show an earlier error when the confirmation opens again", async () => {
    routes["DELETE /me/sessions?others=true"] = () => [500, { error: "boom", code: "internal_error" }];
    const user = start("/admin/account");
    await screen.findByText("Safari on iPhone");
    await user.click(screen.getByRole("button", { name: "Sign out everywhere else" }));
    let dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Sign out everywhere else" }));
    expect(await within(dialog).findByRole("alert")).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await user.click(screen.getByRole("button", { name: "Sign out everywhere else" }));
    dialog = await screen.findByRole("dialog");
    expect(within(dialog).queryByRole("alert")).toBeNull();
  });

  it("marks the language options with their language", async () => {
    start("/admin/account");
    await screen.findByRole("heading", { name: "My account" });
    expect(screen.getByRole("option", { name: "English" }).getAttribute("lang")).toBe("en");
    expect(screen.getByRole("option", { name: "Nederlands" }).getAttribute("lang")).toBe("nl");
  });

  it("describes the sessions in the language chosen on the page", async () => {
    const user = start("/admin/account");
    await screen.findByText("Chrome on Mac");
    await user.selectOptions(screen.getByLabelText("Language of the admin pages"), "nl");
    expect(await screen.findByText("Chrome op Mac")).toBeTruthy();
    expect(screen.queryByText("Chrome on Mac")).toBeNull();
  });

  it("signs out one other session after confirming", async () => {
    routes["DELETE /me/sessions/8"] = () => {
      routes["GET /me/sessions"] = () => [200, [sessions[0]]];
      return [204];
    };
    const user = start("/admin/account");
    await screen.findByText("Safari on iPhone");
    await user.click(screen.getByRole("button", { name: "Sign out Safari on iPhone" }));
    const dialog = await screen.findByRole("dialog", { name: "Sign out Safari on iPhone?" });
    expect(called("DELETE", "/me/sessions/8")).toHaveLength(0);
    await user.click(within(dialog).getByRole("button", { name: "Sign out" }));
    await waitFor(() => expect(called("DELETE", "/me/sessions/8")).toHaveLength(1));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(screen.queryByText("Safari on iPhone")).toBeNull());
  });

  it("keeps the session when signing it out is cancelled", async () => {
    routes["DELETE /me/sessions/8"] = () => [204];
    const user = start("/admin/account");
    await screen.findByText("Safari on iPhone");
    await user.click(screen.getByRole("button", { name: "Sign out Safari on iPhone" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(called("DELETE", "/me/sessions/8")).toHaveLength(0);
  });

  it("shows a failed sign-out of one session in the confirmation", async () => {
    routes["DELETE /me/sessions/8"] = () => [500, { error: "boom", code: "internal_error" }];
    const user = start("/admin/account");
    await screen.findByText("Safari on iPhone");
    await user.click(screen.getByRole("button", { name: "Sign out Safari on iPhone" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Sign out" }));
    expect(await within(dialog).findByRole("alert")).toBeTruthy();
  });

  it("shows a failed session list with a retry", async () => {
    routes["GET /me/sessions"] = () => [500, { error: "boom", code: "internal_error" }];
    const user = start("/admin/account");
    await screen.findByRole("heading", { name: "My account" });
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByText("Chrome on Mac")).toBeNull();
    routes["GET /me/sessions"] = () => [200, sessions];
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("Chrome on Mac")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("sets the page language on <html> when the language is switched", async () => {
    const user = start("/admin/account");
    await screen.findByRole("heading", { name: "My account" });
    expect(document.documentElement.lang).toBe("en");
    await user.selectOptions(screen.getByLabelText("Language of the admin pages"), "nl");
    await waitFor(() => expect(document.documentElement.lang).toBe("nl"));
    await user.selectOptions(screen.getByLabelText("Taal van het beheer"), "en");
    await waitFor(() => expect(document.documentElement.lang).toBe("en"));
  });

  it("changes the password with client-side checks first", async () => {
    routes["PUT /me/password"] = () => [401, { error: "wrong", code: "invalid_credentials" }];
    const user = start("/admin/account");
    await screen.findByRole("heading", { name: "My account" });
    await user.type(screen.getByLabelText("Current password"), "oldpass12");
    await user.type(screen.getByLabelText("New password"), "secret1234");
    await user.type(screen.getByLabelText("Repeat new password"), "secret124");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByText("The passwords don't match.")).toBeTruthy();
    expect(called("PUT", "/me/password")).toHaveLength(0);
    await user.clear(screen.getByLabelText("Repeat new password"));
    await user.type(screen.getByLabelText("Repeat new password"), "secret1234");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByText("The current password is wrong.")).toBeTruthy();
    expect(window.location.pathname).toBe("/admin/account");
  });

  it("switches the language and remembers it", async () => {
    const user = start("/admin/account");
    await screen.findByRole("heading", { name: "My account" });
    await user.selectOptions(screen.getByLabelText("Language of the admin pages"), "nl");
    expect(await screen.findByRole("heading", { name: "Mijn account" })).toBeTruthy();
    expect(localStorage.getItem("yomi.lang")).toBe("nl");
  });

  it("signs out", async () => {
    const user = start("/admin/account");
    await screen.findByRole("heading", { name: "My account" });
    const main = screen.getByRole("main");
    await user.click(within(main).getByRole("button", { name: "Sign out" }));
    await at("/admin/signin");
    expect(called("POST", "/logout")).toHaveLength(1);
  });
});

describe("server name in the navigation", () => {
  const navServer = () => document.querySelector(".nav-server")?.firstElementChild?.textContent;

  it("shows Yomi when the settings can't be loaded and retries on the next page", async () => {
    routes["GET /settings"] = () => [500, { error: "boom", code: "internal_error" }];
    const user = start("/admin/account");
    await screen.findByRole("heading", { name: "My account" });
    await waitFor(() => expect(called("GET", "/settings")).toHaveLength(1));
    await waitFor(() => expect(navServer()).toBe("Yomi"));
    routes["GET /settings"] = () => [200, { serverName: "Home server", onboardingDone: true }];
    await user.click(screen.getByRole("link", { name: "Administrators" }));
    await waitFor(() => expect(navServer()).toBe("Home server"));
  });

  it("retries the server name on the next status poll", async () => {
    routes["GET /settings"] = () => [500, { error: "boom", code: "internal_error" }];
    start("/admin/settings");
    await screen.findByRole("heading", { name: "Settings" });
    await waitFor(() => expect(navServer()).toBe("Yomi"));
    const before = called("GET", "/settings").length;
    routes["GET /settings"] = () => [200, { serverName: "Home server", onboardingDone: true }];
    routes["GET /status"] = () => [200, { version: "1.2.4" }];
    await refreshStatus();
    await waitFor(() => expect(navServer()).toBe("Home server"));
    expect(called("GET", "/settings").length).toBeGreaterThan(before);
  });

  it("does not load the server name again once it is known", async () => {
    const user = start("/admin/account");
    await waitFor(() => expect(navServer()).toBe("Home server"));
    await user.click(screen.getByRole("link", { name: "Administrators" }));
    await screen.findByRole("heading", { name: "Administrators" });
    expect(called("GET", "/settings")).toHaveLength(1);
  });
});
