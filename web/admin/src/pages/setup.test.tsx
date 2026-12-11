import { cleanup, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import { forgetServerInfo } from "../auth";
import { setLang } from "../i18n";
import { refreshStatus } from "../status";
import type { FolderListing, Household, Library, Settings } from "../api/types";
import { meta } from "../test-meta";

type Reply = [number, unknown?];
type Call = { method: string; path: string; body: unknown };

let routes: Record<string, (body: unknown) => Reply | Promise<Reply>>;
let calls: Call[];


const media: FolderListing = {
  path: "/media",
  parent: null,
  folders: [
    { name: "films", path: "/media/films", hasSubfolders: false, inUse: false },
    { name: "series", path: "/media/series", hasSubfolders: true, inUse: false },
  ],
  videoFiles: 0,
  subfolders: 2,
  truncated: false,
};

function listing(path: string): FolderListing {
  return { path, parent: "/media", folders: [], videoFiles: 4, subfolders: 0, truncated: false };
}

/** Opens the folder picker, opens `name` there and chooses it. */
async function pickFolder(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(await screen.findByRole("button", { name: "Browse" }));
  await user.click(await screen.findByRole("button", { name: new RegExp(`^${name}`) }));
  await screen.findByText("0 folders, 4 video files here");
  await user.click(screen.getByRole("button", { name: "Use this folder" }));
}

const library: Library = { id: 3, kind: "series", path: "/media/series", itemCount: 0, scanning: false, progress: null, lastScanAt: null, lastScanResult: null };

const oneHousehold: Household[] = [{ id: 1, name: "Home", profileCount: 2, deviceCount: 0, libraryIds: [] }];

const freshSettings: Settings = {
  serverName: "Home server",
  customUrl: "",
  customUrlEffective: "",
  customUrlSource: "",
  addressMode: "unset",
  ratingCountry: "US",
  metadataLanguage: "en-US",
  hardwareMode: "auto",
  maxTranscodes: 2,
  maxTranscodesSource: "default",
  uploadMbps: 0,
  transcodeDir: "/transcode",
  onboardingDone: false,
};

function baseRoutes(): Record<string, (body: unknown) => Reply | Promise<Reply>> {
  return {
    "GET /session": () => [200, { setUp: true, onboardingDone: false, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }],
    "GET /settings": () => [200, freshSettings],
    "GET /status": () => [200, { version: "1.2.3", scans: [], enrichment: { running: false, done: 0, total: 0 } }],
    "GET /libraries": () => [200, []],
    "GET /folders": () => [200, media],
    "GET /households": () => [200, oneHousehold],
    "GET /devices": () => [200, []],
  };
}

beforeEach(() => {
  calls = [];
  routes = baseRoutes();
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const path = url.replace("/admin/api/v1", "");
    const method = init.method ?? "GET";
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ method, path, body });
    const handler = routes[`${method} ${path}`] ?? routes[`${method} ${path.split("?")[0]}`];
    const [status, data] = handler ? await handler(body) : [404, { error: "not found", code: "not_found" }];
    if (status === 204) return new Response(null, { status });
    return new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });
  });
});

afterEach(() => {
  cleanup();
  forgetServerInfo();
  vi.unstubAllGlobals();
  setLang("en");
  localStorage.clear();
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

describe("first start: library", () => {
  it("chooses a folder in the picker: Use this folder fills the field, closes the picker and focuses Add and scan", async () => {
    routes["GET /folders?path=%2Fmedia%2Fseries"] = () => [200, listing("/media/series")];
    const user = start("/admin/setup/library");
    await screen.findByRole("heading", { name: "Where are your movies and series?" });
    const browse = screen.getByRole("button", { name: "Browse" });
    // The picker opens on request only.
    expect(screen.queryByRole("group", { name: /^Folders in / })).toBeNull();
    expect(browse.getAttribute("aria-expanded")).toBe("false");
    await user.click(browse);
    expect(browse.getAttribute("aria-expanded")).toBe("true");
    // A row click only opens the folder.
    await user.click(await screen.findByRole("button", { name: /^series/ }));
    await screen.findByText("0 folders, 4 video files here");
    expect((screen.getByLabelText("Folder") as HTMLInputElement).value).toBe("");
    await user.click(screen.getByRole("button", { name: "Use this folder" }));
    expect((screen.getByLabelText("Folder") as HTMLInputElement).value).toBe("/media/series");
    expect(screen.getByText("Chosen: /media/series")).toBeTruthy();
    expect(screen.queryByRole("group", { name: /^Folders in / })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Add and scan" }));
  });

  it("drops the Chosen note when another path is typed", async () => {
    routes["GET /folders?path=%2Fmedia%2Fseries"] = () => [200, listing("/media/series")];
    const user = start("/admin/setup/library");
    await pickFolder(user, "series");
    expect(screen.getByText("Chosen: /media/series")).toBeTruthy();
    const field = screen.getByLabelText("Folder") as HTMLInputElement;
    await user.clear(field);
    await user.type(field, "/media/other");
    expect(screen.queryByText(/^Chosen:/)).toBeNull();
    expect(field.getAttribute("aria-describedby")).toBeNull();
  });

  it("adds a library, starts its scan and shows it under Added with its phase", async () => {
    let added = false;
    routes["GET /folders?path=%2Fmedia%2Fseries"] = () => [200, listing("/media/series")];
    routes["POST /libraries"] = () => {
      added = true;
      return [201, library];
    };
    routes["POST /libraries/3/scan"] = () => [202, { status: "started" }];
    routes["GET /libraries"] = () => [200, added ? [{ ...library, scanning: true, progress: null }] : []];
    let phase = { libraryId: 3, phase: "walking", done: 120, total: null as number | null };
    routes["GET /status"] = () => [200, { version: "1.2.3", scans: added ? [phase] : [], enrichment: { running: false, done: 0, total: 0 } }];
    const user = start("/admin/setup/library");
    expect(await screen.findByRole("heading", { name: "Where are your movies and series?" })).toBeTruthy();
    // Nothing added yet: nothing scans in the background.
    expect(screen.queryByText("Scanning continues in the background. You can go ahead.")).toBeNull();
    expect((screen.getByLabelText(/Movies/) as HTMLInputElement).checked).toBe(true);
    await user.click(screen.getByLabelText(/Series/));
    await pickFolder(user, "series");
    expect((screen.getByLabelText("Folder") as HTMLInputElement).value).toBe("/media/series");
    await user.click(screen.getByRole("button", { name: "Add and scan" }));
    await waitFor(() => expect(called("POST", "/libraries/3/scan")).toHaveLength(1));
    expect(called("POST", "/libraries")[0].body).toEqual({ kind: "series", path: "/media/series" });
    const addedList = await screen.findByRole("region", { name: "Added" });
    expect(await within(addedList).findByText(meta("Looking for files", "120 found"))).toBeTruthy();
    expect(addedList.querySelector(".progress-indeterminate")).not.toBeNull();
    expect(within(addedList).getByText("/media/series")).toBeTruthy();
    phase = { libraryId: 3, phase: "probing", done: 30, total: 120 };
    await refreshStatus();
    expect(await within(addedList).findByText(meta("Reading files", "30 of 120"))).toBeTruthy();
    expect(addedList.querySelector(".progress-indeterminate")).toBeNull();
    expect((addedList.querySelector(".progress-bar") as HTMLElement).style.width).toBe("25%");
    expect(screen.getByText("Scanning continues in the background. You can go ahead.")).toBeTruthy();
  });

  it("shows the translated text of path_outside_media and keeps the input", async () => {
    routes["POST /libraries"] = () => [400, { error: "path outside media", code: "path_outside_media" }];
    const user = start("/admin/setup/library");
    await screen.findByRole("heading", { name: "Where are your movies and series?" });
    await user.type(screen.getByLabelText("Folder"), "/mnt/user/films");
    await user.click(screen.getByRole("button", { name: "Add and scan" }));
    expect(await screen.findByText("The folder must be inside the media folder.")).toBeTruthy();
    expect((screen.getByLabelText("Folder") as HTMLInputElement).value).toBe("/mnt/user/films");
    expect(called("POST", "/libraries/3/scan")).toHaveLength(0);
  });

  it("keeps the library and shows the error when the scan cannot start", async () => {
    routes["POST /libraries"] = () => [201, { ...library, kind: "movies", path: "/media/films" }];
    routes["POST /libraries/3/scan"] = () => [503, { error: "no scanner", code: "scan_unavailable" }];
    routes["GET /libraries"] = () => [200, called("POST", "/libraries").length ? [{ ...library, kind: "movies", path: "/media/films" }] : []];
    routes["GET /folders?path=%2Fmedia%2Ffilms"] = () => [200, listing("/media/films")];
    const user = start("/admin/setup/library");
    await pickFolder(user, "films");
    // The form error's line is reserved above the button, so it doesn't move.
    const actions = screen.getByRole("button", { name: "Add and scan" }).closest(".form-actions")!;
    const slot = actions.previousElementSibling as HTMLElement;
    expect(slot.classList.contains("field-error")).toBe(true);
    expect(slot.textContent).toBe("");
    await user.click(screen.getByRole("button", { name: "Add and scan" }));
    expect(await screen.findByText("Scanning isn't available right now.")).toBeTruthy();
    expect(within(slot).getByRole("alert")).toBeTruthy();
    expect(called("DELETE", "/libraries/3")).toHaveLength(0);
    // Trying again only retries the scan.
    routes["POST /libraries/3/scan"] = () => [202, { status: "started" }];
    await user.click(screen.getByRole("button", { name: "Add and scan" }));
    await waitFor(() => expect(called("POST", "/libraries/3/scan")).toHaveLength(2));
    expect(called("POST", "/libraries")).toHaveLength(1);
  });

  it("goes on to the address step with Later", async () => {
    const user = start("/admin/setup/library");
    await user.click(await screen.findByRole("link", { name: "Do this later" }));
    await at("/admin/setup/address");
    expect(await screen.findByRole("heading", { name: "How does your TV reach the server?" })).toBeTruthy();
  });

  it("goes on to the address step with Next", async () => {
    const user = start("/admin/setup/library");
    await user.click(await screen.findByRole("link", { name: "Next: address" }));
    await at("/admin/setup/address");
  });
});

/** PUT /settings stores the changes; GET /settings returns them. */
function persistSettings(start: Settings = freshSettings) {
  let stored = start;
  routes["GET /settings"] = () => [200, stored];
  routes["PUT /settings"] = (b) => {
    stored = { ...stored, ...(b as Partial<Settings>) };
    return [200, stored];
  };
}

function stepTexts(): string[] {
  return within(screen.getByRole("list", { name: "Steps" }))
    .getAllByRole("listitem")
    .map((li) => li.textContent ?? "");
}

describe("first start: languages", () => {
  const ratingSystems = ["NL", "US", "GB", "DE", "FR", "BE"].map((country) => ({ country, name: `${country} system`, levels: [] }));
  const browser = (languages: string[]) => vi.spyOn(navigator, "languages", "get").mockReturnValue(languages);
  afterEach(() => vi.restoreAllMocks());

  it("is step 2 of 3 and prefills from the browser", async () => {
    browser(["de-AT", "de", "en"]);
    routes["GET /rating-systems"] = () => [200, ratingSystems];
    start("/admin/setup/languages");
    expect(await screen.findByRole("heading", { name: "Languages" })).toBeTruthy();
    expect(stepTexts()).toEqual(["Account", "2Languages", "3Network"]);
    expect((screen.getByLabelText("Admin screen language") as HTMLSelectElement).value).toBe("en");
    expect((screen.getByLabelText("Language of titles and descriptions") as HTMLSelectElement).value).toBe("de-DE");
    const rating = (await screen.findByLabelText("Age ratings")) as HTMLSelectElement;
    await waitFor(() => expect(rating.value).toBe("DE"));
    expect(within(rating).getByRole("option", { name: "Germany (DE system)" })).toBeTruthy();
  });

  it("saves metadata language and country and goes on to the network step", async () => {
    browser(["nl-BE"]);
    persistSettings();
    routes["GET /rating-systems"] = () => [200, ratingSystems];
    const user = start("/admin/setup/languages");
    const rating = (await screen.findByLabelText("Age ratings")) as HTMLSelectElement;
    await waitFor(() => expect(rating.value).toBe("BE"));
    await user.selectOptions(screen.getByLabelText("Language of titles and descriptions"), "fr-FR");
    await user.selectOptions(rating, "FR");
    await user.click(screen.getByRole("button", { name: "Next: network" }));
    await at("/admin/setup/address");
    expect(called("PUT", "/settings").map((c) => c.body)).toEqual([{ metadataLanguage: "fr-FR", ratingCountry: "FR" }]);
  });

  it("leaves the country out when /rating-systems fails", async () => {
    browser(["en-US"]);
    persistSettings();
    routes["GET /rating-systems"] = () => [500, { error: "boom", code: "internal" }];
    const user = start("/admin/setup/languages");
    await screen.findByRole("heading", { name: "Languages" });
    await waitFor(() => expect(called("GET", "/rating-systems").length).toBe(1));
    expect(screen.queryByLabelText("Age ratings")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Next: network" }));
    await at("/admin/setup/address");
    expect(called("PUT", "/settings")[0].body).toEqual({ metadataLanguage: "en-US" });
  });

  it("shows invalid_metadata_language at the field and stays", async () => {
    browser(["en-US"]);
    routes["PUT /settings"] = () => [400, { error: "bad", code: "invalid_metadata_language" }];
    const user = start("/admin/setup/languages");
    const select = (await screen.findByLabelText("Language of titles and descriptions")) as HTMLSelectElement;
    await user.click(screen.getByRole("button", { name: "Next: network" }));
    await waitFor(() => expect(select.getAttribute("aria-invalid")).toBe("true"));
    expect(screen.getByText("Choose a language from the list.")).toBeTruthy();
    expect(window.location.pathname).toBe("/admin/setup/languages");
  });

  it("switches the admin language at once", async () => {
    browser(["en-US"]);
    const user = start("/admin/setup/languages");
    await user.selectOptions(await screen.findByLabelText("Admin screen language"), "nl");
    expect(await screen.findByRole("heading", { name: "Talen" })).toBeTruthy();
    expect(localStorage.getItem("yomi.lang")).toBe("nl");
    expect((screen.getByLabelText("Taal van titels en beschrijvingen") as HTMLSelectElement).value).toBe("en-US");
  });
});

describe("first start: address", () => {
  it("hides the choices and Done until /internet has answered", async () => {
    persistSettings({ ...freshSettings, addressMode: "connect" });
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    routes["GET /internet"] = async () => {
      await gate;
      return [200, { vps: true }];
    };
    start("/admin/setup/address");
    await waitFor(() => expect(called("GET", "/settings").length).toBeGreaterThan(0));
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByRole("radio")).toBeNull();
    expect(screen.queryByRole("button", { name: "Done, go to the overview" })).toBeNull();
    release();
    expect(await screen.findByText("VPS: automatic via Yomi Connect")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Done, go to the overview" })).toBeTruthy();
  });

  it("keeps the choices usable when /internet fails", async () => {
    persistSettings();
    routes["GET /internet"] = () => [500, { error: "boom", code: "internal" }];
    const user = start("/admin/setup/address");
    expect(await screen.findByRole("radio", { name: /Automatic via Yomi Connect/ })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Done, go to the overview" }));
    await at("/admin");
    expect(called("PUT", "/settings")[0].body).toEqual({ addressMode: "connect", onboardingDone: true });
  });

  it("shows the VPS text instead of the choices and only finishes the first start", async () => {
    persistSettings({ ...freshSettings, addressMode: "connect" });
    routes["GET /internet"] = () => [200, { vps: true, available: true, enabled: true }];
    const user = start("/admin/setup/address");
    expect(await screen.findByText("VPS: automatic via Yomi Connect")).toBeTruthy();
    expect(screen.queryByRole("radio")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Done, go to the overview" }));
    await at("/admin");
    expect(called("PUT", "/settings").map((c) => c.body)).toEqual([{ onboardingDone: true }]);
  });

  it("is the last of three steps: pre-selects Automatic, saves it and finishes the first start", async () => {
    persistSettings();
    let done = false;
    const put = routes["PUT /settings"];
    routes["PUT /settings"] = (b) => {
      done = true;
      return put(b);
    };
    routes["GET /session"] = () => [200, { setUp: true, onboardingDone: done, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }];
    const user = start("/admin/setup/address");
    await screen.findByRole("heading", { name: "How does your TV reach the server?" });
    expect((screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }) as HTMLInputElement).checked).toBe(true);
    expect(stepTexts()).toEqual(["Account", "Languages", "3Network"]);
    expect(screen.queryByLabelText("HTTPS address")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Done, go to the overview" }));
    await at("/admin");
    expect(called("PUT", "/settings")).toHaveLength(1);
    expect(called("PUT", "/settings")[0].body).toEqual({ addressMode: "connect", onboardingDone: true });
    expect(await screen.findByRole("heading", { name: "Overview" })).toBeTruthy();
  });

  it("sends only onboardingDone when the chosen address is saved already", async () => {
    persistSettings({ ...freshSettings, addressMode: "connect" });
    const user = start("/admin/setup/address");
    await waitFor(() => expect((screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }) as HTMLInputElement).checked).toBe(true));
    await user.click(screen.getByRole("button", { name: "Done, go to the overview" }));
    await at("/admin");
    expect(called("PUT", "/settings").map((c) => c.body)).toEqual([{ onboardingDone: true }]);
  });

  it("saves an own address and asks for one when the field is empty", async () => {
    persistSettings();
    const user = start("/admin/setup/address");
    await user.click(await screen.findByRole("radio", { name: /Own address/ }));
    await user.click(screen.getByRole("button", { name: "Done, go to the overview" }));
    expect(await screen.findByText("Enter the HTTPS address, or choose another option.")).toBeTruthy();
    expect(called("PUT", "/settings")).toHaveLength(0);
    await user.type(screen.getByLabelText("HTTPS address"), " https://media.example.com ");
    await user.click(screen.getByRole("button", { name: "Done, go to the overview" }));
    await at("/admin");
    expect(called("PUT", "/settings")[0].body).toEqual({ addressMode: "custom", customUrl: "https://media.example.com", onboardingDone: true });
  });

  it("shows invalid_custom_url at the field with the server's reason and stays", async () => {
    routes["PUT /settings"] = () => [400, { error: "custom URL is invalid: must use https", code: "invalid_custom_url" }];
    const user = start("/admin/setup/address");
    await user.click(await screen.findByRole("radio", { name: /Own address/ }));
    await user.type(screen.getByLabelText("HTTPS address"), "http://media.example.com");
    await user.click(screen.getByRole("button", { name: "Done, go to the overview" }));
    expect(await screen.findByText("This address isn't valid.")).toBeTruthy();
    expect(screen.getByText("custom URL is invalid: must use https")).toBeTruthy();
    expect(screen.getByLabelText("HTTPS address").getAttribute("aria-invalid")).toBe("true");
    expect(window.location.pathname).toBe("/admin/setup/address");
  });

  it("finishes the first start with Set up later", async () => {
    let done = false;
    routes["PUT /settings"] = (b) => {
      done = true;
      return [200, { ...freshSettings, ...(b as Partial<Settings>) }];
    };
    routes["GET /session"] = () => [200, { setUp: true, onboardingDone: done, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }];
    const user = start("/admin/setup/address");
    await user.click(await screen.findByRole("radio", { name: /Set up later/ }));
    expect(stepTexts()).toEqual(["Account", "Languages", "3Network"]);
    await user.click(screen.getByRole("button", { name: "Done, go to the overview" }));
    await at("/admin");
    expect(called("PUT", "/settings")[0].body).toEqual({ onboardingDone: true });
    expect(await screen.findByRole("heading", { name: "Overview" })).toBeTruthy();
  });

  it("goes back to not set up with Set up later after an address was chosen earlier", async () => {
    persistSettings({ ...freshSettings, addressMode: "connect" });
    const user = start("/admin/setup/address");
    await waitFor(() => expect(called("GET", "/settings").length).toBeGreaterThan(0));
    await user.click(await screen.findByRole("radio", { name: /Set up later/ }));
    await user.click(screen.getByRole("button", { name: "Done, go to the overview" }));
    await at("/admin");
    expect(called("PUT", "/settings")[0].body).toEqual({ addressMode: "unset", onboardingDone: true });
  });

  it("disables Done while finishing", async () => {
    let answer!: (r: Reply) => void;
    routes["PUT /settings"] = () => new Promise<Reply>((resolve) => (answer = resolve));
    const user = start("/admin/setup/address");
    const done = await screen.findByRole("button", { name: "Done, go to the overview" });
    await user.click(done);
    await waitFor(() => expect(called("PUT", "/settings")).toHaveLength(1));
    expect(done.getAttribute("aria-busy")).toBe("true");
    await user.click(done);
    expect(called("PUT", "/settings")).toHaveLength(1);
    answer([200, { ...freshSettings, onboardingDone: true }]);
    await at("/admin");
  });

  it("shows a load error with Retry when the settings can't be loaded", async () => {
    routes["GET /settings"] = () => [500, { error: "boom", code: "internal_error" }];
    const user = start("/admin/setup/address");
    const retry = await screen.findByRole("button", { name: "Try again" });
    expect(screen.getByRole("alert")).toBeTruthy();
    routes["GET /settings"] = () => [200, { ...freshSettings, addressMode: "custom", customUrl: "https://tv.example.com" }];
    await user.click(retry);
    await waitFor(() => expect((screen.getByRole("radio", { name: /Own address/ }) as HTMLInputElement).checked).toBe(true));
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
  });

  it("shows an address from the environment read-only and finishes without saving it", async () => {
    routes["GET /settings"] = () => [
      200,
      { ...freshSettings, addressMode: "custom", customUrlEffective: "https://env.example.org", customUrlSource: "env" },
    ];
    routes["PUT /settings"] = (b) => [200, { ...freshSettings, ...(b as Partial<Settings>) }];
    const user = start("/admin/setup/address");
    const field = (await screen.findByLabelText("HTTPS address")) as HTMLInputElement;
    expect(field.value).toBe("https://env.example.org");
    expect(field.readOnly).toBe(true);
    expect((screen.getByRole("radio", { name: /Own address/ }) as HTMLInputElement).checked).toBe(true);
    expect((screen.getByRole("radio", { name: /Set up later/ }) as HTMLInputElement).disabled).toBe(true);
    expect(screen.getByText("Set with YOMI_CUSTOM_URL in the container settings, or in /etc/yomi/yomi.env for the Linux binary.")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Done, go to the overview" }));
    await at("/admin");
    expect(called("PUT", "/settings").map((c) => c.body)).toEqual([{ onboardingDone: true }]);
  });
});

describe("first start: the old TV step", () => {
  it("is gone: /setup/tv leads away", async () => {
    start("/admin/setup/tv");
    await waitFor(() => expect(window.location.pathname).not.toBe("/admin/setup/tv"));
    expect(screen.queryByRole("heading", { name: "Pair your TV" })).toBeNull();
  });
});
