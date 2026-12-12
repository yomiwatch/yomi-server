import { cleanup, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ManagedHousehold, ManagedUser, RatingSystem } from "../api/types";
import { ageLabel } from "./ProfileDialog";
import { anna, json, mountApp, type Call, type Handler } from "../browse/test-server";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  Reflect.deleteProperty(navigator, "share");
});

const expiresAt = new Date(Date.now() + 5 * 86_400_000).toISOString();

const langs = { audioLanguage: "", subtitleMode: "off" as const, subtitleLanguage: "" };
const grandma = { id: 3, name: "Grandma", color: "pink", hasPin: false, maxAge: null, kidsOnly: false, hideSpoilers: true, ...langs };
const kid = { id: 4, name: "Kees", color: "blue", hasPin: true, maxAge: 12, kidsOnly: false, hideSpoilers: false, audioLanguage: "nl", subtitleMode: "always" as const, subtitleLanguage: "nl" };

function user(id: number, username: string, over: Partial<ManagedUser> = {}): ManagedUser {
  return { id, username, profileId: null, canManage: false, lastLoginAt: null, locked: false, self: false, isAdmin: false, ...over };
}

const base: ManagedHousehold = {
  household: { id: 1, name: "Jansen" },
  ages: [6, 12, 16],
  ratingSystem: { country: "NL", name: "Kijkwijzer", levels: [{ label: "AL", age: 0 }, { label: "6", age: 6 }, { label: "12", age: 12 }, { label: "16", age: 16 }, { label: "18", age: 18 }] },
  profiles: [grandma, kid],
  users: [
    user(8, "family", { canManage: true, self: true }),
    user(9, "mom", { canManage: true }),
    user(10, "grandpa", { profileId: 3 }),
    user(11, "aunt"),
  ],
  invitations: [{ id: 21, label: "Cousin Piet", profileId: 4, createdBy: "family", expiresAt }],
};

const stored = { stored: anna };

function server(extra: Handler = () => undefined, data: ManagedHousehold = base): { calls: Call[]; handler: Handler } {
  const calls: Call[] = [];
  const handler: Handler = (call) => {
    calls.push(call);
    if (call.path === "/api/v1/web/household" && call.method === "GET") return data;
    return extra(call);
  };
  return { calls, handler };
}

function open(extra?: Handler, data?: ManagedHousehold) {
  const s = server(extra, data);
  const all = mountApp("/account/household", s.handler, { ...stored, canManage: true });
  return { ...s, all };
}

// The account side also shows the signed-in username, so look for the list row.
const rowOf = (text: string) =>
  waitFor(() => {
    const li = screen.getAllByText(text).map((e) => e.closest("li")).find((x) => x !== null);
    if (!li) throw new Error(`no row for ${text}`);
    return li;
  });

describe("household", () => {
  it("shows an empty state, with a button, when there are no profiles", async () => {
    const { calls } = open(undefined, { ...base, profiles: [] });
    expect(await screen.findByText("No profiles yet")).toBeTruthy();
    expect(screen.getByText(/Add the first one/)).toBeTruthy();
    expect(calls.length).toBeGreaterThan(0);
    const user = userEvent.setup();
    const empty = screen.getByText("No profiles yet").closest(".hh-empty") as HTMLElement;
    await user.click(within(empty).getByRole("button", { name: "Add profile" }));
    expect(await screen.findByRole("dialog")).toBeTruthy();
  });

  it("lists profiles and users with their lines", async () => {
    open();
    expect(await screen.findByRole("heading", { name: "Household" })).toBeTruthy();
    expect(screen.queryByText(/decided by the server's administrator|turns on the manage right/)).toBeNull();
    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("Household");
    expect((await rowOf("Grandma")).textContent).toContain("No PIN");
    expect((await rowOf("Kees")).textContent).toContain("PIN, Up to age 12");
    const self = await rowOf("family");
    expect(self.textContent).toContain("Household, You");
    expect(self.textContent).toContain("May manage");
    expect((await rowOf("mom")).textContent).toContain("Household, Manages the household");
    expect((await rowOf("grandpa")).textContent).toContain("Profile Grandma");
    expect((await rowOf("aunt")).textContent).toContain("Household");
    // Open invitations sit in the users list, marked as sent.
    const piet = await rowOf("Cousin Piet");
    expect(piet.closest("ul")).toBe(self.closest("ul"));
    expect(piet.textContent).toContain("Profile Kees");
    expect(piet.textContent).toContain("Invitation sent");
  });

  it("opens for a server admin without the manage right and offers no actions on a server admin", async () => {
    const data: ManagedHousehold = { ...base, users: [user(8, "family", { self: true, isAdmin: true }), user(12, "root", { isAdmin: true }), user(11, "aunt")] };
    const s = server(undefined, data);
    mountApp("/account/household", s.handler, { ...stored, isAdmin: true });
    const root = await rowOf("root");
    expect(root.textContent).toContain("Server admin");
    expect(within(root).queryByRole("button", { name: "Edit root" })).toBeNull();
    expect(within(await rowOf("family")).queryByRole("button", { name: "Edit family" })).toBeNull();
    expect(within(await rowOf("aunt")).getByRole("button", { name: "Edit aunt" })).toBeTruthy();
  });

  it("adds a profile with a PIN and an age limit", async () => {
    const user = userEvent.setup();
    const s = open((c) => (c.method === "POST" ? json(201, { ...grandma, id: 5, name: "Nina" }) : undefined));
    await user.click(await screen.findByRole("button", { name: "Add profile" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), "Nina");
    await user.click(within(dialog).getByRole("radio", { name: "Blue" }));
    const age = within(dialog).getByLabelText("Age limit") as HTMLSelectElement;
    expect([...age.options].map((o) => o.textContent)).toEqual(["No limit", "Up to 6 years", "Up to 12 years", "Up to 16 years"]);
    expect(within(dialog).getByText(/Uses the Kijkwijzer age ratings/)).toBeTruthy();
    await user.selectOptions(age, "12");
    await user.click(within(dialog).getByRole("switch", { name: "PIN" }));
    const pin = within(dialog).getByLabelText("PIN", { selector: "input[type=password]" }) as HTMLInputElement;
    expect(pin.getAttribute("autocomplete")).toBe("one-time-code");
    expect(within(dialog).queryByLabelText(/Repeat/)).toBeNull();
    await user.type(pin, "1234");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(s.calls.find((c) => c.method === "POST")?.body).toEqual({ name: "Nina", color: "blue", hideSpoilers: true, ...langs, pin: "1234", maxAge: 12 }),
    );
    expect(s.calls.find((c) => c.method === "POST")?.path).toBe("/api/v1/web/household/profiles");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    // The profile choice learns of the new profile without a reload.
    await waitFor(() => expect(s.all.filter((c) => c.path === "/api/v1/server")).toHaveLength(2));
  });

  it("turns only titles for children on with an age limit of 6, and sends it only when switched off", async () => {
    const user = userEvent.setup();
    const s = open((c) => (c.method === "POST" ? json(201, { ...grandma, id: 5, name: "Nina" }) : undefined));
    await user.click(await screen.findByRole("button", { name: "Add profile" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), "Nina");
    const kids = within(dialog).getByRole("switch", { name: "Only titles for children" }) as HTMLInputElement;
    expect(kids.checked).toBe(false);
    await user.selectOptions(within(dialog).getByLabelText("Age limit"), "6");
    expect(kids.checked).toBe(true);
    await user.click(kids);
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(s.calls.find((c) => c.method === "POST")?.body).toMatchObject({ maxAge: 6, kidsOnly: false }));
  });

  it("edits a profile's hide-spoilers switch, saved with the profile", async () => {
    const user = userEvent.setup();
    const s = open((c) => (c.method === "PUT" ? json(204, null) : undefined));
    await user.click(await screen.findByRole("button", { name: "Edit Grandma" }));
    const dialog = await screen.findByRole("dialog");
    const toggle = within(dialog).getByRole("switch", { name: "Hide spoilers" }) as HTMLInputElement;
    expect(toggle.checked).toBe(true);
    expect(toggle.getAttribute("aria-describedby")).toBeTruthy();
    expect(document.getElementById(toggle.getAttribute("aria-describedby")!)?.textContent).toBe(
      "Episodes you have not watched show no image or description",
    );
    await user.click(toggle);
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(s.calls.find((c) => c.method === "PUT")?.body).toEqual({ name: "Grandma", color: "pink", maxAge: null, kidsOnly: false, hideSpoilers: false, ...langs }),
    );
    expect(s.calls.find((c) => c.method === "PUT")?.path).toBe("/api/v1/web/household/profiles/3");
  });

  it("sets the profile's audio language and subtitles", async () => {
    const user = userEvent.setup();
    const s = open((c) => (c.method === "PUT" ? json(204, null) : undefined));
    await user.click(await screen.findByRole("button", { name: "Edit Grandma" }));
    const dialog = await screen.findByRole("dialog");
    const audio = within(dialog).getByLabelText("Audio language") as HTMLSelectElement;
    expect(audio.value).toBe("");
    expect(audio.options[0].textContent).toBe("Original");
    expect([...audio.options].map((o) => o.value)).toContain("nl");
    expect(within(dialog).getByRole("option", { name: "Dutch" })).toBeTruthy();
    const mode = within(dialog).getByLabelText("Subtitles") as HTMLSelectElement;
    expect([...mode.options].map((o) => o.textContent)).toEqual(["Off", "Always", "Only when the audio is in another language"]);
    expect(mode.value).toBe("off");
    // The language only matters when subtitles are on.
    expect(within(dialog).queryByLabelText("Subtitle language")).toBeNull();
    await user.selectOptions(audio, "nl");
    await user.selectOptions(mode, "foreign");
    const subLang = within(dialog).getByLabelText("Subtitle language") as HTMLSelectElement;
    await user.selectOptions(subLang, "en");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(s.calls.find((c) => c.method === "PUT")?.body).toMatchObject({ audioLanguage: "nl", subtitleMode: "foreign", subtitleLanguage: "en" }),
    );
  });

  it("shows a profile's stored languages and clears the subtitle language when turned off", async () => {
    const user = userEvent.setup();
    const s = open((c) => (c.method === "PUT" ? json(204, null) : undefined));
    await user.click(await screen.findByRole("button", { name: "Edit Kees" }));
    const dialog = await screen.findByRole("dialog");
    expect((within(dialog).getByLabelText("Audio language") as HTMLSelectElement).value).toBe("nl");
    const mode = within(dialog).getByLabelText("Subtitles") as HTMLSelectElement;
    expect(mode.value).toBe("always");
    expect((within(dialog).getByLabelText("Subtitle language") as HTMLSelectElement).value).toBe("nl");
    await user.selectOptions(mode, "off");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(s.calls.find((c) => c.method === "PUT")?.body).toMatchObject({ audioLanguage: "nl", subtitleMode: "off", subtitleLanguage: "" }),
    );
  });

  it("shows a stored language that is not in the list", async () => {
    const user = userEvent.setup();
    const odd = { ...kid, id: 5, name: "Ida", audioLanguage: "is", subtitleLanguage: "ca" };
    const s = open((c) => (c.method === "PUT" ? json(204, null) : undefined), { ...base, profiles: [grandma, odd] });
    await user.click(await screen.findByRole("button", { name: "Edit Ida" }));
    const dialog = await screen.findByRole("dialog");
    const audio = within(dialog).getByLabelText("Audio language") as HTMLSelectElement;
    expect(audio.value).toBe("is");
    expect(audio.selectedOptions[0].textContent).toBe("Icelandic");
    const subLang = within(dialog).getByLabelText("Subtitle language") as HTMLSelectElement;
    expect(subLang.value).toBe("ca");
    expect(subLang.selectedOptions[0].textContent).toBe("Catalan");
    // Saving without a change keeps them.
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(s.calls.find((c) => c.method === "PUT")?.body).toMatchObject({ audioLanguage: "is", subtitleMode: "always", subtitleLanguage: "ca" }),
    );
  });

  it("shows the switch off for a profile that shows spoilers", async () => {
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole("button", { name: "Edit Kees" }));
    expect((within(await screen.findByRole("dialog")).getByRole("switch", { name: "Hide spoilers" }) as HTMLInputElement).checked).toBe(false);
  });

  it("delete confirmation lists the users and TVs that go with the profile", async () => {
    const user = userEvent.setup();
    const s = open((c) => {
      if (c.path === "/api/v1/web/household/profiles/3/dependents") return { users: [{ id: 10, username: "grandpa" }], devices: [{ id: 3, name: "Tv bedroom" }] };
      if (c.method === "DELETE") return json(204, null);
      return undefined;
    });
    await user.click(await screen.findByRole("button", { name: "Edit Grandma" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete" }));
    const ask = await screen.findByRole("dialog", { name: "Delete profile Grandma?" });
    expect(await within(ask).findByText("grandpa")).toBeTruthy();
    expect(within(ask).getByText("Tv bedroom")).toBeTruthy();
    expect(s.calls.some((c) => c.method === "DELETE")).toBe(false);
    await user.click(within(ask).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(s.calls.some((c) => c.method === "DELETE" && c.path === "/api/v1/web/household/profiles/3")).toBe(true));
  });

  it("shows an error instead of an empty confirmation when the dependents fail", async () => {
    const user = userEvent.setup();
    open((c) => (c.path.endsWith("/dependents") ? json(500, { code: "internal" }) : undefined));
    await user.click(await screen.findByRole("button", { name: "Edit Grandma" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete" }));
    const ask = await screen.findByRole("dialog", { name: "Delete profile Grandma?" });
    expect(await within(ask).findByRole("alert")).toBeTruthy();
    expect(within(ask).queryByRole("button", { name: "Delete" })).toBeNull();
  });

  it("edits a user to one profile", async () => {
    const user = userEvent.setup();
    const s = open((c) => (c.method === "PUT" ? user_(11, 4) : undefined));
    await user.click(await screen.findByRole("button", { name: "Edit aunt" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("radio", { name: "One profile" }));
    await user.selectOptions(within(dialog).getByRole("combobox", { name: "Profile" }), "Kees");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(s.calls.find((c) => c.method === "PUT")?.body).toEqual({ profileId: 4 }));
    expect(s.calls.find((c) => c.method === "PUT")?.path).toBe("/api/v1/web/household/users/11");
  });

  it("offers a password link for a user and shows it", async () => {
    const user = userEvent.setup();
    open((c) => (c.path.endsWith("/password-link") ? { url: "https://yomi.example/password/abc", expiresAt } : undefined));
    await user.click(await screen.findByRole("button", { name: "Edit aunt" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Password link" }));
    expect(await screen.findByDisplayValue("https://yomi.example/password/abc")).toBeTruthy();
  });

  it("says a password link cannot be revoked, an invitation can", async () => {
    const user = userEvent.setup();
    open((c) => (c.path.endsWith("/password-link") ? { url: "https://yomi.example/password/abc", expiresAt } : undefined));
    await user.click(await screen.findByRole("button", { name: "Edit aunt" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Password link" }));
    await screen.findByDisplayValue("https://yomi.example/password/abc");
    expect(screen.queryByText(/revoke/)).toBeNull();
    expect(screen.getByText(/Works once/)).toBeTruthy();
  });

  it("does not add a profile with a PIN that is not 4 digits", async () => {
    const user = userEvent.setup();
    const s = open();
    await user.click(await screen.findByRole("button", { name: "Add profile" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), "Nina");
    await user.click(within(dialog).getByRole("switch", { name: "PIN" }));
    await user.type(within(dialog).getByLabelText("PIN", { selector: "input[type=password]" }), "12");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await within(dialog).findByText("A PIN is 4 digits.")).toBeTruthy();
    expect(s.calls.some((c) => c.method === "POST")).toBe(false);
  });

  it("changes a PIN at once, in its own dialog with one field", async () => {
    const user = userEvent.setup();
    const s = open((c) => (c.method === "PUT" ? json(204, null) : undefined));
    await user.click(await screen.findByRole("button", { name: "Edit Kees" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("PIN is set")).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "Change PIN" }));
    const pinDialog = await screen.findByRole("dialog", { name: "Change PIN" });
    expect(pinDialog.querySelectorAll("input")).toHaveLength(1);
    await user.type(within(pinDialog).getByLabelText("PIN"), "4321");
    await user.click(within(pinDialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(s.calls.find((c) => c.method === "PUT" && c.path.endsWith("/profiles/4/pin"))?.body).toEqual({ pin: "4321" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Change PIN" })).toBeNull());
  });

  it("removes a PIN after asking, when its switch is turned off", async () => {
    const user = userEvent.setup();
    const s = open((c) => (c.method === "DELETE" ? json(204, null) : undefined));
    await user.click(await screen.findByRole("button", { name: "Edit Kees" }));
    const dialog = await screen.findByRole("dialog");
    const toggle = within(dialog).getByRole("switch", { name: "PIN" }) as HTMLInputElement;
    expect(toggle.checked).toBe(true);
    await user.click(toggle);
    expect(toggle.checked).toBe(true);
    const ask = await screen.findByRole("dialog", { name: "Remove PIN?" });
    expect(s.calls.some((c) => c.method === "DELETE")).toBe(false);
    await user.click(within(ask).getByRole("button", { name: "Remove PIN" }));
    await waitFor(() => expect(s.calls.some((c) => c.method === "DELETE" && c.path.endsWith("/profiles/4/pin"))).toBe(true));
    await waitFor(() => expect(toggle.checked).toBe(false));
  });

  it("offers no actions on another managing user", async () => {
    open();
    const row = await rowOf("mom");
    expect(within(row).queryAllByRole("button")).toHaveLength(0);
    expect(within(row).queryAllByRole("link")).toHaveLength(0);
    expect(within(row).getByText("May manage")).toBeTruthy();
  });

  it("self row links to the password page", async () => {
    open();
    const row = await rowOf("family");
    expect(within(row).queryAllByRole("button")).toHaveLength(0);
    expect(within(row).getByRole("link", { name: "Password" }).getAttribute("href")).toBe("/web/account/password");
  });

  it("invites for one profile and shows the share options", async () => {
    const user = userEvent.setup();
    const url = "https://yomi.example/invite/abc";
    const s = open((c) =>
      c.method === "POST" ? json(201, { invitation: { id: 30, label: "Grandma", profileId: 4, createdBy: "family", expiresAt }, url }) : undefined,
    );
    await user.click(await screen.findByRole("button", { name: "Invite someone" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/A new household can only be made by the server's administrator/)).toBeTruthy();
    await user.type(within(dialog).getByLabelText("Who is it for?"), "Grandma");
    await user.click(within(dialog).getByRole("radio", { name: /One profile/ }));
    await user.selectOptions(within(dialog).getByRole("combobox", { name: "Profile" }), "Kees");
    await user.click(within(dialog).getByRole("button", { name: "Create link" }));
    expect(await screen.findByDisplayValue(url)).toBeTruthy();
    expect(s.calls.find((c) => c.method === "POST")?.body).toEqual({ label: "Grandma", profileId: 4 });
    const shared = screen.getByRole("dialog");
    expect(within(shared).queryByRole("button", { name: "Share" })).toBeNull();
    expect(within(shared).queryByRole("link", { name: "Email" })).toBeNull();
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    await user.click(within(shared).getByRole("button", { name: "Copy" }));
    expect(writeText).toHaveBeenCalledWith(url);
    await waitFor(() => expect(within(shared).getByRole("status").textContent).toBe("Copied"));
    // The button says "Copy" again after a moment.
    await waitFor(() => expect(within(shared).getByRole("status").textContent).toBe(""), { timeout: 3500 });
    expect(within(shared).getByText(/It works once, until/)).toBeTruthy();
    expect(within(shared).queryByText(/7 days/)).toBeNull();
    await user.click(within(shared).getByRole("button", { name: "Show QR code" }));
    expect(shared.querySelector("svg.share-qr-code")).not.toBeNull();
    await user.click(within(shared).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("shows Share where the browser can share", async () => {
    const user = userEvent.setup();
    const share = vi.fn(async () => {});
    Object.defineProperty(navigator, "share", { value: share, configurable: true });
    open((c) => (c.path.endsWith("/reissue") ? { url: "https://yomi.example/invite/new" } : undefined));
    await user.click(await screen.findByRole("button", { name: "Share link again for Cousin Piet" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(await within(dialog).findByRole("button", { name: "Share" }));
    expect(share).toHaveBeenCalled();
  });

  it("never offers the manage right or libraries", async () => {
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole("button", { name: "Invite someone" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).queryByText(/Manage household/i)).toBeNull();
    expect(dialog.querySelectorAll("input[type=checkbox]")).toHaveLength(0);
  });

  it("revokes an open invitation", async () => {
    const user = userEvent.setup();
    const s = open((c) => (c.method === "DELETE" ? json(204, null) : undefined));
    await user.click(await screen.findByRole("button", { name: "Revoke Cousin Piet" }));
    expect(s.calls.some((c) => c.method === "DELETE")).toBe(false);
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Revoke" }));
    await waitFor(() => expect(s.calls.some((c) => c.method === "DELETE" && c.path === "/api/v1/web/household/invitations/21")).toBe(true));
  });

  it("reshares an open invitation with the new url", async () => {
    const user = userEvent.setup();
    const s = open((c) => (c.path.endsWith("/reissue") ? { url: "https://yomi.example/invite/new" } : undefined));
    await user.click(await screen.findByRole("button", { name: "Share link again for Cousin Piet" }));
    expect(await screen.findByDisplayValue("https://yomi.example/invite/new")).toBeTruthy();
    expect(s.calls.find((c) => c.method === "POST")?.path).toBe("/api/v1/web/household/invitations/21/reissue");
  });

  it("a non-manager is sent to /account", async () => {
    const s = server();
    mountApp("/account/household", s.handler, { ...stored, canManage: false });
    expect(await screen.findByRole("heading", { name: "Paired devices" })).toBeTruthy();
    expect(window.location.pathname).not.toBe("/web/account/household");
    expect(s.calls.some((c) => c.path === "/api/v1/web/household" && c.method === "GET")).toBe(false);
  });
});

function user_(id: number, profileId: number | null): ManagedUser {
  return user(id, "aunt", { profileId });
}

describe("ageLabel", () => {
  const us: RatingSystem = {
    country: "US",
    name: "MPA / TV Parental Guidelines",
    levels: [
      { label: "G / TV-Y / TV-G", age: 0 },
      { label: "TV-Y7", age: 7 },
      { label: "PG-13", age: 13 },
      { label: "NC-17", age: 18 },
    ],
  };

  it("names the level as the admin screen does", () => {
    expect(ageLabel(us, 13)).toBe("Up to PG-13 (13 years)");
    // An age without a level of its own takes the nearest lower one.
    expect(ageLabel(us, 9)).toBe("Up to TV-Y7 (9 years)");
    expect(ageLabel(base.ratingSystem, 12)).toBe("Up to 12 years");
  });
});
