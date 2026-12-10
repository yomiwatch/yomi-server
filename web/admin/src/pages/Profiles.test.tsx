import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { Device, Household, Library, Profile, RatingSystem, User } from "../api/types";
import { setLang } from "../i18n";
import { forgetServerInfo } from "../auth";
import { meta } from "../test-meta";

type Reply = [number, unknown?];

/** Opens the page's "Add" menu and chooses `item` ("Profile" or "Household"). */
async function chooseAdd(item: "Profile" | "Household") {
  fireEvent.click(await screen.findByRole("button", { name: "Add" }));
  fireEvent.click(within(screen.getByRole("menu")).getByRole("menuitem", { name: item }));
}

let routes: Record<string, (body: unknown) => Reply>;
let calls: string[];
let bodies: Record<string, unknown>;
let households: Household[];
let profiles: Profile[];

const home: Household = { id: 1, name: "Home", profileCount: 3, deviceCount: 2, libraryIds: [] };
const deVries: Household = { id: 2, name: "Family de Vries", profileCount: 2, deviceCount: 1, libraryIds: [] };
const grandma: Household = { id: 3, name: "Grandma", profileCount: 0, deviceCount: 0, libraryIds: [] };

const homeProfiles: Profile[] = [
  { id: 1, name: "Jesse", color: "amber", hasPin: false, householdId: 1, maxAge: null, kidsOnly: false, hideSpoilers: true, audioLanguage: "", subtitleMode: "off", subtitleLanguage: "" },
  { id: 2, name: "Daan", color: "blue", hasPin: true, householdId: 1, maxAge: null, kidsOnly: false, hideSpoilers: true, audioLanguage: "", subtitleMode: "off", subtitleLanguage: "" },
  { id: 3, name: "Kids", color: "purple", hasPin: false, householdId: 1, maxAge: 9, kidsOnly: true, hideSpoilers: true, audioLanguage: "", subtitleMode: "off", subtitleLanguage: "" },
];

const deVriesProfiles: Profile[] = [
  { id: 4, name: "Mark", color: "green", hasPin: false, householdId: 2, maxAge: null, kidsOnly: false, hideSpoilers: true, audioLanguage: "", subtitleMode: "off", subtitleLanguage: "" },
  { id: 5, name: "Lotte", color: "pink", hasPin: false, householdId: 2, maxAge: 12, kidsOnly: false, hideSpoilers: true, audioLanguage: "", subtitleMode: "off", subtitleLanguage: "" },
];

const device = (id: number, name: string, householdId: number): Device => ({
  id,
  name,
  householdId,
  lockedProfileId: null,
  createdAt: "2026-01-02T10:00:00Z",
  lastSeen: "2026-11-20T10:00:00Z",
  capabilities: null,
  activeFailures: 0,
  lastFailedAt: null,
  pairedBy: null,
});

const usRatings: RatingSystem = {
  country: "US",
  name: "MPA",
  levels: [
    { label: "G", age: 0 },
    { label: "TV-Y7", age: 7 },
    { label: "PG", age: 10 },
    { label: "PG-13", age: 13 },
    { label: "R", age: 17 },
    { label: "NC-17", age: 18 },
  ],
};

/** The server rates by the US systems. */
function usCountry() {
  routes["GET /settings"] = () => [200, { serverName: "Home server", customUrl: "", onboardingDone: true, ratingCountry: "US" }];
  routes["GET /rating-systems"] = () => [200, [usRatings]];
}

const devices: Device[] = [device(7, "Philips De Vries", 2), device(8, "Living room", 1), device(9, "Bedroom", 1)];

beforeEach(() => {
  calls = [];
  bodies = {};
  households = [home, deVries];
  profiles = [...homeProfiles, ...deVriesProfiles];
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }],
    "GET /settings": () => [200, { serverName: "Home server", customUrl: "", onboardingDone: true }],
    "GET /households": () => [200, households],
    "GET /profiles": () => [200, profiles],
    "GET /devices": () => [200, devices],
    "POST /profiles": (b) => [201, { id: 10, color: "amber", householdId: 1, maxAge: null, hideSpoilers: true, ...(b as object), hasPin: true }],
    "PUT /profiles/1": () => [204],
    "PUT /profiles/3": () => [204],
    "PUT /profiles/2/pin": () => [204],
    "DELETE /profiles/2/pin": () => [204],
  };
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const path = url.replace("/admin/api/v1", "");
    const method = init.method ?? "GET";
    const key = `${method} ${path}`;
    calls.push(key);
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    if (body !== undefined) bodies[key] = body;
    // Nothing is deleted along with a profile, unless a test says so.
    const handler = routes[key] ?? (/^GET \/profiles\/\d+\/dependents$/.test(key) ? () => [200, { users: [], devices: [] }] : undefined);
    const [code, data] = handler ? handler(body) : [404, { error: "not found", code: "not_found" }];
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
  window.history.replaceState(null, "", "/admin/profiles");
  render(() => <App />);
}

function oneHousehold() {
  households = [{ ...home }];
  profiles = [...homeProfiles];
}

/** The list row of a profile. */
async function row(name: string): Promise<HTMLElement> {
  const text = await screen.findByText(name);
  const li = text.closest("li");
  if (!li) throw new Error(`no row for ${name}`);
  return li;
}

/** A PIN input (not the switch, which is also labelled "PIN"). */
function pinInput(scope: HTMLElement, label: "PIN" | "Repeat PIN"): HTMLInputElement {
  return within(scope).getByLabelText(label, { selector: "input" }) as HTMLInputElement;
}

async function openEdit(name: string): Promise<HTMLElement> {
  fireEvent.click(within(await row(name)).getByRole("button", { name: `Edit ${name}` }));
  return screen.findByRole("dialog", { name: "Edit profile" });
}

describe("Profiles", () => {
  it("groups the profiles by household with two households", async () => {
    start();
    const home = await screen.findByRole("region", { name: "Home" });
    expect(await within(home).findByText("Jesse")).toBeTruthy();
    expect(within(home).getByText("Daan")).toBeTruthy();
    expect(within(home).queryByText("Lotte")).toBeNull();
    expect(within(home).getByText(meta("2 TVs", "3 profiles"))).toBeTruthy();

    const other = screen.getByRole("region", { name: "Family de Vries" });
    expect(within(other).getByText("Lotte")).toBeTruthy();
    expect(within(other).getByText(meta("1 TV", "2 profiles"))).toBeTruthy();
    expect(within(other).getByRole("button", { name: "Edit household" })).toBeTruthy();

    const add = screen.getByRole("button", { name: "Add" });
    expect(add.getAttribute("aria-haspopup")).toBe("menu");
    fireEvent.click(add);
    const menu = screen.getByRole("menu", { name: "Add" });
    expect(within(menu).getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Profile", "Household"]);
  });

  it("shows the household also when it is the only one, and it can be renamed", async () => {
    oneHousehold();
    routes["PUT /households/1"] = () => [200, { ...home, name: "Huize Jansen" }];
    start();
    const home = await screen.findByRole("region", { name: "Home" });
    expect(await within(home).findByText("Jesse")).toBeTruthy();
    expect(within(home).getByText(meta("2 TVs", "3 profiles"))).toBeTruthy();
    expect(screen.getByText(/^Profiles belong to a household/)).toBeTruthy();
    fireEvent.click(within(home).getByRole("button", { name: "Edit household" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit household" });
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Household name" }), { target: { value: "Huize Jansen" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /households/1"]).toEqual({ name: "Huize Jansen" }));
  });

  it("can't delete the only household", async () => {
    households = [{ ...grandma }];
    profiles = [];
    start();
    const only = await screen.findByRole("region", { name: "Grandma" });
    fireEvent.click(within(only).getByRole("button", { name: "Edit household" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit household" });
    await waitFor(() => expect(calls).toContain("GET /devices"));
    const del = within(dialog).getByRole("button", { name: "Delete" }) as HTMLButtonElement;
    await waitFor(() => expect(within(dialog).getByText("The last household can't be deleted.")).toBeTruthy());
    expect(del.disabled).toBe(true);
  });

  it("shows the age limit as a chip and the PIN with a lock", async () => {
    start();
    expect(within(await row("Lotte")).getByText("up to 12")).toBeTruthy();
    expect(within(await row("Mark")).queryByText(/up to/)).toBeNull();
    expect(within(await row("Daan")).getByRole("img", { name: "PIN on" })).toBeTruthy();
    expect(within(await row("Jesse")).queryByRole("img", { name: "PIN on" })).toBeNull();
  });

  it("labels age limits with the rating country's labels", async () => {
    usCountry();
    profiles = [...profiles, { id: 6, name: "Noor", color: "lime", hasPin: false, householdId: 2, maxAge: 13, kidsOnly: false, hideSpoilers: true, audioLanguage: "", subtitleMode: "off", subtitleLanguage: "" }];
    start();
    // Exact label, else the nearest lower one (12: PG).
    await waitFor(async () => expect(within(await row("Noor")).getByText("up to PG-13")).toBeTruthy());
    expect(within(await row("Lotte")).getByText("up to PG")).toBeTruthy();

    const dialog = await openEdit("Lotte");
    const select = within(dialog).getByRole("combobox", { name: "Age limit" }) as HTMLSelectElement;
    expect(Array.from(select.options).map((o) => [o.value, o.textContent])).toEqual([
      ["", "No limit"],
      ["7", "Up to TV-Y7 (7 years)"],
      ["10", "Up to PG (10 years)"],
      ["12", "Up to PG (12 years)"],
      ["13", "Up to PG-13 (13 years)"],
      ["17", "Up to R (17 years)"],
    ]);
    expect(select.value).toBe("12");
    expect(
      within(dialog).getByText(
        "Uses the MPA age ratings (United States). This profile doesn't see titles above this age, nor titles without a rating.",
      ),
    ).toBeTruthy();
  });

  it("shows plain ages and a country-neutral hint while the rating systems are unknown", async () => {
    start();
    const dialog = await openEdit("Lotte");
    const select = within(dialog).getByRole("combobox", { name: "Age limit" }) as HTMLSelectElement;
    expect(Array.from(select.options).map((o) => o.textContent)).toEqual([
      "No limit",
      "Up to 6 years",
      "Up to 9 years",
      "Up to 12 years",
      "Up to 14 years",
      "Up to 16 years",
    ]);
    expect(within(dialog).getByText("This profile doesn't see titles above this age, nor titles without a rating.")).toBeTruthy();
    expect(within(dialog).queryByText(/Kijkwijzer/)).toBeNull();
    expect(within(dialog).getByText("Asks for 4 digits when this profile is chosen on the TV.")).toBeTruthy();
  });

  it("adds a profile with a PIN and posts the pin", async () => {
    oneHousehold();
    start();
    await row("Jesse");
    await chooseAdd("Profile");
    const dialog = await screen.findByRole("dialog", { name: "Add profile" });
    expect(within(dialog).queryByRole("combobox", { name: "Household" })).toBeNull();

    fireEvent.input(within(dialog).getByRole("textbox", { name: "Name" }), { target: { value: "Noor" } });
    fireEvent.click(within(dialog).getByRole("switch", { name: "PIN" }));
    const pin = pinInput(dialog, "PIN");
    expect(pin.type).toBe("password");
    expect(pin.getAttribute("inputmode")).toBe("numeric");
    expect(pin.getAttribute("autocomplete")).toBe("one-time-code");
    expect(pinInput(dialog, "Repeat PIN").getAttribute("autocomplete")).toBe("one-time-code");
    expect(pin.getAttribute("maxlength")).toBe("4");
    fireEvent.input(pin, { target: { value: "1234" } });
    fireEvent.input(pinInput(dialog, "Repeat PIN"), { target: { value: "1234" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add profile" }));

    await waitFor(() => expect(calls).toContain("POST /profiles"));
    // Green: the first colour no profile uses yet.
    expect(bodies["POST /profiles"]).toEqual({ name: "Noor", color: "green", pin: "1234" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("does not add a profile with mismatched PINs", async () => {
    oneHousehold();
    start();
    await row("Jesse");
    await chooseAdd("Profile");
    const dialog = await screen.findByRole("dialog", { name: "Add profile" });
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Name" }), { target: { value: "Noor" } });
    fireEvent.click(within(dialog).getByRole("switch", { name: "PIN" }));
    fireEvent.input(pinInput(dialog, "PIN"), { target: { value: "1234" } });
    fireEvent.input(pinInput(dialog, "Repeat PIN"), { target: { value: "4321" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add profile" }));
    expect(await within(dialog).findByText("The PINs don't match.")).toBeTruthy();
    expect(calls).not.toContain("POST /profiles");
  });

  it("chooses the household when adding with several households", async () => {
    start();
    await row("Jesse");
    await chooseAdd("Profile");
    const dialog = await screen.findByRole("dialog", { name: "Add profile" });
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Name" }), { target: { value: "Noor" } });
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Household" }), { target: { value: "2" } });
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Age limit" }), { target: { value: "6" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add profile" }));
    await waitFor(() => expect(calls).toContain("POST /profiles"));
    expect(bodies["POST /profiles"]).toEqual({ name: "Noor", color: "coral", householdId: 2, maxAge: 6 });
  });

  it("edits maxAge to 9 and sends only that in PUT", async () => {
    start();
    const dialog = await openEdit("Jesse");
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Age limit" }), { target: { value: "9" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toContain("PUT /profiles/1"));
    expect(bodies["PUT /profiles/1"]).toEqual({ maxAge: 9 });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("sends maxAge null when the limit is removed", async () => {
    start();
    const dialog = await openEdit("Kids");
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Age limit" }), { target: { value: "" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toContain("PUT /profiles/3"));
    expect(bodies["PUT /profiles/3"]).toEqual({ maxAge: null });
  });

  it("switches hide spoilers off and sends only that in PUT", async () => {
    start();
    const dialog = await openEdit("Jesse");
    const sw = within(dialog).getByRole("switch", { name: "Hide spoilers" });
    expect(sw.getAttribute("aria-checked")).toBe("true");
    expect(within(dialog).getByText("Episodes you have not watched show no image or description")).toBeTruthy();
    fireEvent.click(sw);
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toContain("PUT /profiles/1"));
    expect(bodies["PUT /profiles/1"]).toEqual({ hideSpoilers: false });
  });

  it("adds a profile with hide spoilers on by default and sends it only when off", async () => {
    start();
    await row("Jesse");
    await chooseAdd("Profile");
    const dialog = await screen.findByRole("dialog", { name: "Add profile" });
    expect(within(dialog).getByRole("switch", { name: "Hide spoilers" }).getAttribute("aria-checked")).toBe("true");
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Name" }), { target: { value: "Noor" } });
    fireEvent.click(within(dialog).getByRole("switch", { name: "Hide spoilers" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Add profile" }));
    await waitFor(() => expect(calls).toContain("POST /profiles"));
    expect(bodies["POST /profiles"]).toMatchObject({ name: "Noor", hideSpoilers: false });
  });

  it("turns only titles for children on with an age limit of 9 when adding, until it is switched by hand", async () => {
    start();
    await row("Jesse");
    await chooseAdd("Profile");
    const dialog = await screen.findByRole("dialog", { name: "Add profile" });
    const sw = () => within(dialog).getByRole("switch", { name: "Only titles for children" });
    const age = within(dialog).getByRole("combobox", { name: "Age limit" }) as HTMLSelectElement;
    expect(sw().getAttribute("aria-checked")).toBe("false");
    fireEvent.change(age, { target: { value: "9" } });
    expect(sw().getAttribute("aria-checked")).toBe("true");
    fireEvent.change(age, { target: { value: "12" } });
    expect(sw().getAttribute("aria-checked")).toBe("false");
    fireEvent.click(sw()); // on by hand: stays on
    fireEvent.change(age, { target: { value: "16" } });
    expect(sw().getAttribute("aria-checked")).toBe("true");
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Name" }), { target: { value: "Noor" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add profile" }));
    await waitFor(() => expect(calls).toContain("POST /profiles"));
    expect(bodies["POST /profiles"]).toMatchObject({ name: "Noor", maxAge: 16, kidsOnly: true });
  });

  it("switches only titles for children off and sends only that in PUT", async () => {
    start();
    const dialog = await openEdit("Kids");
    const sw = within(dialog).getByRole("switch", { name: "Only titles for children" });
    expect(sw.getAttribute("aria-checked")).toBe("true");
    fireEvent.click(sw);
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toContain("PUT /profiles/3"));
    expect(bodies["PUT /profiles/3"]).toEqual({ kidsOnly: false });
  });

  it("shows the language selects and sends only the changed fields in PUT", async () => {
    start();
    const dialog = await openEdit("Jesse");
    const audio = within(dialog).getByRole("combobox", { name: "Audio language" }) as HTMLSelectElement;
    expect(audio.value).toBe("");
    expect(within(audio).getByRole("option", { name: "Original" })).toBeTruthy();
    const mode = within(dialog).getByRole("combobox", { name: "Subtitles" }) as HTMLSelectElement;
    expect(mode.value).toBe("off");
    expect(within(dialog).queryByRole("combobox", { name: "Subtitle language" })).toBeNull();
    fireEvent.change(audio, { target: { value: "nl" } });
    fireEvent.change(mode, { target: { value: "foreign" } });
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Subtitle language" }), { target: { value: "en" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toContain("PUT /profiles/1"));
    expect(bodies["PUT /profiles/1"]).toEqual({ audioLanguage: "nl", subtitleMode: "foreign", subtitleLanguage: "en" });
  });

  it("sends subtitleLanguage empty when subtitles are switched off again", async () => {
    profiles = [{ ...homeProfiles[0], subtitleMode: "always", subtitleLanguage: "nl" }];
    start();
    const dialog = await openEdit("Jesse");
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Subtitles" }), { target: { value: "off" } });
    expect(within(dialog).queryByRole("combobox", { name: "Subtitle language" })).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toContain("PUT /profiles/1"));
    expect(bodies["PUT /profiles/1"]).toEqual({ subtitleMode: "off", subtitleLanguage: "" });
  });

  it("adds a profile with the language fields only when set", async () => {
    start();
    await row("Jesse");
    await chooseAdd("Profile");
    const dialog = await screen.findByRole("dialog", { name: "Add profile" });
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Name" }), { target: { value: "Noor" } });
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Audio language" }), { target: { value: "de" } });
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Subtitles" }), { target: { value: "always" } });
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Subtitle language" }), { target: { value: "nl" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add profile" }));
    await waitFor(() => expect(calls).toContain("POST /profiles"));
    expect(bodies["POST /profiles"]).toMatchObject({ name: "Noor", audioLanguage: "de", subtitleMode: "always", subtitleLanguage: "nl" });
  });

  it("moves the colour selection with the arrow keys", async () => {
    start();
    const dialog = await openEdit("Jesse");
    const group = within(dialog).getByRole("radiogroup", { name: "Color" });
    const radios = within(group).getAllByRole("radio");
    expect(radios).toHaveLength(8);
    const amber = within(group).getByRole("radio", { name: "Amber" });
    expect(amber.getAttribute("aria-checked")).toBe("true");
    expect(amber.getAttribute("tabindex")).toBe("0");
    expect(within(group).getByRole("radio", { name: "Green" }).getAttribute("tabindex")).toBe("-1");

    amber.focus();
    fireEvent.keyDown(amber, { key: "ArrowRight" });
    const green = within(group).getByRole("radio", { name: "Green" });
    expect(green.getAttribute("aria-checked")).toBe("true");
    expect(amber.getAttribute("aria-checked")).toBe("false");
    expect(document.activeElement).toBe(green);

    fireEvent.keyDown(green, { key: "ArrowLeft" });
    fireEvent.keyDown(amber, { key: "ArrowLeft" });
    const sand = within(group).getByRole("radio", { name: "Sand" });
    expect(sand.getAttribute("aria-checked")).toBe("true");
    expect(document.activeElement).toBe(sand);

    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toContain("PUT /profiles/1"));
    expect(bodies["PUT /profiles/1"]).toEqual({ color: "sand" });
  });

  it("asks before turning the PIN off, then deletes it", async () => {
    start();
    const dialog = await openEdit("Daan");
    expect(within(dialog).getByText("PIN is set")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("switch", { name: "PIN" }));
    const confirm = await screen.findByRole("dialog", { name: "Remove PIN?" });
    expect(calls).not.toContain("DELETE /profiles/2/pin");
    fireEvent.click(within(confirm).getByRole("button", { name: "Remove PIN" }));
    await waitFor(() => expect(calls).toContain("DELETE /profiles/2/pin"));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Remove PIN?" })).toBeNull());
    expect(within(dialog).getByRole("switch", { name: "PIN" }).getAttribute("aria-checked")).toBe("false");
  });

  it("opens the PIN dialog when turning the PIN on for an existing profile", async () => {
    routes["PUT /profiles/1/pin"] = () => [204];
    start();
    const dialog = await openEdit("Jesse");
    fireEvent.click(within(dialog).getByRole("switch", { name: "PIN" }));
    const pinDialog = await screen.findByRole("dialog", { name: "Set PIN" });
    fireEvent.input(pinInput(pinDialog, "PIN"), { target: { value: "0000" } });
    fireEvent.input(pinInput(pinDialog, "Repeat PIN"), { target: { value: "0000" } });
    fireEvent.click(within(pinDialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toContain("PUT /profiles/1/pin"));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Set PIN" })).toBeNull());
    expect(within(dialog).getByRole("switch", { name: "PIN" }).getAttribute("aria-checked")).toBe("true");
    expect(within(dialog).getByText("PIN is set")).toBeTruthy();
  });

  it("validates the PIN change dialog: 4 digits and equal", async () => {
    start();
    const dialog = await openEdit("Daan");
    fireEvent.click(within(dialog).getByRole("button", { name: "Change PIN" }));
    const pinDialog = await screen.findByRole("dialog", { name: "Change PIN" });
    const pin = pinInput(pinDialog, "PIN");
    const repeat = pinInput(pinDialog, "Repeat PIN");

    fireEvent.input(pin, { target: { value: "12a" } });
    fireEvent.input(repeat, { target: { value: "12a" } });
    fireEvent.click(within(pinDialog).getByRole("button", { name: "Save" }));
    expect(await within(pinDialog).findByText("Enter exactly 4 digits.")).toBeTruthy();

    fireEvent.input(pin, { target: { value: "1234" } });
    fireEvent.input(repeat, { target: { value: "1235" } });
    fireEvent.click(within(pinDialog).getByRole("button", { name: "Save" }));
    expect(await within(pinDialog).findByText("The PINs don't match.")).toBeTruthy();
    expect(calls).not.toContain("PUT /profiles/2/pin");

    fireEvent.input(repeat, { target: { value: "1234" } });
    fireEvent.click(within(pinDialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toContain("PUT /profiles/2/pin"));
    expect(bodies["PUT /profiles/2/pin"]).toEqual({ pin: "1234" });
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Change PIN" })).toBeNull());
  });

  it("lists the users and TVs that go with a profile in the delete confirmation", async () => {
    routes["GET /profiles/2/dependents"] = () => [
      200,
      { users: [{ id: 5, username: "daan" }, { id: 6, username: "daan2" }], devices: [{ id: 9, name: "Kids room" }] },
    ];
    start();
    const dialog = await openEdit("Daan");
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    const confirm = await screen.findByRole("dialog", { name: "Delete profile?" });
    expect(within(confirm).getByText(/Removed too: the users daan, daan2\./)).toBeTruthy();
    expect(within(confirm).getByText(/Removed too: the TVs locked to this profile, Kids room\./)).toBeTruthy();
  });

  it("shows the error instead of the confirmation when the dependents can't be read", async () => {
    routes["GET /profiles/2/dependents"] = () => [500, { error: "boom", code: "internal_error" }];
    start();
    const dialog = await openEdit("Daan");
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    expect(await within(dialog).findByText("Something went wrong on the server. The server log has the details.")).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: "Delete profile?" })).toBeNull();
    // Trying again once it works opens the confirmation.
    routes["GET /profiles/2/dependents"] = () => [200, { users: [], devices: [] }];
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    expect(await screen.findByRole("dialog", { name: "Delete profile?" })).toBeTruthy();
    expect(within(dialog).queryByText("Something went wrong on the server. The server log has the details.")).toBeNull();
  });

  it("deletes a profile after confirming", async () => {
    routes["DELETE /profiles/1"] = () => [204];
    start();
    const dialog = await openEdit("Jesse");
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    const confirm = await screen.findByRole("dialog", { name: "Delete profile?" });
    expect(calls).not.toContain("DELETE /profiles/1");
    fireEvent.click(within(confirm).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(calls).toContain("DELETE /profiles/1"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("keeps the list and offers a retry when a reload fails", async () => {
    routes["DELETE /profiles/1"] = () => {
      profiles = profiles.filter((p) => p.id !== 1);
      return [204];
    };
    start();
    const dialog = await openEdit("Jesse");
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    const confirm = await screen.findByRole("dialog", { name: "Delete profile?" });
    routes["GET /profiles"] = () => [500, { error: "boom", code: "internal_error" }];
    fireEvent.click(within(confirm).getByRole("button", { name: "Delete" }));
    expect(await screen.findByText(/^Couldn't refresh/)).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByText("Jesse")).toBeTruthy();
    routes["GET /profiles"] = () => [200, profiles];
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.queryByText("Jesse")).toBeNull());
    expect(screen.queryByText(/^Couldn't refresh/)).toBeNull();
  });
});

describe("Households", () => {
  it("disables deleting a household that is not empty and lists its TVs and profiles", async () => {
    start();
    const other = await screen.findByRole("region", { name: "Family de Vries" });
    fireEvent.click(within(other).getByRole("button", { name: "Edit household" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit household" });
    expect((within(dialog).getByRole("textbox", { name: "Household name" }) as HTMLInputElement).value).toBe("Family de Vries");
    expect(await within(dialog).findByText("Philips De Vries")).toBeTruthy();
    expect(within(dialog).queryByText(/Living room/)).toBeNull();
    expect(within(dialog).getByText("Mark, Lotte")).toBeTruthy();
    expect(within(dialog).getByText("A household can only be deleted when it has no profiles or TVs left.")).toBeTruthy();
    const del = within(dialog).getByRole("button", { name: "Delete" }) as HTMLButtonElement;
    expect(del.disabled).toBe(true);
    expect(document.getElementById(del.getAttribute("aria-describedby") ?? "")?.textContent).toBe(
      "A household can only be deleted when it has no profiles or TVs left.",
    );
  });

  it("keeps Delete disabled and explains it when the TVs can't be loaded", async () => {
    households = [home, deVries, grandma];
    routes["GET /devices"] = () => [500, { error: "boom", code: "internal_error" }];
    start();
    const region = await screen.findByRole("region", { name: "Grandma" });
    fireEvent.click(within(region).getByRole("button", { name: "Edit household" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit household" });
    const text = await within(dialog).findByText("Can't check the TVs in this household right now.");
    const del = within(dialog).getByRole("button", { name: "Delete" }) as HTMLButtonElement;
    expect(del.disabled).toBe(true);
    expect(del.getAttribute("aria-describedby")).toBe(text.id);
    expect(within(dialog).getByRole("button", { name: "Try again" })).toBeTruthy();
  });

  it("deletes an empty household after confirming and translates last_household", async () => {
    households = [home, deVries, grandma];
    routes["DELETE /households/3"] = () => [409, { error: "the last household cannot be deleted", code: "last_household" }];
    start();
    const region = await screen.findByRole("region", { name: "Grandma" });
    fireEvent.click(within(region).getByRole("button", { name: "Edit household" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit household" });
    const del = within(dialog).getByRole("button", { name: "Delete" }) as HTMLButtonElement;
    await waitFor(() => expect(del.disabled).toBe(false));
    fireEvent.click(del);
    const confirm = await screen.findByRole("dialog", { name: "Delete household?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Delete" }));
    expect(await within(confirm).findByText("The last household can't be deleted.")).toBeTruthy();

    // Closing and reopening the confirmation drops the old error.
    fireEvent.click(within(confirm).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Delete household?" })).toBeNull());
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    const again = await screen.findByRole("dialog", { name: "Delete household?" });
    expect(within(again).queryByText("The last household can't be deleted.")).toBeNull();
  });

  it("renames a household", async () => {
    routes["PUT /households/2"] = (b) => [200, { ...deVries, ...(b as object) }];
    start();
    const other = await screen.findByRole("region", { name: "Family de Vries" });
    fireEvent.click(within(other).getByRole("button", { name: "Edit household" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit household" });
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Household name" }), { target: { value: "De Vries" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toContain("PUT /households/2"));
    expect(bodies["PUT /households/2"]).toEqual({ name: "De Vries" });
  });

  it("adds a household", async () => {
    oneHousehold();
    routes["POST /households"] = (b) => [201, { id: 4, ...(b as object) }];
    start();
    await row("Jesse");
    await chooseAdd("Household");
    const dialog = await screen.findByRole("dialog", { name: "Add household" });
    expect(within(dialog).queryByRole("button", { name: "Delete" })).toBeNull();
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Household name" }), { target: { value: "Grandma" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add household" }));
    await waitFor(() => expect(calls).toContain("POST /households"));
    expect(bodies["POST /households"]).toEqual({ name: "Grandma" });
  });
});

const library = (id: number, kind: "movies" | "series"): Library => ({
  id,
  kind,
  path: `/media/${kind}`,
  itemCount: 1,
  scanning: false,
  progress: null,
  lastScanAt: null,
  lastScanResult: null,
});

describe("Household libraries and users", () => {
  beforeEach(() => {
    households = [{ ...home, libraryIds: [1] }, { ...deVries, libraryIds: [1, 2] }];
    routes["GET /libraries"] = () => [200, [library(1, "movies"), library(2, "series")]];
    const user = (id: number, householdId: number): User => ({
      id,
      username: `u${id}`,
      householdId,
      profileId: null,
      canManage: false,
      isAdmin: false,
      createdAt: "2026-01-02T10:00:00Z",
      lastLoginAt: null,
      locked: false,
    });
    routes["GET /users"] = () => [200, { users: [user(1, 2), user(2, 2), user(3, 1)] }];
  });

  async function openHousehold(name: string): Promise<HTMLElement> {
    start();
    const section = await screen.findByRole("region", { name });
    fireEvent.click(within(section).getByRole("button", { name: "Edit household" }));
    return screen.findByRole("dialog", { name: "Edit household" });
  }

  it("shows the libraries the household sees and sends the change", async () => {
    routes["PUT /households/1"] = () => [200, { ...home, libraryIds: [1, 2] }];
    const dialog = await openHousehold("Home");
    const movies = (await within(dialog).findByRole("checkbox", { name: "Movies" })) as HTMLInputElement;
    const series = within(dialog).getByRole("checkbox", { name: "Series" }) as HTMLInputElement;
    expect([movies.checked, series.checked]).toEqual([true, false]);
    fireEvent.click(series);
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /households/1"]).toEqual({ name: "Home", libraryIds: [1, 2] }));
  });

  it("leaves the libraries out of the save when they are unchanged", async () => {
    routes["PUT /households/1"] = () => [200, home];
    const dialog = await openHousehold("Home");
    await within(dialog).findByRole("checkbox", { name: "Movies" });
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Household name" }), { target: { value: "Huis" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /households/1"]).toEqual({ name: "Huis" }));
  });

  it("links to the household's users", async () => {
    const dialog = await openHousehold("Family de Vries");
    expect(await within(dialog).findByText(/^2 users/)).toBeTruthy();
    expect(within(dialog).getByRole("link", { name: "view" }).getAttribute("href")).toMatch(/\/users$/);
  });

  it("starts a new household with every library checked", async () => {
    routes["POST /households"] = (b) => [201, { id: 4, ...(b as object) }];
    start();
    await chooseAdd("Household");
    const dialog = await screen.findByRole("dialog", { name: "Add household" });
    const movies = (await within(dialog).findByRole("checkbox", { name: "Movies" })) as HTMLInputElement;
    expect(movies.checked).toBe(true);
    expect((within(dialog).getByRole("checkbox", { name: "Series" }) as HTMLInputElement).checked).toBe(true);
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "Series" }));
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Household name" }), { target: { value: "Grandma" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add household" }));
    await waitFor(() => expect(bodies["POST /households"]).toEqual({ name: "Grandma", libraryIds: [1] }));
  });
});

describe("Profiles unsaved changes", () => {
  it("asks before discarding a changed profile", async () => {
    start();
    const dialog = await openEdit("Jesse");
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Name" }), { target: { value: "Jes" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    const ask = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(ask).getByRole("button", { name: "Discard" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("closes a new profile at once when nothing was entered", async () => {
    start();
    await row("Jesse");
    await chooseAdd("Profile");
    const dialog = await screen.findByRole("dialog", { name: "Add profile" });
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("asks before discarding a renamed household with the close button", async () => {
    start();
    const other = await screen.findByRole("region", { name: "Family de Vries" });
    fireEvent.click(within(other).getByRole("button", { name: "Edit household" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit household" });
    fireEvent.input(within(dialog).getByRole("textbox", { name: "Household name" }), { target: { value: "De Vries" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    const ask = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(ask).getByRole("button", { name: "Keep editing" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Discard changes?" })).toBeNull());
    expect(screen.getByRole("dialog", { name: "Edit household" })).toBe(dialog);
  });
});
