import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import { forgetServerInfo } from "../auth";
import { setLang } from "../i18n";
import type { Settings } from "../api/types";

type Reply = [number, unknown?];
type Call = { method: string; path: string; body: unknown };

let routes: Record<string, (body: unknown) => Reply | Promise<Reply>>;
let calls: Call[];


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
  sessionStorage.clear();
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

  it("shows the saved choice again after going back", async () => {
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
    window.history.back();
    await at("/admin/setup/languages");
    const again = (await screen.findByLabelText("Age ratings")) as HTMLSelectElement;
    await waitFor(() => expect(again.value).toBe("FR"));
    expect((screen.getByLabelText("Language of titles and descriptions") as HTMLSelectElement).value).toBe("fr-FR");
  });

  it("leads to the overview once the first start is done", async () => {
    routes["GET /session"] = () => [200, { setUp: true, onboardingDone: true, user: { id: 1, username: "jesse", isAdmin: true, mustChangePassword: false } }];
    start("/admin/setup/languages");
    await at("/admin");
  });

  const household = (name: string) => [{ id: 1, name, profileCount: 1, deviceCount: 0, libraryIds: [] }];

  it("renames the default household to the admin language chosen here", async () => {
    browser(["en-US"]);
    persistSettings();
    routes["GET /households"] = () => [200, household("Home")];
    routes["PUT /households/1"] = (b) => [200, { ...household("Home")[0], ...(b as object) }];
    const user = start("/admin/setup/languages");
    await user.selectOptions(await screen.findByLabelText("Admin screen language"), "nl");
    await user.click(screen.getByRole("button", { name: "Volgende: netwerk" }));
    await at("/admin/setup/address");
    expect(called("PUT", "/households/1").map((c) => c.body)).toEqual([{ name: "Thuis" }]);
  });

  it("leaves the household alone when its name already fits or is its own", async () => {
    for (const name of ["Home", "Villa"]) {
      browser(["en-US"]);
      persistSettings();
      routes["GET /households"] = () => [200, household(name)];
      const user = start("/admin/setup/languages");
      await user.click(await screen.findByRole("button", { name: "Next: network" }));
      await at("/admin/setup/address");
      cleanup();
      sessionStorage.clear();
    }
    expect(called("PUT", "/households/1")).toEqual([]);
  });

  it("goes on only once the languages are saved, even when sent twice", async () => {
    browser(["en-US"]);
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    routes["PUT /settings"] = async (b) => {
      await gate;
      return [200, { ...freshSettings, ...(b as object) }];
    };
    start("/admin/setup/languages");
    const button = await screen.findByRole("button", { name: "Next: network" });
    const form = button.closest("form")!;
    fireEvent.submit(form);
    fireEvent.submit(form);
    await new Promise((r) => setTimeout(r, 50));
    expect(window.location.pathname).toBe("/admin/setup/languages");
    release();
    await at("/admin/setup/address");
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

describe("first start: the old library step", () => {
  it("is gone: /setup/library leads to the languages step", async () => {
    start("/admin/setup/library");
    await at("/admin/setup/languages");
    expect(await screen.findByRole("heading", { name: "Languages" })).toBeTruthy();
  });
});

describe("first start: the old TV step", () => {
  it("is gone: /setup/tv leads away", async () => {
    start("/admin/setup/tv");
    await waitFor(() => expect(window.location.pathname).not.toBe("/admin/setup/tv"));
    expect(screen.queryByRole("heading", { name: "Pair your TV" })).toBeNull();
  });
});
