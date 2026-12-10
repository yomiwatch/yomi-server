import { cleanup, render, screen, waitFor } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createTvApi } from "@yomiwatch/sdk/api/tv";
import type { Profile } from "@yomiwatch/sdk/api/types";
import { createStorage } from "@yomiwatch/sdk/storage";
import App from "../App";
import { createWebApi } from "../api/web";
import type { Me } from "../api/types";
import { createWebSession } from "../state/session";

const anna: Profile = { id: 1, name: "Anna", color: "green", hasPin: false };
const bob: Profile = { id: 2, name: "Bob", color: "blue", hasPin: true };

function me(canManage: boolean): Me {
  return {
    user: { id: 8, username: "family", householdId: 1, profileId: null, canManage, isAdmin: false, mustChangePassword: false },
    household: { id: 1, name: "Jansen" },
    profile: null,
  };
}

interface Server {
  profiles: Profile[];
  canManage?: boolean;
  loggedIn?: boolean;
  /** PIN answers, in order; the default accepts "1234". */
  pinOk?: (pin: string) => boolean;
  /** While true, GET /web/me answers 503. */
  meFails?: boolean;
}

/** Stubs fetch for the routes the sign-in flow uses; returns the recorded calls. */
function stubServer(s: Server) {
  const calls: { path: string; body: unknown }[] = [];
  let loggedIn = s.loggedIn ?? false;
  const json = (status: number, body: unknown) =>
    Promise.resolve(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }));
  vi.stubGlobal("fetch", (input: string, init?: RequestInit) => {
    const path = String(input);
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ path, body });
    if (path === "/api/v1/web/server") return json(200, { name: "Home server" });
    if (path === "/api/v1/web/login") {
      if (body.password !== "secret12") return json(401, { code: "invalid_credentials" });
      loggedIn = true;
      return json(200, { user: me(false).user });
    }
    if (path === "/api/v1/web/logout") {
      loggedIn = false;
      return json(204, null);
    }
    if (path === "/api/v1/web/me" && s.meFails) return json(503, { code: "internal_error" });
    if (path === "/api/v1/web/invitations/tok") return json(410, { code: "invitation_invalid" });
    if (path === "/api/v1/web/me") return loggedIn ? json(200, me(s.canManage ?? false)) : json(401, { code: "unauthorized" });
    if (path === "/api/v1/server") return json(200, { name: "Home server", version: "1", profiles: s.profiles });
    if (path === "/api/v1/capabilities") return json(204, null);
    const select = /^\/api\/v1\/profiles\/(\d+)\/select$/.exec(path);
    if (select) {
      if (body?.pin !== undefined && !(s.pinOk ?? ((p) => p === "1234"))(body.pin)) return json(401, { code: "wrong_pin" });
      return json(200, { sessionToken: `ys_${select[1]}` });
    }
    return json(404, { code: "not_found" });
  });
  return calls;
}

function mount(path: string) {
  sessionStorage.clear();
  window.history.pushState({}, "", "/web" + path);
  const session = createWebSession({
    web: createWebApi(),
    makeTv: createTvApi,
    tabStore: createStorage(() => sessionStorage),
    detectCaps: async () => ({ video: ["h264"], audio: ["aac"], hdr10: false, hlg: false, dolbyVision: false, maxWidth: 1920 }),
  });
  void session.start();
  render(() => <App session={session} />);
}

async function logIn(user: ReturnType<typeof userEvent.setup>, password = "secret12", stay = false) {
  await user.type(await screen.findByLabelText("Username"), "family");
  await user.type(screen.getByLabelText("Password"), password);
  const box = screen.getByLabelText("Stay signed in on this device") as HTMLInputElement;
  if (box.checked !== stay) await user.click(box);
  await user.click(screen.getByRole("button", { name: "Sign in" }));
}

beforeEach(() => {
  // jsdom has no scrolling; the router scrolls to the top after a navigation.
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("sign-in, profiles and PIN", () => {
  it("logs in and shows the profiles", async () => {
    const calls = stubServer({ profiles: [anna, bob] });
    mount("/login");
    // The server's name sits beside the wordmark.
    expect((await screen.findByText("Home server")).closest(".brand-row")?.querySelector("img[alt=Yomi]")).not.toBeNull();
    await logIn(userEvent.setup());
    expect(await screen.findByRole("heading", { name: "Who's watching?" })).toBeTruthy();
    // The square mark at the top left, named for screen readers.
    expect(screen.getByRole("img", { name: "Yomi" }).querySelector("svg")).not.toBeNull();
    expect(screen.getByRole("button", { name: "Anna" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Bob, with PIN" })).toBeTruthy();
    expect(calls.find((c) => c.path === "/api/v1/web/login")?.body).toEqual({
      username: "family",
      password: "secret12",
      staySignedIn: false,
    });
  });

  it("keeps 'stay signed in' checked by default and sends it", async () => {
    const calls = stubServer({ profiles: [anna, bob] });
    mount("/login");
    const user = userEvent.setup();
    expect(((await screen.findByLabelText("Stay signed in on this device")) as HTMLInputElement).checked).toBe(true);
    await user.type(screen.getByLabelText("Username"), "family");
    await user.type(screen.getByLabelText("Password"), "secret12");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    await screen.findByRole("heading", { name: "Who's watching?" });
    expect((calls.find((c) => c.path === "/api/v1/web/login")?.body as { staySignedIn: boolean }).staySignedIn).toBe(true);
  });

  it("shows the error for wrong credentials and stays", async () => {
    stubServer({ profiles: [anna, bob] });
    mount("/login");
    await logIn(userEvent.setup(), "wrong");
    expect((await screen.findByRole("alert")).textContent).toBe("Wrong username or password");
    expect(window.location.pathname).toBe("/web/login");
    expect((screen.getByLabelText("Password") as HTMLInputElement).value).toBe("");
  });

  it("submits the PIN at the fourth digit and goes to Start after the right PIN", async () => {
    const calls = stubServer({ profiles: [anna, bob], pinOk: (p) => p === "1234" });
    mount("/login");
    const user = userEvent.setup();
    await logIn(user);
    await user.click(await screen.findByRole("button", { name: "Bob, with PIN" }));
    expect(await screen.findByRole("heading", { name: "PIN for Bob" })).toBeTruthy();
    await user.keyboard("123");
    expect(calls.some((c) => c.path === "/api/v1/profiles/2/select")).toBe(false);
    await user.keyboard("4");
    await waitFor(() => expect(window.location.pathname).toBe("/web"));
    expect(calls.find((c) => c.path === "/api/v1/profiles/2/select")?.body).toEqual({ pin: "1234" });
  });

  it("clears the dots after a wrong PIN", async () => {
    stubServer({ profiles: [anna, bob] });
    mount("/login");
    const user = userEvent.setup();
    await logIn(user);
    await user.click(await screen.findByRole("button", { name: "Bob, with PIN" }));
    await screen.findByRole("heading", { name: "PIN for Bob" });
    await user.click(screen.getByRole("button", { name: "9" }));
    await user.click(screen.getByRole("button", { name: "9" }));
    expect(screen.getByRole("group", { name: "PIN, 2 of 4 entered" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "9" }));
    await user.click(screen.getByRole("button", { name: "9" }));
    expect((await screen.findByRole("alert")).textContent).toBe("Wrong PIN");
    expect(screen.getByRole("group", { name: "PIN, 0 of 4 entered" })).toBeTruthy();
    expect(window.location.pathname).toBe("/web/profiles");
  });

  it("a profile-only user goes straight to the PIN without 'Switch profile'", async () => {
    stubServer({ profiles: [bob] });
    mount("/login");
    await logIn(userEvent.setup());
    expect(await screen.findByRole("heading", { name: "PIN for Bob" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Switch profile" })).toBeNull();
  });

  it("offers 'Switch profile' when the server lists several", async () => {
    stubServer({ profiles: [anna, bob] });
    mount("/login");
    const user = userEvent.setup();
    await logIn(user);
    await user.click(await screen.findByRole("button", { name: "Bob, with PIN" }));
    await user.click(await screen.findByRole("button", { name: "Switch profile" }));
    expect(await screen.findByRole("heading", { name: "Who's watching?" })).toBeTruthy();
  });

  it("shows no Manage profiles link and no household or server name", async () => {
    stubServer({ profiles: [anna, bob], canManage: true, loggedIn: true });
    mount("/profiles");
    await screen.findByRole("heading", { name: "Who's watching?" });
    expect(screen.queryByRole("link", { name: "Manage profiles" })).toBeNull();
    expect(screen.queryByRole("contentinfo")).toBeNull();
  });

  it("with no profiles yet, a manager gets Add profile, to the household", async () => {
    stubServer({ profiles: [], canManage: true, loggedIn: true });
    mount("/profiles");
    const add = await screen.findByRole("link", { name: "Add profile" });
    expect(add.getAttribute("href")).toBe("/web/account/household");
    expect(screen.getByText(/Add the first one/)).toBeTruthy();
  });

  it("with no profiles yet, a user who cannot manage is told to ask", async () => {
    stubServer({ profiles: [], canManage: false, loggedIn: true });
    mount("/profiles");
    expect(await screen.findByText(/Ask whoever manages it/)).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Add profile" })).toBeNull();
  });

  it("with profiles, no empty-state text", async () => {
    stubServer({ profiles: [anna, bob], canManage: true, loggedIn: true });
    mount("/profiles");
    await screen.findByRole("button", { name: "Bob, with PIN" });
    expect(screen.queryByText(/Add the first one/)).toBeNull();
    expect(screen.queryByRole("link", { name: "Add profile" })).toBeNull();
  });

  it("returns to the remembered page after login", async () => {
    stubServer({ profiles: [anna, bob] });
    mount("/title/3");
    const user = userEvent.setup();
    await logIn(user);
    await user.click(await screen.findByRole("button", { name: "Bob, with PIN" }));
    await screen.findByRole("heading", { name: "PIN for Bob" });
    await user.keyboard("1234");
    await waitFor(() => expect(window.location.pathname).toBe("/web/title/3"));
  });

  it("does not send the next person to the page the previous one left", async () => {
    stubServer({ profiles: [anna], loggedIn: true });
    mount("/title/3");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Profile Anna, open menu" }));
    await user.click(screen.getByRole("button", { name: "Sign out" }));
    await logIn(user);
    await waitFor(() => expect(window.location.pathname).toBe("/web"));
  });
});

describe("a failed session start", () => {
  it("offers a retry that starts again", async () => {
    const s: Server = { profiles: [anna], loggedIn: true, meFails: true };
    stubServer(s);
    mount("/title/3");
    expect((await screen.findByRole("alert")).textContent).toContain("Your server ran into a problem");
    s.meFails = false;
    await userEvent.setup().click(screen.getByRole("button", { name: "Try again" }));
    expect(window.location.pathname).toBe("/web/title/3");
    expect(await screen.findByRole("button", { name: "Profile Anna, open menu" })).toBeTruthy();
  });

  it("offers a way out to the sign-in page", async () => {
    stubServer({ profiles: [anna], loggedIn: true, meFails: true });
    mount("/title/3");
    await screen.findByRole("alert");
    await userEvent.setup().click(screen.getByRole("button", { name: "Sign out" }));
    expect(await screen.findByRole("button", { name: "Sign in" })).toBeTruthy();
    expect(window.location.pathname).toBe("/web/login");
  });

  it("still renders a public page with its own content", async () => {
    stubServer({ profiles: [anna], meFails: true });
    mount("/invite/tok");
    expect((await screen.findByRole("alert")).textContent).not.toContain("Your server ran into a problem");
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
  });
});
