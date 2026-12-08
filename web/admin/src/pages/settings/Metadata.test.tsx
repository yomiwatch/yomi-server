import { fireEvent, screen, waitFor, within } from "@solidjs/testing-library";
import { describe, expect, it } from "vitest";
import { baseSettings, open, srv, useFakeServer } from "./testServer";

useFakeServer();

function start() {
  open("settings/metadata");
}

async function loaded(): Promise<HTMLInputElement> {
  return (await screen.findByRole("radio", { name: /Own key/ })) as HTMLInputElement;
}

describe("Metadata", () => {
  it("loads the settings", async () => {
    start();
    await loaded();
    expect(screen.getByRole("heading", { level: 1, name: "Metadata" })).toBeTruthy();
    expect((screen.getByRole("radio", { name: /Use the built-in key/ }) as HTMLInputElement).checked).toBe(true);
    // Nothing changed: no save bar.
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });

  it("shows the TMDB attribution", async () => {
    start();
    await loaded();
    expect(screen.getByText("This product uses the TMDB API but is not endorsed or certified by TMDB.")).toBeTruthy();
  });

  it("sends an own TMDB key and removes it after confirming", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own key/ }));
    // Not a sign-in password: browsers mustn't offer the admin's password here.
    expect(screen.getByLabelText("TMDB API key").getAttribute("autocomplete")).toBe("new-password");
    fireEvent.input(screen.getByLabelText("TMDB API key"), { target: { value: "abc123" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ tmdbKey: "abc123" }));
    expect(await screen.findByText("In use: your own key.")).toBeTruthy();
    expect((screen.getByLabelText("TMDB API key") as HTMLInputElement).value).toBe("");

    fireEvent.click(await screen.findByRole("button", { name: "Remove own key" }));
    const dialog = await screen.findByRole("dialog", { name: "Remove own key?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove own key" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ tmdbKey: "" }));
    expect(await screen.findByText("In use: the built-in key.")).toBeTruthy();
    expect((screen.getByRole("radio", { name: /Use the built-in key/ }) as HTMLInputElement).checked).toBe(true);
  });

  it("asks before switching away from a saved own key, and keeps it on cancel", async () => {
    srv.settings = { ...baseSettings, hasOwnTmdbKey: true, tmdbKeySource: "own" };
    start();
    await loaded();
    expect((screen.getByRole("radio", { name: /Own key/ }) as HTMLInputElement).checked).toBe(true);
    fireEvent.click(screen.getByRole("radio", { name: /Use the built-in key/ }));
    const dialog = await screen.findByRole("dialog", { name: "Remove own key?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect((screen.getByRole("radio", { name: /Own key/ }) as HTMLInputElement).checked).toBe(true);
    expect(srv.calls).not.toContain("PUT /settings");
  });

  it("does not show an earlier removal error when the confirmation opens again", async () => {
    srv.settings = { ...baseSettings, hasOwnTmdbKey: true, tmdbKeySource: "own" };
    srv.routes["PUT /settings"] = () => [500, { error: "boom", code: "internal_error" }];
    start();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Remove own key" }));
    let dialog = await screen.findByRole("dialog", { name: "Remove own key?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove own key" }));
    expect(await within(dialog).findByRole("alert")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    fireEvent.click(screen.getByRole("button", { name: "Remove own key" }));
    dialog = await screen.findByRole("dialog", { name: "Remove own key?" });
    expect(within(dialog).queryByRole("alert")).toBeNull();
  });
});

describe("Metadata layout", () => {
  it("does not nest field wrappers", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own key/ }));
    expect(document.querySelector(".field .field")).toBeNull();
  });
});

describe("Metadata without a TMDB key", () => {
  it("does not claim a built-in key works when there is none", async () => {
    srv.settings = { ...baseSettings, tmdbKeySource: "" };
    start();
    await loaded();
    expect(screen.queryByText("Works right away, nothing to set up.")).toBeNull();
    expect(screen.queryByRole("radio", { name: /Use the built-in key/ })).toBeNull();
    expect((screen.getByRole("radio", { name: /No key/ }) as HTMLInputElement).checked).toBe(true);
    expect(screen.getByText("No TMDB key available: covers and descriptions are missing. Enter your own key.")).toBeTruthy();
  });

  it("asks for the key when Own key is chosen with an empty field", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own key/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Enter your TMDB key.")).toBeTruthy();
    expect(screen.getByLabelText("TMDB API key").getAttribute("aria-invalid")).toBe("true");
    expect(srv.calls).not.toContain("PUT /settings");
  });
});
