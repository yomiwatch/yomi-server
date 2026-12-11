import { fireEvent, screen, waitFor, within } from "@solidjs/testing-library";
import { beforeEach, describe, expect, it } from "vitest";
import { fakeProviders, open, srv, useFakeServer } from "./testServer";

useFakeServer();

beforeEach(() => fakeProviders());

const card = (name: string) => screen.getByRole("region", { name });

async function loaded() {
  await screen.findByText("TMDB");
}

describe("Providers", () => {
  it("shows a card per kind with its providers, TMDB without Remove", async () => {
    open("settings/providers");
    await loaded();
    expect(screen.getByRole("heading", { level: 1, name: "Providers" })).toBeTruthy();
    const names = screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent);
    expect(names).toEqual(["Metadata", "Subtitles", "Segments"]);
    expect(within(card("Metadata")).getByText("TMDB")).toBeTruthy();
    expect(within(card("Metadata")).getByText("Yomi's key")).toBeTruthy();
    expect(within(card("Metadata")).queryByRole("button", { name: /Remove/ })).toBeNull();
    expect(within(card("Subtitles")).queryByText("OpenSubtitles.com")).toBeNull();
    expect(within(card("Segments")).getByText("No providers for segments yet.")).toBeTruthy();
    // Nothing left to add for metadata and segments.
    expect(within(card("Metadata")).queryByRole("button", { name: "Add provider" })).toBeNull();
    expect(within(card("Segments")).queryByRole("button", { name: "Add provider" })).toBeNull();
  });

  it("credits TheIntroDB in its row", async () => {
    srv.providers.push({
      id: "theintrodb", kind: "segments", name: "TheIntroDB", added: true, available: true, configured: true, removable: true,
      testable: false, quota: false, remaining: null, fields: [],
    });
    open("settings/providers");
    await loaded();
    const link = within(card("Segments")).getByRole("link", { name: "theintrodb.org" }) as HTMLAnchorElement;
    expect(link.href).toBe("https://theintrodb.org/");
    expect(within(card("Segments")).getByText(/Segment timestamps from/)).toBeTruthy();
  });

  it("adds a provider and opens its dialog when it is not set up", async () => {
    open("settings/providers");
    await loaded();
    fireEvent.click(within(card("Subtitles")).getByRole("button", { name: "Add provider" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "OpenSubtitles.com" }));
    await waitFor(() => expect(srv.calls).toContain("POST /providers/opensubtitles"));
    expect(await within(card("Subtitles")).findByText("OpenSubtitles.com")).toBeTruthy();
    expect(await screen.findByRole("dialog", { name: "Set up OpenSubtitles.com" })).toBeTruthy();
    // Added: the menu is gone.
    expect(within(card("Subtitles")).queryByRole("button", { name: "Add provider" })).toBeNull();
  });

  it("removes a provider after confirming, and offers it again", async () => {
    srv.providers[1].added = true;
    open("settings/providers");
    await within(await screen.findByRole("region", { name: "Subtitles" })).findByText("OpenSubtitles.com");
    fireEvent.click(screen.getByRole("button", { name: "Remove OpenSubtitles.com" }));
    const dialog = await screen.findByRole("dialog", { name: "Remove provider" });
    expect(within(dialog).getByText("Remove OpenSubtitles.com? Its login is deleted and it is no longer used for subtitles.")).toBeTruthy();
    expect(srv.calls).not.toContain("DELETE /providers/opensubtitles");
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(srv.calls).toContain("DELETE /providers/opensubtitles"));
    await waitFor(() => expect(within(card("Subtitles")).queryByText("OpenSubtitles.com")).toBeNull());
    fireEvent.click(within(card("Subtitles")).getByRole("button", { name: "Add provider" }));
    expect(await screen.findByRole("menuitem", { name: "OpenSubtitles.com" })).toBeTruthy();
  });

  it("sets up TMDB with an own key", async () => {
    open("settings/providers");
    await loaded();
    fireEvent.click(within(card("Metadata")).getByRole("button", { name: "Set up" }));
    const dialog = await screen.findByRole("dialog", { name: "Set up TMDB" });
    expect(within(dialog).getByText("Empty: Yomi's key is used")).toBeTruthy();
    fireEvent.input(within(dialog).getByLabelText("Own API key"), { target: { value: "abc123" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /providers/tmdb"]).toEqual({ fields: { key: "abc123" } }));
    expect(await within(card("Metadata")).findByText("Own key")).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("has a Test button for OpenSubtitles, not for TMDB", async () => {
    srv.providers[1].added = true;
    open("settings/providers");
    await loaded();
    fireEvent.click(within(card("Metadata")).getByRole("button", { name: "Set up" }));
    const tmdb = await screen.findByRole("dialog", { name: "Set up TMDB" });
    expect(within(tmdb).queryByRole("button", { name: "Test" })).toBeNull();
    fireEvent.click(within(tmdb).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    fireEvent.click(within(card("Subtitles")).getByRole("button", { name: "Set up" }));
    const os = await screen.findByRole("dialog", { name: "Set up OpenSubtitles.com" });
    fireEvent.click(within(os).getByRole("button", { name: "Test" }));
    expect(await within(os).findByText("Works. Downloads left today: 12.")).toBeTruthy();
    expect(srv.calls).toContain("POST /providers/opensubtitles/test");
  });
});
