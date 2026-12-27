import { fireEvent, screen, waitFor } from "@solidjs/testing-library";
import { beforeEach, describe, expect, it } from "vitest";
import { fakeProviders, open, srv, useFakeServer } from "./testServer";

useFakeServer();

beforeEach(() => fakeProviders());

async function loaded() {
  await screen.findByRole("region", { name: "Covers and descriptions (TMDB)" });
}

describe("Metadata", () => {
  it("shows where the TMDB key comes from and links to the providers", async () => {
    open("settings/metadata");
    await loaded();
    expect(screen.getByRole("heading", { level: 1, name: "Metadata" })).toBeTruthy();
    expect(await screen.findByText("Yomi's key")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Manage providers" }).getAttribute("href")).toBe("/admin/settings/providers");
    // Read-only: no key field, no save bar.
    expect(screen.queryByLabelText("TMDB API key")).toBeNull();
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
  });

  it("shows the TMDB attribution", async () => {
    open("settings/metadata");
    await loaded();
    expect(screen.getByText("This product uses the TMDB API but is not endorsed or certified by TMDB.")).toBeTruthy();
  });

  it("shows an own key, and no key", async () => {
    fakeProviders();
    srv.providers[0].keySource = "own";
    open("settings/metadata");
    expect(await screen.findByText("Own key")).toBeTruthy();
  });

  it("says when there is no key", async () => {
    fakeProviders();
    srv.providers[0].keySource = "";
    open("settings/metadata");
    expect(await screen.findByText("No key")).toBeTruthy();
  });

  it("plays YouTube trailers by default, with the hint", async () => {
    open("settings/metadata");
    await loaded();
    expect(screen.getByRole("region", { name: "Trailers" })).toBeTruthy();
    const sw = screen.getByRole("switch", { name: "YouTube trailers" });
    expect(sw.getAttribute("aria-checked")).toBe("true");
    expect(sw.getAttribute("aria-describedby")).toBeTruthy();
    expect(screen.getByText("Titles without a trailer file play their trailer from TMDB. Yomi plays it in its own player, without ads.")).toBeTruthy();
  });

  it("saves YouTube trailers switched off", async () => {
    open("settings/metadata");
    await loaded();
    fireEvent.click(screen.getByRole("switch", { name: "YouTube trailers" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.calls).toContain("PUT /settings"));
    expect(srv.bodies["PUT /settings"]).toEqual({ youtubeTrailers: false });
    await screen.findByText("Settings saved.");
    expect(screen.getByRole("switch", { name: "YouTube trailers" }).getAttribute("aria-checked")).toBe("false");
  });

  it("shows YouTube trailers stored off as off", async () => {
    srv.settings = { ...srv.settings, youtubeTrailers: false };
    open("settings/metadata");
    await loaded();
    expect(screen.getByRole("switch", { name: "YouTube trailers" }).getAttribute("aria-checked")).toBe("false");
  });
});
