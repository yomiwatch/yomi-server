import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { Household, Invitation, Library, Profile, User } from "../api/types";
import { forgetServerInfo } from "../auth";
import { copiedMs } from "../dialogs/ShareLinkDialog";
import { longDate } from "../events";
import { setLang } from "../i18n";

type Reply = [number, unknown?];

let routes: Record<string, (body: unknown) => Reply>;
let calls: string[];
let bodies: Record<string, unknown>;
let users: User[];
let invitations: Invitation[];

const daysFromNow = (d: number) => new Date(Date.now() + d * 86_400_000 - 3_600_000).toISOString();

const home: Household = { id: 1, name: "Home", profileCount: 2, deviceCount: 1, libraryIds: [1, 2] };
const deVries: Household = { id: 2, name: "Family de Vries", profileCount: 1, deviceCount: 0, libraryIds: [1] };
const libraries: Library[] = [
  { id: 1, kind: "movies", path: "/media/movies", itemCount: 3, scanning: false, progress: null, lastScanAt: null, lastScanResult: null },
  { id: 2, kind: "series", path: "/media/series", itemCount: 1, scanning: false, progress: null, lastScanAt: null, lastScanResult: null },
];
const profiles: Profile[] = [
  { id: 1, name: "Jesse", color: "amber", hasPin: false, householdId: 1, maxAge: null, kidsOnly: false, hideSpoilers: true, audioLanguage: "", subtitleMode: "off", subtitleLanguage: "" },
  { id: 2, name: "Daan", color: "blue", hasPin: false, householdId: 1, maxAge: null, kidsOnly: false, hideSpoilers: true, audioLanguage: "", subtitleMode: "off", subtitleLanguage: "" },
  { id: 5, name: "Lotte", color: "pink", hasPin: false, householdId: 2, maxAge: 12, kidsOnly: false, hideSpoilers: true, audioLanguage: "", subtitleMode: "off", subtitleLanguage: "" },
];

const user = (id: number, username: string, over: Partial<User> = {}): User => ({
  id,
  username,
  householdId: 1,
  profileId: null,
  canManage: false,
  isAdmin: false,
  createdAt: "2026-01-02T10:00:00Z",
  lastLoginAt: null,
  locked: false,
  ...over,
});

beforeEach(() => {
  calls = [];
  bodies = {};
  users = [
    user(1, "sanne", { canManage: true, isAdmin: true, lastLoginAt: new Date().toISOString() }),
    user(2, "daan", { profileId: 2 }),
    user(3, "tom"),
    user(4, "mark", { householdId: 2, locked: true }),
    user(7, "anna"),
  ];
  invitations = [
    {
      id: 9,
      label: "Grandma Lotte",
      householdId: 2,
      newHouseholdName: "",
      libraryIds: [],
      profileId: 5,
      canManage: false,
      createdAt: daysFromNow(-2),
      expiresAt: daysFromNow(5),
      createdBy: "jesse",
    },
  ];
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "sanne", isAdmin: true, mustChangePassword: false } }],
    "GET /settings": () => [200, { serverName: "Home server", customUrl: "", onboardingDone: true }],
    "GET /households": () => [200, [home, deVries]],
    "GET /profiles": () => [200, profiles],
    "GET /libraries": () => [200, libraries],
    "GET /users": () => [200, { users }],
    "GET /invitations": () => [200, { invitations }],
    "PUT /users/3": (b) => [200, { ...users[2], ...(b as object) }],
    "PUT /users/7/admin": (b) => [200, { ...users[4], ...(b as object) }],
    "POST /users/1/password-link": () => [200, { url: "https://yomi.example/password/abc123", expiresAt: daysFromNow(7) }],
    "DELETE /users/3": () => [204],
    "POST /invitations": () => [
      201,
      { invitation: { ...invitations[0], id: 10 }, url: "https://yomi.example/invite/newtoken" },
    ],
    "POST /invitations/9/reissue": () => [200, { url: "https://yomi.example/invite/again" }],
    "DELETE /invitations/9": () => [204],
  };
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const path = url.replace("/admin/api/v1", "");
    const method = init.method ?? "GET";
    const key = `${method} ${path}`;
    calls.push(key);
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    if (body !== undefined) bodies[key] = body;
    const handler = routes[key];
    const [code, data] = handler ? handler(body) : [404, { error: "not found", code: "not_found" }];
    return new Response(code === 204 ? null : JSON.stringify(data), { status: code, headers: { "Content-Type": "application/json" } });
  });
});

/** Navigator properties jsdom lacks (clipboard, share), removed after the test. */
const stubbed: string[] = [];
function stubNavigator(name: string, value: unknown) {
  Object.defineProperty(navigator, name, { value, configurable: true });
  stubbed.push(name);
}

afterEach(() => {
  for (const name of stubbed.splice(0)) delete (navigator as unknown as Record<string, unknown>)[name];
  cleanup();
  vi.unstubAllGlobals();
  forgetServerInfo();
  setLang("en");
  localStorage.clear();
});

function start() {
  window.history.replaceState(null, "", "/admin/users");
  render(() => <App />);
}

async function row(name: string): Promise<HTMLElement> {
  const li = (await screen.findByText(name, { selector: ".row-title-name" })).closest("li");
  if (!li) throw new Error(`no row for ${name}`);
  return li;
}

async function openInvite(): Promise<HTMLElement> {
  fireEvent.click(await screen.findByRole("button", { name: "Invite someone" }));
  return screen.findByRole("dialog", { name: "Invite someone" });
}

describe("Users", () => {
  it("lists the users by household with what the household sees", async () => {
    start();
    const home = await screen.findByRole("region", { name: "Home" });
    expect(await within(home).findByText("sanne")).toBeTruthy();
    expect(within(home).getByText("Sees: Movies, Series")).toBeTruthy();
    expect(within(home).getByText("daan")).toBeTruthy();
    expect(within(home).queryByText("mark")).toBeNull();
    const sanne = await row("sanne");
    expect(within(sanne).getByText(/Whole household/)).toBeTruthy();
    expect(within(sanne).getByText(/last active/)).toBeTruthy();
    expect(within(await row("daan")).getByText(/Profile Daan/)).toBeTruthy();
    expect(within(await row("tom")).getByText(/never signed in/)).toBeTruthy();

    const other = screen.getByRole("region", { name: "Family de Vries" });
    expect(within(other).getByText("Sees: Movies")).toBeTruthy();
    expect(within(other).getByText("mark")).toBeTruthy();
    expect(within(await row("mark")).getByText("Temporarily blocked")).toBeTruthy();
  });

  it("shows an open invitation with the days left and its own actions", async () => {
    start();
    const invite = await row("Grandma Lotte");
    expect(within(invite).getByText("Invitation open · 5 days left")).toBeTruthy();
    expect(within(invite).getByText(/Profile Lotte/)).toBeTruthy();
    expect(within(invite).getByRole("button", { name: "Share link again for Grandma Lotte" })).toBeTruthy();
    expect(within(invite).getByRole("button", { name: "Withdraw invitation for Grandma Lotte" })).toBeTruthy();
    expect(within(invite).queryByRole("button", { name: /Password link/ })).toBeNull();
    expect((within(invite).getByRole("switch") as HTMLButtonElement).disabled).toBe(true);
  });

  it("turns Manage household on with PUT /users/{id}", async () => {
    start();
    const tom = await row("tom");
    expect(within(tom).getByText("Manage household")).toBeTruthy();
    const sw = within(tom).getByRole("switch", { name: "tom can manage the household" });
    expect(sw.getAttribute("aria-checked")).toBe("false");
    fireEvent.click(sw);
    await waitFor(() => expect(bodies["PUT /users/3"]).toEqual({ householdId: 1, profileId: null, canManage: true }));
  });

  it("disables Manage household for a user of one profile", async () => {
    start();
    const daan = await row("daan");
    expect((within(daan).getByRole("switch", { name: "daan can manage the household" }) as HTMLButtonElement).disabled).toBe(true);
    expect((within(await row("sanne")).getByRole("switch", { name: "sanne can manage the household" }) as HTMLButtonElement).disabled).toBe(true); // your own row, like Server admin
  });

  it("grants Server admin with PUT /users/{id}/admin and shows it", async () => {
    start();
    const anna = await row("anna");
    expect(within(anna).getByText("Server admin")).toBeTruthy();
    const sw = within(anna).getByRole("switch", { name: "anna is a server admin" });
    expect(sw.getAttribute("aria-checked")).toBe("false");
    expect((sw as HTMLButtonElement).disabled).toBe(false);
    routes["GET /users"] = () => [200, { users: users.map((u) => (u.id === 7 ? { ...u, isAdmin: true } : u)) }];
    fireEvent.click(sw);
    await waitFor(() => expect(bodies["PUT /users/7/admin"]).toEqual({ isAdmin: true }));
    await waitFor(async () =>
      expect(within(await row("anna")).getByRole("switch", { name: "anna is a server admin" }).getAttribute("aria-checked")).toBe("true"),
    );
    expect(calls).not.toContain("PUT /users/7");
  });

  it("revokes Server admin of another admin", async () => {
    users[4] = { ...users[4], isAdmin: true };
    start();
    const sw = within(await row("anna")).getByRole("switch", { name: "anna is a server admin" });
    expect(sw.getAttribute("aria-checked")).toBe("true");
    fireEvent.click(sw);
    await waitFor(() => expect(bodies["PUT /users/7/admin"]).toEqual({ isAdmin: false }));
  });

  it("disables Server admin for a user of one profile and for yourself", async () => {
    start();
    const daan = within(await row("daan")).getByRole("switch", { name: "daan is a server admin" }) as HTMLButtonElement;
    expect(daan.disabled).toBe(true);
    const me = within(await row("sanne")).getByRole("switch", { name: "sanne is a server admin" }) as HTMLButtonElement;
    expect(me.getAttribute("aria-checked")).toBe("true");
    expect(me.disabled).toBe(true);
    expect((within(await row("tom")).getByRole("switch", { name: "tom is a server admin" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("shows a refused change of Server admin by its code", async () => {
    users[4] = { ...users[4], isAdmin: true };
    routes["PUT /users/7/admin"] = () => [409, { error: "last admin", code: "last_admin" }];
    start();
    fireEvent.click(within(await row("anna")).getByRole("switch", { name: "anna is a server admin" }));
    expect(await screen.findByText("The last server admin must stay a server admin and can't be removed.")).toBeTruthy();
  });

  it("has no Administrators link and explains Server admin in the intro", async () => {
    start();
    await row("sanne");
    expect(screen.queryByRole("link", { name: "Administrators" })).toBeNull();
    expect(document.querySelector(".page-intro")?.textContent).toContain("Server admin lets a user of a whole household use these admin pages too.");
  });

  it("shows the password link that was made", async () => {
    start();
    fireEvent.click(within(await row("sanne")).getByRole("button", { name: "Password link for sanne" }));
    const dialog = await screen.findByRole("dialog", { name: "Password link" });
    const field = within(dialog).getByRole("textbox", { name: "Link" }) as HTMLInputElement;
    expect(field.value).toBe("https://yomi.example/password/abc123");
    expect(calls).toContain("POST /users/1/password-link");
  });

  it("deletes a user after confirming", async () => {
    start();
    fireEvent.click(within(await row("tom")).getByRole("button", { name: "Delete tom" }));
    const confirm = await screen.findByRole("dialog", { name: "Delete user?" });
    expect(calls).not.toContain("DELETE /users/3");
    fireEvent.click(within(confirm).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(calls).toContain("DELETE /users/3"));
  });

  it("changes a user's profile in the dialog", async () => {
    routes["PUT /users/2"] = (b) => [200, { ...users[1], ...(b as object) }];
    start();
    fireEvent.click(within(await row("daan")).getByRole("button", { name: "Change daan" }));
    const dialog = await screen.findByRole("dialog", { name: "Change user" });
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Profile" }), { target: { value: "1" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /users/2"]).toEqual({ householdId: 1, profileId: 1, canManage: false }));
  });

  it("calls the household right Manage this household in the dialog", async () => {
    start();
    fireEvent.click(within(await row("tom")).getByRole("button", { name: "Change tom" }));
    const dialog = await screen.findByRole("dialog", { name: "Change user" });
    expect(within(dialog).getByLabelText("Manage this household")).toBeTruthy();
  });

  it("keeps a server admin on the whole household in the dialog", async () => {
    start();
    fireEvent.click(within(await row("sanne")).getByRole("button", { name: "Change sanne" }));
    const dialog = await screen.findByRole("dialog", { name: "Change user" });
    expect((within(dialog).getByRole("radio", { name: /One profile/ }) as HTMLInputElement).disabled).toBe(true);
    expect(within(dialog).getByText("A server admin always has the whole household. Turn Server admin off first.")).toBeTruthy();
  });

  it("doesn't let you change your own access in the dialog", async () => {
    start();
    fireEvent.click(within(await row("sanne")).getByRole("button", { name: "Change sanne" }));
    const dialog = await screen.findByRole("dialog", { name: "Change user" });
    expect((within(dialog).getByRole("radio", { name: /Whole household/ }) as HTMLInputElement).disabled).toBe(true);
    expect((within(dialog).getByRole("switch", { name: "Manage this household" }) as HTMLButtonElement).disabled).toBe(true);
    expect(
      within(dialog).getByText("You can't change your own access here: that would sign you out. Another server admin can."),
    ).toBeTruthy();
  });

  it("still lets you change someone else's access in the dialog", async () => {
    start();
    fireEvent.click(within(await row("tom")).getByRole("button", { name: "Change tom" }));
    const dialog = await screen.findByRole("dialog", { name: "Change user" });
    expect((within(dialog).getByRole("switch", { name: "Manage this household" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("shares the link of an open invitation again, and withdraws it", async () => {
    start();
    fireEvent.click(within(await row("Grandma Lotte")).getByRole("button", { name: "Share link again for Grandma Lotte" }));
    const dialog = await screen.findByRole("dialog", { name: "Share invitation" });
    expect((within(dialog).getByRole("textbox", { name: "Link" }) as HTMLInputElement).value).toBe("https://yomi.example/invite/again");
    // A reissued link keeps the invitation's expiry, not a fresh 7 days.
    expect(within(dialog).getByText(`Link made · single use · valid until ${longDate(invitations[0].expiresAt)}`)).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Share invitation" })).toBeNull());

    fireEvent.click(within(await row("Grandma Lotte")).getByRole("button", { name: "Withdraw invitation for Grandma Lotte" }));
    const confirm = await screen.findByRole("dialog", { name: "Withdraw invitation?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Withdraw" }));
    await waitFor(() => expect(calls).toContain("DELETE /invitations/9"));
  });
});

describe("Invite someone", () => {
  it("invites into a new household with its libraries", async () => {
    start();
    const dialog = await openInvite();
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Who is it for?" }), { target: { value: "Family Bakker" } });
    fireEvent.click(within(dialog).getByRole("radio", { name: "New household" }));
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Name" }), { target: { value: "Bakker" } });
    const series = within(dialog).getByRole("checkbox", { name: "Series" }) as HTMLInputElement;
    expect(series.checked).toBe(true);
    fireEvent.click(series);
    fireEvent.click(within(dialog).getByRole("button", { name: "Make link" }));
    await waitFor(() =>
      expect(bodies["POST /invitations"]).toEqual({
        label: "Family Bakker",
        householdId: null,
        newHouseholdName: "Bakker",
        libraryIds: [1],
        profileId: null,
        canManage: false,
      }),
    );
    const share = await screen.findByRole("dialog", { name: "Share invitation" });
    expect((within(share).getByRole("textbox", { name: "Link" }) as HTMLInputElement).value).toBe("https://yomi.example/invite/newtoken");
  });

  it("invites into an existing household for one profile", async () => {
    start();
    const dialog = await openInvite();
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Who is it for?" }), { target: { value: "Grandma" } });
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Choose household" }), { target: { value: "2" } });
    fireEvent.click(within(dialog).getByRole("radio", { name: "One profile" }));
    expect((within(dialog).getByRole("combobox", { name: "Profile" }) as HTMLSelectElement).value).toBe("5");
    expect((within(dialog).getByRole("switch") as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(within(dialog).getByRole("button", { name: "Make link" }));
    await waitFor(() =>
      expect(bodies["POST /invitations"]).toEqual({
        label: "Grandma",
        householdId: 2,
        newHouseholdName: "",
        libraryIds: [],
        profileId: 5,
        canManage: false,
      }),
    );
  });

  it("can't tie a new household to one profile", async () => {
    start();
    const dialog = await openInvite();
    expect((within(dialog).getByRole("radio", { name: "One profile" }) as HTMLInputElement).disabled).toBe(false);
    fireEvent.click(within(dialog).getByRole("radio", { name: "New household" }));
    expect((within(dialog).getByRole("radio", { name: "One profile" }) as HTMLInputElement).disabled).toBe(true);
    expect((within(dialog).getByRole("radio", { name: "Whole household" }) as HTMLInputElement).checked).toBe(true);
  });

  it("asks for a name before it makes a link", async () => {
    start();
    const dialog = await openInvite();
    fireEvent.click(within(dialog).getByRole("button", { name: "Make link" }));
    expect(await within(dialog).findByText("Enter a name.")).toBeTruthy();
    expect(calls).not.toContain("POST /invitations");
  });

  it("points to Settings while there is no address", async () => {
    routes["POST /invitations"] = () => [409, { error: "no address", code: "address_not_set" }];
    start();
    const dialog = await openInvite();
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Who is it for?" }), { target: { value: "Grandma" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Make link" }));
    const link = await within(dialog).findByRole("link", { name: "Settings" });
    expect(link.getAttribute("href")).toMatch(/\/settings\/network$/);
    expect(within(dialog).getByText(/There's no address for the web version yet/)).toBeTruthy();
  });
});

describe("Share link", () => {
  async function shareDialog(): Promise<HTMLElement> {
    start();
    fireEvent.click(within(await row("sanne")).getByRole("button", { name: "Password link for sanne" }));
    return screen.findByRole("dialog", { name: "Password link" });
  }

  it("says until when the link is valid, from the server", async () => {
    const dialog = await shareDialog();
    const until = longDate((routes["POST /users/1/password-link"]({}) as [number, { expiresAt: string }])[1].expiresAt);
    expect(within(dialog).getByText(`Link made · single use · valid until ${until}`)).toBeTruthy();
  });

  it("copies the link", async () => {
    const writeText = vi.fn(async () => {});
    stubNavigator("clipboard", { writeText });
    const dialog = await shareDialog();
    fireEvent.click(within(dialog).getByRole("button", { name: "Copy" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("https://yomi.example/password/abc123"));
    // The button itself says so (no line below it); screen readers hear it from a status.
    expect(await within(dialog).findByRole("button", { name: "Copied" })).toBeTruthy();
    expect(within(dialog).getAllByRole("status").some((s) => s.textContent === "Copied")).toBe(true);
    expect(within(dialog).queryByText("Press Ctrl+C / Cmd+C to copy.")).toBeNull();
  });

  it("says Copy again on the button after a moment", async () => {
    stubNavigator("clipboard", { writeText: vi.fn(async () => {}) });
    const dialog = await shareDialog();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      fireEvent.click(within(dialog).getByRole("button", { name: "Copy" }));
      await vi.waitFor(() => expect(within(dialog).getByRole("button", { name: "Copied" })).toBeTruthy());
      vi.advanceTimersByTime(copiedMs);
      expect(within(dialog).getByRole("button", { name: "Copy" })).toBeTruthy();
      expect(within(dialog).getAllByRole("status").some((s) => s.textContent === "Copied")).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });

  it("asks to copy by hand when copying fails", async () => {
    stubNavigator("clipboard", undefined);
    Object.defineProperty(document, "execCommand", { value: () => false, configurable: true });
    const dialog = await shareDialog();
    fireEvent.click(within(dialog).getByRole("button", { name: "Copy" }));
    expect(await within(dialog).findByText("Press Ctrl+C / Cmd+C to copy.")).toBeTruthy();
    expect(within(dialog).getByRole("button", { name: "Copy" })).toBeTruthy();
    Reflect.deleteProperty(document, "execCommand");
  });

  it("shows and hides the QR code", async () => {
    const dialog = await shareDialog();
    expect(within(dialog).queryByRole("img", { name: "QR code of the link" })).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "Show QR code" }));
    expect(within(dialog).getByRole("img", { name: "QR code of the link" })).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Hide QR code" }));
    expect(within(dialog).queryByRole("img", { name: "QR code of the link" })).toBeNull();
  });

  it("offers no Email link", async () => {
    const dialog = await shareDialog();
    expect(within(dialog).queryByRole("link", { name: "Email" })).toBeNull();
  });

  it("copies over plain http too, where navigator.clipboard is missing", async () => {
    stubNavigator("clipboard", undefined);
    const exec = vi.fn(() => true);
    Object.defineProperty(document, "execCommand", { value: exec, configurable: true });
    const dialog = await shareDialog();
    fireEvent.click(within(dialog).getByRole("button", { name: "Copy" }));
    expect(exec).toHaveBeenCalledWith("copy");
    expect(await within(dialog).findByRole("button", { name: "Copied" })).toBeTruthy();
    Reflect.deleteProperty(document, "execCommand");
  });

  it("hides Share without navigator.share and uses it when present", async () => {
    let dialog = await shareDialog();
    expect(within(dialog).queryByRole("button", { name: "Share" })).toBeNull();
    cleanup();

    const share = vi.fn(async () => {});
    stubNavigator("share", share);
    dialog = await shareDialog();
    fireEvent.click(within(dialog).getByRole("button", { name: "Share" }));
    await waitFor(() => expect(share).toHaveBeenCalledWith(expect.objectContaining({ url: "https://yomi.example/password/abc123" })));
  });
});
