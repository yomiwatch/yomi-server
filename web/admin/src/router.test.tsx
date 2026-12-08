import { screen, waitFor } from "@solidjs/testing-library";
import { describe, expect, it } from "vitest";
import { open, useFakeServer } from "./pages/settings/testServer";

useFakeServer();

describe("settings routes", () => {
  it("sends /admin/settings to General", async () => {
    open("settings");
    expect(await screen.findByRole("heading", { level: 1, name: "General" })).toBeTruthy();
    await waitFor(() => expect(window.location.pathname).toBe("/admin/settings/general"));
  });

  it("sends an unknown settings page to General", async () => {
    open("settings/nope");
    expect(await screen.findByRole("heading", { level: 1, name: "General" })).toBeTruthy();
    await waitFor(() => expect(window.location.pathname).toBe("/admin/settings/general"));
  });
});
