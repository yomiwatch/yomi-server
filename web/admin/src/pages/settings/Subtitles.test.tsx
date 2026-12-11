import { fireEvent, screen, waitFor, within } from "@solidjs/testing-library";
import { beforeEach, describe, expect, it } from "vitest";
import type { Provider, Settings, SubtitleProvider } from "../../api/types";
import { setLang } from "../../i18n";
import { baseSettings, open, srv, useFakeServer, type Reply } from "./testServer";

useFakeServer();

/** A subtitle provider row with the fields GET /providers adds. */
type Row = SubtitleProvider & { fields: Provider["fields"] };

const opensubtitles: Row = {
  id: "opensubtitles",
  name: "OpenSubtitles.com",
  enabled: true,
  available: true,
  configured: true,
  quota: true,
  remaining: 14,
  fields: [
    { name: "username", secret: false, max: 128, optional: true, value: "me", set: true },
    { name: "password", secret: true, max: 256, optional: true, set: true },
  ],
};
const gone: Row = {
  id: "gone",
  name: "Gone Subs",
  enabled: false,
  available: false,
  configured: true,
  quota: false,
  remaining: null,
  fields: [],
};
const fresh: Row = {
  id: "fresh",
  name: "Fresh Subs",
  enabled: false,
  available: true,
  configured: false,
  quota: false,
  remaining: null,
  fields: [{ name: "apiKey", secret: true, max: 64, set: false }],
};

let providers: Row[];

const full = (p: Row): Provider => ({ ...p, kind: "subtitles", added: true, removable: true, testable: true });

/** What the server does with a PUT /subtitles/providers body (roughly). */
function applyProviders(b: { order?: string[]; enabled?: Record<string, boolean>; fields?: Record<string, Record<string, string>> }): Row[] {
  let list = providers.map((p) => ({ ...p, enabled: b.enabled?.[p.id] ?? p.enabled }));
  if (b.order) list = [...b.order.map((id) => list.find((p) => p.id === id)!), ...list.filter((p) => !b.order!.includes(p.id))];
  for (const [id, fields] of Object.entries(b.fields ?? {})) {
    list = list.map((p) =>
      p.id !== id
        ? p
        : {
            ...p,
            fields: p.fields.map((f) =>
              f.name in fields ? { ...f, set: fields[f.name] !== "", value: f.secret ? undefined : fields[f.name] } : f,
            ),
          },
    );
  }
  providers = list;
  return list;
}

beforeEach(() => {
  srv.settings = { ...baseSettings, subtitleLanguages: [], subtitleTimes: ["03:00", "15:00"] };
  providers = [opensubtitles, gone, fresh];
  srv.routes["GET /subtitles/providers"] = () => [200, providers];
  srv.routes["PUT /subtitles/providers"] = (b) => [200, applyProviders(b as Parameters<typeof applyProviders>[0])];
  srv.routes["GET /providers"] = () => [200, providers.map(full)];
  for (const id of ["opensubtitles", "gone", "fresh"]) {
    srv.routes[`PUT /providers/${id}`] = (b) => {
      applyProviders({ fields: { [id]: (b as { fields: Record<string, string> }).fields } });
      return [200, full(providers.find((p) => p.id === id)!)];
    };
  }
  srv.routes["GET /subtitles/status"] = () => [200, { enabled: true, downloadedToday: 3, remaining: 17, nextRun: 0, running: false }];
});

function start(extra: Partial<Settings> = {}) {
  srv.settings = { ...srv.settings, ...extra };
  open("settings/subtitles");
}

async function loaded() {
  await screen.findByLabelText("Add a language");
  await screen.findByText("OpenSubtitles.com");
}

/** The providers' names in the order shown. */
function rowNames(): string[] {
  const card = screen.getByRole("region", { name: "Providers" });
  return [...card.querySelectorAll(".provider-name")].map((el) => el.textContent ?? "");
}

const button = (name: string) => screen.getByRole("button", { name }) as HTMLButtonElement;

describe("Subtitles: languages and times", () => {
  it("loads them", async () => {
    start({ subtitleLanguages: ["nl"] });
    await loaded();
    expect(screen.getByRole("heading", { level: 1, name: "Subtitles" })).toBeTruthy();
    expect(screen.getByText("Dutch")).toBeTruthy();
    expect(screen.getByText("03:00")).toBeTruthy();
    expect(screen.getByText("15:00")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
  });

  it("saves only the changed fields with PUT /settings", async () => {
    start();
    await loaded();
    fireEvent.change(screen.getByLabelText("Add a language"), { target: { value: "en" } });
    fireEvent.input(screen.getByLabelText("Add a time"), { target: { value: "22:30" } });
    fireEvent.click(button("Add time"));
    fireEvent.click(button("Remove 03:00"));
    fireEvent.click(button("Save"));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ subtitleLanguages: ["en"], subtitleTimes: ["15:00", "22:30"] }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(srv.calls).not.toContain("PUT /subtitles/providers");
  });

  it("shows the audio check switch on by default and saves it off", async () => {
    start();
    await loaded();
    const sw = screen.getByRole("switch", { name: "Check against the audio" });
    expect(sw.getAttribute("aria-checked")).toBe("true");
    expect(screen.getByText("For videos without a built-in subtitle. Reads the audio once per video; turn off on slow hardware.")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
    fireEvent.click(sw);
    fireEvent.click(button("Save"));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ subtitleAudioSync: false }));
  });

  it("shows the audio check off as saved", async () => {
    start({ subtitleAudioSync: false });
    await loaded();
    expect(screen.getByRole("switch", { name: "Check against the audio" }).getAttribute("aria-checked")).toBe("false");
  });

  it("removes a language", async () => {
    start({ subtitleLanguages: ["nl", "en"] });
    await loaded();
    fireEvent.click(button("Remove Dutch"));
    fireEvent.click(button("Save"));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ subtitleLanguages: ["en"] }));
  });

  it("adds a time with Enter, without saving the form", async () => {
    start();
    await loaded();
    const input = screen.getByLabelText("Add a time");
    fireEvent.input(input, { target: { value: "22:30" } });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(screen.getByText("22:30")).toBeTruthy();
    expect(srv.calls).not.toContain("PUT /settings");
    expect(screen.getByRole("region", { name: "Search times" })).toBeTruthy();
    expect(screen.getByRole("region", { name: "Languages" })).toBeTruthy();
  });

  it("refuses a time that is not filled in", async () => {
    start();
    await loaded();
    fireEvent.click(button("Add time"));
    expect(await screen.findByText("Fill in 1 to 6 times, like 03:00.")).toBeTruthy();
  });

  it("shows today's downloads", async () => {
    start();
    await loaded();
    expect(await screen.findByText("Downloaded today: 3 / 20")).toBeTruthy();
  });

  it("leaves the status out while subtitles are off", async () => {
    srv.routes["GET /subtitles/status"] = () => [409, { error: "off", code: "subtitles_off" }];
    start();
    await loaded();
    await waitFor(() => expect(srv.calls).toContain("GET /subtitles/status"));
    expect(screen.queryByText(/Downloaded today/)).toBeNull();
  });
});

describe("Subtitles: providers", () => {
  it("lists them in order with their state", async () => {
    start();
    await loaded();
    expect(rowNames()).toEqual(["OpenSubtitles.com", "Gone Subs", "Fresh Subs"]);
    expect(screen.getByText("14 downloads left")).toBeTruthy();
    expect(screen.getByText("Not available in this build")).toBeTruthy();
    expect(screen.getByText("Not set up")).toBeTruthy();
    expect(screen.getByRole("switch", { name: "OpenSubtitles.com" }).getAttribute("aria-checked")).toBe("true");
    expect(screen.getByRole("switch", { name: "Fresh Subs" }).getAttribute("aria-checked")).toBe("false");
  });

  it("disables the switch of a provider that is not available", async () => {
    start();
    await loaded();
    expect((screen.getByRole("switch", { name: "Gone Subs" }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("switch", { name: "Fresh Subs" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("disables up on the first row and down on the last", async () => {
    start();
    await loaded();
    expect(button("Move OpenSubtitles.com up").disabled).toBe(true);
    expect(button("Move OpenSubtitles.com down").disabled).toBe(false);
    expect(button("Move Gone Subs up").disabled).toBe(false);
    expect(button("Move Gone Subs down").disabled).toBe(false);
    expect(button("Move Fresh Subs up").disabled).toBe(false);
    expect(button("Move Fresh Subs down").disabled).toBe(true);
  });

  it("disables both with one provider", async () => {
    providers = [opensubtitles];
    start();
    await loaded();
    expect(button("Move OpenSubtitles.com up").disabled).toBe(true);
    expect(button("Move OpenSubtitles.com down").disabled).toBe(true);
  });

  it("saves the order and the switches with the page's Save", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("switch", { name: "Fresh Subs" }));
    fireEvent.click(button("Move OpenSubtitles.com down"));
    expect(rowNames()).toEqual(["Gone Subs", "OpenSubtitles.com", "Fresh Subs"]);
    expect(screen.getByText("You have unsaved changes")).toBeTruthy();
    fireEvent.click(button("Save"));
    await waitFor(() =>
      expect(srv.bodies["PUT /subtitles/providers"]).toEqual({
        order: ["gone", "opensubtitles", "fresh"],
        enabled: { fresh: true },
      }),
    );
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(srv.calls).not.toContain("PUT /settings");
    expect(rowNames()).toEqual(["Gone Subs", "OpenSubtitles.com", "Fresh Subs"]);
    expect(screen.getByRole("switch", { name: "Fresh Subs" }).getAttribute("aria-checked")).toBe("true");
  });

  it("sends the settings first, then the providers", async () => {
    start();
    await loaded();
    fireEvent.change(screen.getByLabelText("Add a language"), { target: { value: "en" } });
    fireEvent.click(screen.getByRole("switch", { name: "OpenSubtitles.com" }));
    fireEvent.click(button("Save"));
    await waitFor(() => expect(srv.bodies["PUT /subtitles/providers"]).toEqual({ order: ["opensubtitles", "gone", "fresh"], enabled: { opensubtitles: false } }));
    expect(srv.bodies["PUT /settings"]).toEqual({ subtitleLanguages: ["en"] });
    const puts = srv.calls.filter((c) => c.startsWith("PUT"));
    expect(puts).toEqual(["PUT /settings", "PUT /subtitles/providers"]);
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
  });

  it("does not send the providers when the settings fail", async () => {
    srv.routes["PUT /settings"] = () => [400, { error: "bad", code: "invalid_subtitle_languages" }];
    start();
    await loaded();
    fireEvent.change(screen.getByLabelText("Add a language"), { target: { value: "en" } });
    fireEvent.click(screen.getByRole("switch", { name: "OpenSubtitles.com" }));
    fireEvent.click(button("Save"));
    expect(await screen.findByText("Check the highlighted fields.")).toBeTruthy();
    expect(srv.calls).not.toContain("PUT /subtitles/providers");
    // The input stays.
    expect(screen.getByRole("switch", { name: "OpenSubtitles.com" }).getAttribute("aria-checked")).toBe("false");
  });

  it("keeps the saved settings when the providers fail, and retries only the providers", async () => {
    let fail = true;
    srv.routes["PUT /subtitles/providers"] = (b): Reply =>
      fail ? [400, { error: "no", code: "provider_unavailable" }] : [200, applyProviders(b as Parameters<typeof applyProviders>[0])];
    start();
    await loaded();
    fireEvent.change(screen.getByLabelText("Add a language"), { target: { value: "en" } });
    fireEvent.click(screen.getByRole("switch", { name: "Fresh Subs" }));
    fireEvent.click(button("Save"));
    expect(await screen.findByText("This provider isn't available in this build.")).toBeTruthy();
    expect(srv.settings.subtitleLanguages).toEqual(["en"]);
    expect(screen.getByText("English")).toBeTruthy();
    expect(screen.getByText("You have unsaved changes")).toBeTruthy();
    expect(screen.getByRole("switch", { name: "Fresh Subs" }).getAttribute("aria-checked")).toBe("true");
    fail = false;
    srv.calls = [];
    fireEvent.click(button("Save"));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(srv.calls.filter((c) => c.startsWith("PUT"))).toEqual(["PUT /subtitles/providers"]);
    expect(srv.bodies["PUT /subtitles/providers"]).toEqual({ order: ["opensubtitles", "gone", "fresh"], enabled: { fresh: true } });
  });

  it("shows a failed providers save in the bar", async () => {
    srv.routes["PUT /subtitles/providers"] = () => [400, { error: "no", code: "provider_unavailable" }];
    start();
    await loaded();
    fireEvent.click(screen.getByRole("switch", { name: "Fresh Subs" }));
    fireEvent.click(button("Save"));
    expect(await screen.findByText("This provider isn't available in this build.")).toBeTruthy();
    expect(screen.getByText("You have unsaved changes")).toBeTruthy();
  });

  it("Discard puts the order and the switches back", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("switch", { name: "OpenSubtitles.com" }));
    fireEvent.click(button("Move Fresh Subs up"));
    expect(rowNames()).toEqual(["OpenSubtitles.com", "Fresh Subs", "Gone Subs"]);
    fireEvent.click(button("Discard"));
    expect(rowNames()).toEqual(["OpenSubtitles.com", "Gone Subs", "Fresh Subs"]);
    expect(screen.getByRole("switch", { name: "OpenSubtitles.com" }).getAttribute("aria-checked")).toBe("true");
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });

  it("moving back is not a change", async () => {
    start();
    await loaded();
    fireEvent.click(button("Move OpenSubtitles.com down"));
    fireEvent.click(button("Move OpenSubtitles.com up"));
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });
});

describe("Subtitles: Set up dialog", () => {
  async function openDialog(name: string) {
    start();
    await loaded();
    const row = screen.getByText(name).closest("li")!;
    fireEvent.click(within(row as HTMLElement).getByRole("button", { name: "Set up" }));
    return screen.findByRole("dialog", { name: `Set up ${name}` });
  }

  it("shows the provider's fields, a secret one empty", async () => {
    const dialog = await openDialog("OpenSubtitles.com");
    expect((within(dialog).getByLabelText("User name") as HTMLInputElement).value).toBe("me");
    const password = within(dialog).getByLabelText("Password") as HTMLInputElement;
    expect(password.value).toBe("");
    expect(password.type).toBe("password");
    expect(within(dialog).getByText("Saved")).toBeTruthy();
  });

  it("marks an optional account and says what it is for", async () => {
    const dialog = await openDialog("OpenSubtitles.com");
    expect(within(dialog).getByText(/Without an account OpenSubtitles allows only a few downloads a day/)).toBeTruthy();
    // The user name is optional; the saved password shows "Saved" instead.
    expect(within(dialog).getAllByText("Optional")).toHaveLength(1);
  });

  it("falls back to the field name for an unknown provider", async () => {
    const dialog = await openDialog("Fresh Subs");
    const key = within(dialog).getByLabelText("apiKey") as HTMLInputElement;
    expect(key.type).toBe("password");
    expect(within(dialog).queryByText("Saved")).toBeNull();
  });

  it("speaks Dutch", async () => {
    setLang("nl");
    start();
    await screen.findByText("OpenSubtitles.com");
    fireEvent.click(screen.getAllByRole("button", { name: "Instellen" })[0]);
    const dialog = await screen.findByRole("dialog", { name: "OpenSubtitles.com instellen" });
    expect(within(dialog).getByLabelText("Gebruikersnaam")).toBeTruthy();
    expect(within(dialog).getByLabelText("Wachtwoord")).toBeTruthy();
  });

  it("tests what is typed and shows the downloads left", async () => {
    srv.routes["POST /providers/opensubtitles/test"] = () => [200, { remaining: 12 }];
    const dialog = await openDialog("OpenSubtitles.com");
    fireEvent.input(within(dialog).getByLabelText("User name"), { target: { value: "other" } });
    fireEvent.input(within(dialog).getByLabelText("Password"), { target: { value: "pw" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Test" }));
    expect(await within(dialog).findByText("Works. Downloads left today: 12.")).toBeTruthy();
    expect(srv.bodies["POST /providers/opensubtitles/test"]).toEqual({ fields: { username: "other", password: "pw" } });
    expect(srv.calls).not.toContain("PUT /subtitles/providers");
  });

  it("tests with the saved secret when none is typed", async () => {
    srv.routes["POST /providers/opensubtitles/test"] = () => [200, { remaining: null }];
    const dialog = await openDialog("OpenSubtitles.com");
    fireEvent.click(within(dialog).getByRole("button", { name: "Test" }));
    expect(await within(dialog).findByText("Works.")).toBeTruthy();
    expect(srv.bodies["POST /providers/opensubtitles/test"]).toEqual({ fields: { username: "me" } });
  });

  it("shows a failed test", async () => {
    srv.routes["POST /providers/opensubtitles/test"] = (): Reply => [502, { error: "refused", code: "subtitles_failed" }];
    const dialog = await openDialog("OpenSubtitles.com");
    fireEvent.click(within(dialog).getByRole("button", { name: "Test" }));
    expect(await within(dialog).findByText(/refused the login/)).toBeTruthy();
  });

  it("saves only the changed fields", async () => {
    const dialog = await openDialog("OpenSubtitles.com");
    fireEvent.input(within(dialog).getByLabelText("User name"), { target: { value: " new " } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /providers/opensubtitles"]).toEqual({ fields: { username: "new" } }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("reloads today's downloads after a save and after a Remove", async () => {
    const statusCalls = () => srv.calls.filter((c) => c === "GET /subtitles/status").length;
    const dialog = await openDialog("OpenSubtitles.com");
    await waitFor(() => expect(statusCalls()).toBe(1));
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove Password" }));
    await waitFor(() => expect(statusCalls()).toBe(2));
    fireEvent.input(within(dialog).getByLabelText("User name"), { target: { value: "new" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(statusCalls()).toBe(3));
  });

  it("saves a typed secret", async () => {
    const dialog = await openDialog("Fresh Subs");
    fireEvent.input(within(dialog).getByLabelText("apiKey"), { target: { value: "k3y" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /providers/fresh"]).toEqual({ fields: { apiKey: "k3y" } }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("keeps the page's unsaved order when the dialog saves", async () => {
    start();
    await loaded();
    fireEvent.click(button("Move OpenSubtitles.com down"));
    const row = screen.getByText("Fresh Subs").closest("li")!;
    fireEvent.click(within(row as HTMLElement).getByRole("button", { name: "Set up" }));
    const dialog = await screen.findByRole("dialog", { name: "Set up Fresh Subs" });
    fireEvent.input(within(dialog).getByLabelText("apiKey"), { target: { value: "k3y" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(rowNames()).toEqual(["Gone Subs", "OpenSubtitles.com", "Fresh Subs"]);
    expect(screen.getByText("You have unsaved changes")).toBeTruthy();
    expect(srv.bodies["PUT /providers/fresh"]).toEqual({ fields: { apiKey: "k3y" } });
  });

  it("closes without a request when nothing changed", async () => {
    const dialog = await openDialog("OpenSubtitles.com");
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(srv.calls).not.toContain("PUT /subtitles/providers");
  });

  it("removes a saved password at once, keeping the dialog open", async () => {
    srv.routes["PUT /providers/opensubtitles"] = (b) => {
      const list = applyProviders({ fields: { opensubtitles: (b as { fields: Record<string, string> }).fields } });
      providers = list.map((p) => (p.id === "opensubtitles" ? { ...p, configured: false } : p));
      return [200, full(providers[0])];
    };
    const dialog = await openDialog("OpenSubtitles.com");
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove Password" }));
    await waitFor(() => expect(srv.bodies["PUT /providers/opensubtitles"]).toEqual({ fields: { password: "" } }));
    await waitFor(() => expect(within(dialog).queryByRole("button", { name: "Remove Password" })).toBeNull());
    expect(within(dialog).queryByText("Saved")).toBeNull();
    expect(screen.getByRole("dialog", { name: "Set up OpenSubtitles.com" })).toBe(dialog);
    const row = screen.getByText("OpenSubtitles.com", { selector: ".provider-name" }).closest("li")!;
    expect(await within(row as HTMLElement).findByText("Not set up")).toBeTruthy();
  });

  it("offers no Remove for a secret that is not saved", async () => {
    const dialog = await openDialog("Fresh Subs");
    expect(within(dialog).queryByRole("button", { name: /^Remove/ })).toBeNull();
  });

  it("asks before dropping typed values on Cancel", async () => {
    const dialog = await openDialog("OpenSubtitles.com");
    fireEvent.input(within(dialog).getByLabelText("User name"), { target: { value: "other" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    const ask = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(ask).getByRole("button", { name: "Keep editing" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Discard changes?" })).toBeNull());
    expect((within(dialog).getByLabelText("User name") as HTMLInputElement).value).toBe("other");
    fireEvent.keyDown(within(dialog).getByLabelText("User name"), { key: "Escape" });
    const again = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(again).getByRole("button", { name: "Discard" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(srv.calls).not.toContain("PUT /subtitles/providers");
  });

  it("closes at once on Cancel when nothing was typed", async () => {
    const dialog = await openDialog("OpenSubtitles.com");
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("shows a field error in the dialog", async () => {
    srv.routes["PUT /providers/opensubtitles"] = () => [400, { error: "bad", code: "invalid_provider_field" }];
    const dialog = await openDialog("OpenSubtitles.com");
    fireEvent.input(within(dialog).getByLabelText("User name"), { target: { value: "x" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await within(dialog).findByText(/Check the fields/)).toBeTruthy();
  });
});
