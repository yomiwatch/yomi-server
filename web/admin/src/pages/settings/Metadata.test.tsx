import { screen } from "@solidjs/testing-library";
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
});
