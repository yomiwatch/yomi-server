// The password confirmation before household changes: a 403
// password_confirmation_required from a protected call opens the dialog, a
// right password retries the call once, a wrong one stays in the dialog, and
// Cancel leaves the page as it was.
import { cleanup, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ManagedHousehold } from "../api/types";
import { anna, json, mountApp, type Call } from "../browse/test-server";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const kid = { id: 4, name: "Kees", color: "blue", hasPin: true, maxAge: 12, kidsOnly: false, hideSpoilers: true, audioLanguage: "", subtitleMode: "off" as const, subtitleLanguage: "" };
const data: ManagedHousehold = {
  household: { id: 1, name: "Jansen" },
  ages: [6, 12, 16],
  ratingSystem: { country: "NL", name: "Kijkwijzer", levels: [{ label: "AL", age: 0 }, { label: "6", age: 6 }, { label: "12", age: 12 }, { label: "16", age: 16 }, { label: "18", age: 18 }] },
  profiles: [kid],
  users: [{ id: 8, username: "family", profileId: null, canManage: true, isAdmin: false, lastLoginAt: null, locked: false, self: true }],
  invitations: [],
};

const needsPassword = () => json(403, { code: "password_confirmation_required" });

/**
 * The household page with a server that wants a confirmed password: until
 * POST /me/confirm-password with `right`, every change answers 403.
 */
function open(right = "secret-password") {
  let confirmed = false;
  const calls: Call[] = [];
  const all = mountApp(
    "/account/household",
    (c) => {
      calls.push(c);
      if (c.path === "/api/v1/web/household" && c.method === "GET") return data;
      if (c.path === "/api/v1/web/me/confirm-password") {
        if ((c.body as { password: string }).password !== right) return json(401, { code: "invalid_credentials" });
        confirmed = true;
        return json(204, null);
      }
      if (c.method !== "GET") return confirmed ? json(204, null) : needsPassword();
      return undefined;
    },
    { stored: anna, canManage: true },
  );
  return { calls, all };
}

// Saving with "Remove the PIN" sends PUT /profiles/4, then DELETE /profiles/4/pin.
const updateCalls = (calls: Call[]) => calls.filter((c) => c.method === "PUT" && c.path === "/api/v1/web/household/profiles/4");
const clearPinCalls = (calls: Call[]) => calls.filter((c) => c.method === "DELETE" && c.path === "/api/v1/web/household/profiles/4/pin");

async function removePin() {
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "Edit Kees" }));
  const dialog = await screen.findByRole("dialog");
  await user.click(within(dialog).getByRole("checkbox", { name: "Remove the PIN" }));
  await user.click(within(dialog).getByRole("button", { name: "Save" }));
  return user;
}

describe("password confirmation", () => {
  it("asks for the password when a change needs it", async () => {
    open();
    await removePin();
    const ask = await screen.findByRole("dialog", { name: "Confirm with your password" });
    expect(ask.textContent).toContain("For changes to your household we first ask for your password. Then not again for 10 minutes.");
    expect(within(ask).getByLabelText("Password")).toBeTruthy();
    expect(within(ask).getByRole("button", { name: "Confirm" })).toBeTruthy();
    expect(within(ask).getByRole("button", { name: "Cancel" })).toBeTruthy();
  });

  it("a right password retries the change once", async () => {
    const s = open();
    const user = await removePin();
    const ask = await screen.findByRole("dialog", { name: "Confirm with your password" });
    await user.type(within(ask).getByLabelText("Password"), "secret-password");
    await user.click(within(ask).getByRole("button", { name: "Confirm" }));
    await waitFor(() => expect(clearPinCalls(s.calls)).toHaveLength(1));
    expect(updateCalls(s.calls)).toHaveLength(2);
    expect(s.calls.find((c) => c.path === "/api/v1/web/me/confirm-password")?.body).toEqual({ password: "secret-password" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("a wrong password stays in the dialog", async () => {
    const s = open();
    const user = await removePin();
    const ask = await screen.findByRole("dialog", { name: "Confirm with your password" });
    await user.type(within(ask).getByLabelText("Password"), "wrong");
    await user.click(within(ask).getByRole("button", { name: "Confirm" }));
    expect((await within(ask).findByRole("alert")).textContent).toBe("Your password is wrong.");
    expect(screen.getByRole("dialog", { name: "Confirm with your password" })).toBeTruthy();
    expect(updateCalls(s.calls)).toHaveLength(1);
    expect(clearPinCalls(s.calls)).toHaveLength(0);
    // Still signed in: a wrong password here is not a sign-out.
    expect(window.location.pathname).toBe("/web/account/household");
  });

  it("cancel sends nothing more and leaves the page as it was", async () => {
    const s = open();
    const user = await removePin();
    const ask = await screen.findByRole("dialog", { name: "Confirm with your password" });
    await user.click(within(ask).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Confirm with your password" })).toBeNull());
    // The profile dialog is still open, without an error.
    const dialog = screen.getByRole("dialog", { name: "Edit profile Kees" });
    expect(within(dialog).queryByRole("alert")).toBeNull();
    expect(updateCalls(s.calls)).toHaveLength(1);
    expect(clearPinCalls(s.calls)).toHaveLength(0);
    expect(s.calls.some((c) => c.path === "/api/v1/web/me/confirm-password")).toBe(false);
  });

  it("also guards locking a TV", async () => {
    let confirmed = false;
    const calls: Call[] = [];
    const tv = { id: 1, name: "Living room", kind: "tv", lockedProfileId: null, lastSeen: new Date().toISOString(), current: false, username: null, canRemove: true, canLock: true };
    mountApp(
      "/account/devices",
      (c) => {
        calls.push(c);
        if (c.path === "/api/v1/web/devices" && c.method === "GET") return { devices: [tv] };
        if (c.path === "/api/v1/web/household") return { ...data, profiles: [{ ...anna, maxAge: null }] };
        if (c.path === "/api/v1/web/me/confirm-password") {
          confirmed = true;
          return json(204, null);
        }
        if (c.method === "PUT") return confirmed ? json(204, null) : needsPassword();
        return undefined;
      },
      { stored: anna, canManage: true },
    );
    const user = userEvent.setup();
    const select = await screen.findByRole("combobox", { name: "Profile of Living room" });
    await waitFor(() => expect(within(select).getAllByRole("option")).toHaveLength(2));
    await user.selectOptions(select, "Anna");
    const ask = await screen.findByRole("dialog", { name: "Confirm with your password" });
    await user.type(within(ask).getByLabelText("Password"), "secret-password");
    await user.click(within(ask).getByRole("button", { name: "Confirm" }));
    await waitFor(() => expect(calls.filter((c) => c.method === "PUT")).toHaveLength(2));
  });
});
