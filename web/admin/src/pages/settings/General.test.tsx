import { fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import { describe, expect, it } from "vitest";
import App from "../../App";
import { setLang } from "../../i18n";
import { baseSettings, open, ratingSystems, srv, useFakeServer, type Reply } from "./testServer";

useFakeServer();

function start() {
  open("settings/general");
}

async function loaded(): Promise<HTMLInputElement> {
  return (await screen.findByLabelText("Server name")) as HTMLInputElement;
}

describe("General", () => {
  it("asks GET /settings and GET /status once on a full load", async () => {
    start();
    await loaded();
    expect(await screen.findByText("Version 1.2.3")).toBeTruthy();
    expect(srv.calls.filter((c) => c === "GET /settings")).toHaveLength(1);
    expect(srv.calls.filter((c) => c === "GET /status")).toHaveLength(1);
  });

  it("loads the settings", async () => {
    start();
    expect((await loaded()).value).toBe("Home server");
    expect(screen.getByRole("heading", { level: 1, name: "General" })).toBeTruthy();
    // The page's heading names the card: no second "General" above it.
    expect(screen.queryByRole("heading", { level: 2, name: "General" })).toBeNull();
    expect((screen.getByLabelText("Language of titles and descriptions") as HTMLSelectElement).value).toBe("nl-NL");
    // Nothing changed: no save bar.
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });

  it("does not nest field wrappers", async () => {
    start();
    await loaded();
    expect(document.querySelector(".field .field")).toBeNull();
  });
});

describe("General save bar", () => {
  it("appears only when something changed, and Discard puts the saved values back", async () => {
    start();
    const name = await loaded();
    expect(screen.queryByRole("region", { name: "You have unsaved changes" })).toBeNull();
    fireEvent.input(name, { target: { value: "Attic" } });
    const bar = await screen.findByRole("region", { name: "You have unsaved changes" });
    expect(within(bar).getByText("You have unsaved changes")).toBeTruthy();
    expect(within(bar).getByRole("button", { name: "Save" })).toBeTruthy();
    fireEvent.click(within(bar).getByRole("button", { name: "Discard" }));
    expect((screen.getByLabelText("Server name") as HTMLInputElement).value).toBe("Home server");
    // The focus goes back to the changed control, not to the top of the page.
    expect(document.activeElement).toBe(name);
    await waitFor(() => expect(screen.queryByRole("region", { name: "You have unsaved changes" })).toBeNull());
    expect(srv.calls).not.toContain("PUT /settings");
    // Back as it was: leaving doesn't ask.
    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Devices" })).toBeTruthy();
  });

  it("disappears when the change is undone by hand", async () => {
    start();
    const name = await loaded();
    fireEvent.input(name, { target: { value: "Attic" } });
    await screen.findByText("You have unsaved changes");
    fireEvent.input(name, { target: { value: "Home server" } });
    await waitFor(() => expect(screen.queryByText("You have unsaved changes")).toBeNull());
  });

  it("says it saved and hides Save afterwards", async () => {
    start();
    fireEvent.input(await loaded(), { target: { value: "Attic" } });
    const save = screen.getByRole("button", { name: "Save" });
    save.focus();
    fireEvent.click(save);
    const notice = await screen.findByText("Settings saved.");
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
    // The focus doesn't get lost with the button.
    expect(document.activeElement).toBe(notice);
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });
});

describe("General save bar field errors", () => {
  it("focuses a field the server refused", async () => {
    srv.routes["PUT /settings"] = () => [400, { error: "bad name", code: "invalid_server_name" }];
    start();
    const name = await loaded();
    fireEvent.input(name, { target: { value: "x" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(name.getAttribute("aria-invalid")).toBe("true"));
    expect(document.activeElement).toBe(name);
    expect(screen.getByText("Check the highlighted fields.")).toBeTruthy();
  });
});

describe("General language of the admin pages", () => {
  it("comes right after the server name in General, without a card of its own", async () => {
    start();
    await loaded();
    const general = screen.getByRole("region", { name: "General" });
    const fields = [...general.querySelectorAll("input, select")];
    expect(fields[0]).toBe(screen.getByLabelText("Server name"));
    expect(fields[1]).toBe(screen.getByLabelText("Language of the admin pages"));
    expect(screen.queryByRole("heading", { name: "Language" })).toBeNull();
  });

  it("switches the language at once, remembers it and sets it on <html>", async () => {
    start();
    await loaded();
    const select = screen.getByLabelText("Language of the admin pages") as HTMLSelectElement;
    expect(select.value).toBe("en");
    expect(screen.getByRole("option", { name: "Nederlands" }).getAttribute("lang")).toBe("nl");
    fireEvent.change(select, { target: { value: "nl" } });
    expect(await screen.findByRole("heading", { level: 1, name: "Algemeen" })).toBeTruthy();
    expect(localStorage.getItem("yomi.lang")).toBe("nl");
    expect(document.documentElement.lang).toBe("nl");
    // Not a setting of the server: no save bar.
    expect(screen.queryByRole("region", { name: "Je hebt niet-opgeslagen wijzigingen" })).toBeNull();
    expect(srv.calls).not.toContain("PUT /settings");
  });
});

describe("General metadata language", () => {
  const select = async () => (await screen.findByLabelText("Language of titles and descriptions")) as HTMLSelectElement;

  it("shows the metadata language with a hint", async () => {
    srv.settings = { ...baseSettings, metadataLanguage: "de-DE" };
    start();
    await loaded();
    expect((await select()).value).toBe("de-DE");
    expect(screen.getByRole("option", { name: "German (Germany)" })).toBeTruthy();
    expect(screen.getByRole("option", { name: "English (United States)" })).toBeTruthy();
    expect(screen.getByRole("option", { name: "Portuguese (Brazil)" })).toBeTruthy();
    expect(
      screen.getByText("English is used for anything that is missing in this language. Changing it fetches all titles and descriptions again in the background."),
    ).toBeTruthy();
  });

  it("sends only the chosen metadata language", async () => {
    start();
    await loaded();
    fireEvent.change(await select(), { target: { value: "fr-FR" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ metadataLanguage: "fr-FR" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Save" })).toBeNull());
    expect((await select()).value).toBe("fr-FR");
  });

  it("keeps a stored language that is not in the list", async () => {
    srv.settings = { ...baseSettings, metadataLanguage: "is-IS" };
    start();
    await loaded();
    expect((await select()).value).toBe("is-IS");
  });

  it("shows a refused language at the field", async () => {
    srv.routes["PUT /settings"] = () => [400, { error: "bad", code: "invalid_metadata_language" }];
    start();
    await loaded();
    const s = await select();
    fireEvent.change(s, { target: { value: "fr-FR" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(s.getAttribute("aria-invalid")).toBe("true"));
    expect(screen.getByText("Choose a language from the list.")).toBeTruthy();
  });

  it("speaks Dutch", async () => {
    setLang("nl");
    srv.settings = { ...baseSettings, metadataLanguage: "de-DE" };
    start();
    const s = (await screen.findByLabelText("Taal van titels en beschrijvingen")) as HTMLSelectElement;
    expect(s.value).toBe("de-DE");
    expect(screen.getByRole("option", { name: "Duits (Duitsland)" })).toBeTruthy();
    expect(
      screen.getByText("Wat in deze taal ontbreekt, komt in het Engels. Na een wijziging worden alle titels en beschrijvingen op de achtergrond opnieuw opgehaald."),
    ).toBeTruthy();
  });
});

describe("General rating country", () => {
  it("offers the rating systems and sends the chosen country", async () => {
    start();
    await loaded();
    const select = (await screen.findByLabelText("Age ratings")) as HTMLSelectElement;
    await screen.findByRole("option", { name: "United States (MPA)" });
    expect(select.value).toBe("NL");
    expect(screen.getByRole("option", { name: "Netherlands (Kijkwijzer)" })).toBeTruthy();
    fireEvent.change(select, { target: { value: "US" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ ratingCountry: "US" }));
  });

  it("shares the rating systems another page is loading instead of asking again", async () => {
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    srv.routes["GET /rating-systems"] = async () => {
      await gate;
      return [200, ratingSystems] as Reply;
    };
    window.history.replaceState(null, "", "/admin/profiles");
    render(() => <App />);
    await waitFor(() => expect(srv.calls).toContain("GET /rating-systems"));
    fireEvent.click(await screen.findByRole("link", { name: "Settings" }));
    await loaded();
    release();
    expect(await screen.findByRole("option", { name: "United States (MPA)" })).toBeTruthy();
    expect(srv.calls.filter((c) => c === "GET /rating-systems")).toHaveLength(1);
  });

  it("still shows the current country when the rating systems can't be loaded", async () => {
    srv.routes["GET /rating-systems"] = () => [500, { error: "boom", code: "internal_error" }];
    start();
    await loaded();
    const select = (await screen.findByLabelText("Age ratings")) as HTMLSelectElement;
    expect(select.value).toBe("NL");
    expect(screen.getByRole("option", { name: "Netherlands" })).toBeTruthy();
    expect(screen.getByText("The list of countries couldn't be loaded.")).toBeTruthy();
    srv.routes["GET /rating-systems"] = () => [200, ratingSystems];
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("option", { name: "United States (MPA)" })).toBeTruthy();
    expect(screen.queryByText("The list of countries couldn't be loaded.")).toBeNull();
  });
});

describe("General unsaved changes", () => {
  it("asks before leaving with unsaved changes and stays on Keep editing", async () => {
    start();
    const name = await loaded();
    fireEvent.input(name, { target: { value: "Attic" } });
    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    const ask = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(ask).getByRole("button", { name: "Keep editing" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(window.location.pathname).toBe("/admin/settings/general");
    expect((screen.getByLabelText("Server name") as HTMLInputElement).value).toBe("Attic");

    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    const again = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(again).getByRole("button", { name: "Discard" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Devices" })).toBeTruthy();
    expect(window.location.pathname).toBe("/admin/devices");
  });

  it("leaves without asking when nothing changed", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Devices" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("leaves without asking after saving", async () => {
    start();
    fireEvent.input(await loaded(), { target: { value: "Attic" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Devices" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("settings toggles update check", async () => {
    srv.settings = { ...baseSettings, updateCheck: true };
    start();
    await loaded();
    const sw = screen.getByRole("switch", { name: "Check for updates" });
    expect(sw.getAttribute("aria-checked")).toBe("true");
    expect(screen.getByText("Once a day Yomi asks yomi.watch for the newest version. Nothing about you or your library is sent.")).toBeTruthy();
    fireEvent.click(sw);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ updateCheck: false }));
  });

  it("announce on the local network: shown on, sends false when turned off", async () => {
    srv.settings = { ...baseSettings, announceLan: undefined };
    start();
    await loaded();
    const sw = screen.getByRole("switch", { name: "Announce on the local network" });
    expect(sw.getAttribute("aria-checked")).toBe("true");
    expect(screen.getByText("Lets the Yomi app on a phone find this server on your home network.")).toBeTruthy();
    fireEvent.click(sw);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ announceLan: false }));
  });

  it("password before changes: shown off by default, sends true when turned on", async () => {
    start();
    await loaded();
    const sw = screen.getByRole("switch", { name: "Ask for the password before changes" });
    expect(sw.getAttribute("aria-checked")).toBe("false");
    fireEvent.click(sw);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ adminConfirmPassword: true }));
  });

  it("hides the announce switch on a VPS", async () => {
    srv.routes["GET /internet"] = () => [200, { vps: true, available: true, reason: "", enabled: true, adminEnabled: true }];
    start();
    await loaded();
    await waitFor(() => expect(srv.calls).toContain("GET /internet"));
    await waitFor(() => expect(screen.queryByRole("switch", { name: "Announce on the local network" })).toBeNull());
  });

  it("treats a missing updateCheck as on", async () => {
    start();
    await loaded();
    expect(screen.getByRole("switch", { name: "Check for updates" }).getAttribute("aria-checked")).toBe("true");
  });
});
