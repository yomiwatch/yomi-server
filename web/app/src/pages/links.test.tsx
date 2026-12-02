import { cleanup, render, screen, waitFor } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createTvApi } from "@yomiwatch/sdk/api/tv";
import type { Profile } from "@yomiwatch/sdk/api/types";
import { createStorage } from "@yomiwatch/sdk/storage";
import App from "../App";
import { createWebApi } from "../api/web";
import type { InvitationInfo, Me } from "../api/types";
import { createWebSession } from "../state/session";
import { appLink, showAppLink } from "./openInApp";

const kids: Profile = { id: 3, name: "Kids", color: "purple", hasPin: true };
const DAY = 24 * 3600 * 1000;

function invitation(over: Partial<InvitationInfo> = {}): InvitationInfo {
  return {
    label: "Grandma",
    serverName: "Home server",
    household: { name: "Jansen" },
    newHouseholdName: "",
    profile: kids,
    invitedBy: "Sanne",
    expiresAt: new Date(Date.now() + 6 * DAY - 3600_000).toISOString(),
    ...over,
  };
}

const newMe: Me = {
  user: { id: 9, username: "grandma", householdId: 1, profileId: 3, canManage: false, isAdmin: false, mustChangePassword: false },
  household: { id: 1, name: "Jansen" },
  profile: kids,
};

interface Server {
  invitation?: InvitationInfo;
  invitationGone?: boolean;
  acceptError?: string;
  linkGone?: boolean;
  signedInAs?: "other";
}

function stubServer(s: Server) {
  vi.stubGlobal("scrollTo", () => {});
  const calls: { path: string; method: string; body: unknown }[] = [];
  let loggedIn = s.signedInAs === "other";
  const json = (status: number, body: unknown) =>
    Promise.resolve(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }));
  vi.stubGlobal("fetch", (input: string, init?: RequestInit) => {
    const path = String(input);
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ path, method: init?.method ?? "GET", body });
    if (path === "/api/v1/web/server") return json(200, { name: "Home server" });
    if (path === "/api/v1/web/me") {
      if (!loggedIn) return json(401, { code: "unauthorized" });
      return json(200, s.signedInAs === "other" ? { ...newMe, user: { ...newMe.user, id: 1 }, profile: null } : newMe);
    }
    if (path === "/api/v1/server") return json(200, { name: "Home server", version: "1", profiles: [kids] });
    if (path === "/api/v1/capabilities") return json(204, null);
    if (path === "/api/v1/web/invitations/tok") {
      return s.invitationGone ? json(410, { code: "invitation_invalid" }) : json(200, s.invitation ?? invitation());
    }
    if (path === "/api/v1/web/invitations/tok/accept") {
      if (s.acceptError) return json(s.acceptError === "rate_limited" ? 429 : 409, { code: s.acceptError });
      loggedIn = true;
      s.signedInAs = undefined;
      return json(201, { user: newMe.user });
    }
    if (path === "/api/v1/web/password-links/tok") {
      if (s.linkGone) return json(410, { code: "password_link_invalid" });
      if (init?.method === "POST") {
        loggedIn = true;
        s.signedInAs = undefined;
        return json(200, { user: newMe.user });
      }
      return json(200, { username: "grandma" });
    }
    return json(404, { code: "not_found" });
  });
  return calls;
}

function mount(path: string, tab: Record<string, string> = {}) {
  sessionStorage.clear();
  for (const [k, v] of Object.entries(tab)) sessionStorage.setItem(k, v);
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

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("invitation page", () => {
  it("shows who invited and for which profile", async () => {
    stubServer({});
    mount("/invite/tok");
    expect(await screen.findByRole("heading", { name: "Sanne invited you to watch along" })).toBeTruthy();
    expect(screen.getByText(/the server Home server/)).toBeTruthy();
    expect(screen.getByText("Profile Kids")).toBeTruthy();
    expect(screen.getByText(/Household Jansen · with PIN/)).toBeTruthy();
  });

  it("shows the whole household without a PIN marker", async () => {
    stubServer({ invitation: invitation({ profile: null }) });
    mount("/invite/tok");
    expect(await screen.findByText("Whole household")).toBeTruthy();
    expect(screen.getByText(/with the household below/)).toBeTruthy();
    expect(screen.queryByText(/with PIN/)).toBeNull();
  });

  it("shows the wordmark, not a typed name", async () => {
    stubServer({});
    mount("/invite/tok");
    expect(await screen.findByRole("img", { name: "Yomi" })).toBeTruthy();
    expect(screen.queryByText("Yomi", { selector: "span" })).toBeNull();
  });

  it("days left uses the plural form", async () => {
    stubServer({});
    mount("/invite/tok");
    expect(await screen.findByText(/valid for 6 more days\./)).toBeTruthy();
    cleanup();
    stubServer({ invitation: invitation({ expiresAt: new Date(Date.now() + 3600_000).toISOString() }) });
    mount("/invite/tok");
    expect(await screen.findByText(/valid for 1 more day\./)).toBeTruthy();
  });

  it("creates the account and continues to the PIN", async () => {
    const calls = stubServer({});
    mount("/invite/tok");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Choose a username"), "grandma");
    await user.type(screen.getByLabelText("Choose a password"), "lange-wachtzin");
    await user.click(screen.getByRole("button", { name: "Create account" }));
    expect(await screen.findByRole("heading", { name: "PIN for Kids" })).toBeTruthy();
    const accept = calls.find((c) => c.path === "/api/v1/web/invitations/tok/accept");
    expect(accept?.method).toBe("POST");
    expect(accept?.body).toEqual({ username: "grandma", password: "lange-wachtzin" });
  });

  it("a 9-character password is refused before sending", async () => {
    const calls = stubServer({});
    mount("/invite/tok");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Choose a username"), "grandma");
    await user.type(screen.getByLabelText("Choose a password"), "123456789");
    await user.click(screen.getByRole("button", { name: "Create account" }));
    expect((await screen.findByRole("alert")).textContent).toContain("That password is too short");
    expect(calls.some((c) => c.path.endsWith("/accept"))).toBe(false);
  });

  it("username_taken shows its message", async () => {
    stubServer({ acceptError: "username_taken" });
    mount("/invite/tok");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Choose a username"), "grandma");
    await user.type(screen.getByLabelText("Choose a password"), "lange-wachtzin");
    await user.click(screen.getByRole("button", { name: "Create account" }));
    expect((await screen.findByRole("alert")).textContent).toContain("That username is taken");
    expect((screen.getByLabelText("Choose a username") as HTMLInputElement).value).toBe("grandma");
  });

  it("an invalid invitation shows the message and a link to sign in", async () => {
    stubServer({ invitationGone: true });
    mount("/invite/tok");
    expect(await screen.findByText("This invitation no longer works. Ask for a new link.")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Sign in" }).getAttribute("href")).toBe("/web/login");
  });

  it("opens directly while signed in as someone else", async () => {
    stubServer({ signedInAs: "other" });
    mount("/invite/tok", { "yomi.profileSession": JSON.stringify({ userId: 1, profile: kids, token: "ys_old" }) });
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Choose a username"), "grandma");
    await user.type(screen.getByLabelText("Choose a password"), "lange-wachtzin");
    expect(sessionStorage.getItem("yomi.profileSession")).not.toBeNull();
    await user.click(screen.getByRole("button", { name: "Create account" }));
    expect(await screen.findByRole("heading", { name: "PIN for Kids" })).toBeTruthy();
    expect(sessionStorage.getItem("yomi.profileSession")).toBeNull();
  });
});

describe("password link page", () => {
  it("sets the password and signs in", async () => {
    const calls = stubServer({});
    mount("/password/tok");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { name: "New password for grandma" })).toBeTruthy();
    await user.type(screen.getByLabelText("New password"), "lange-wachtzin");
    await user.type(screen.getByLabelText("Repeat new password"), "lange-wachtzin");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("heading", { name: "PIN for Kids" })).toBeTruthy();
    const post = calls.find((c) => c.path === "/api/v1/web/password-links/tok" && c.method === "POST");
    expect(post?.body).toEqual({ password: "lange-wachtzin" });
  });

  it("refuses two different passwords", async () => {
    const calls = stubServer({});
    mount("/password/tok");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("New password"), "lange-wachtzin");
    await user.type(screen.getByLabelText("Repeat new password"), "other-passphrase");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect((await screen.findByRole("alert")).textContent).toContain("do not match");
    expect(calls.some((c) => c.method === "POST")).toBe(false);
  });

  it("password link invalid shows the message", async () => {
    stubServer({ linkGone: true });
    mount("/password/tok");
    await waitFor(() => expect(screen.getByText("This link no longer works. Ask for a new one.")).toBeTruthy());
    expect(screen.getByRole("link", { name: "Sign in" }).getAttribute("href")).toBe("/web/login");
  });
});

const IPHONE = "Mozilla/5.0 (iPhone; CPU iPhone OS 26_1 like Mac OS X)";

describe("open in the app", () => {
  it("builds the app link with the encoded origin", () => {
    expect(appLink("invite", "https://k7qm28.yomi.direct:8098", "tok_1")).toBe(
      "yomi://invite?server=https%3A%2F%2Fk7qm28.yomi.direct%3A8098&token=tok_1",
    );
  });

  it("shows the app link only on iPhone outside the home-screen app", () => {
    expect(showAppLink(IPHONE, false)).toBe(true);
    expect(showAppLink(IPHONE, true)).toBe(false);
    expect(showAppLink("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", false)).toBe(false);
  });

  it("invitation page shows 'Open in the app' on iPhone", async () => {
    stubServer({});
    vi.stubGlobal("navigator", { ...navigator, userAgent: IPHONE });
    mount("/invite/tok");
    const link = await screen.findByRole("link", { name: "Open in the app" });
    expect(link.getAttribute("href")).toBe(appLink("invite", location.origin, "tok"));
  });

  it("password-link page shows 'Open in the app' on iPhone", async () => {
    stubServer({});
    vi.stubGlobal("navigator", { ...navigator, userAgent: IPHONE });
    mount("/password/tok");
    const link = await screen.findByRole("link", { name: "Open in the app" });
    expect(link.getAttribute("href")).toBe(appLink("password", location.origin, "tok"));
  });

  it("no app link on other browsers", async () => {
    stubServer({});
    mount("/invite/tok");
    await screen.findByRole("heading", { name: "Sanne invited you to watch along" });
    expect(screen.queryByRole("link", { name: "Open in the app" })).toBeNull();
  });
});
