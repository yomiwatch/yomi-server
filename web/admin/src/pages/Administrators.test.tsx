import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../App";
import type { AdminListEntry } from "../api/types";
import { setLang } from "../i18n";

type Reply = [number, unknown?];

let routes: Record<string, (body: unknown) => Reply>;
let calls: string[];
let bodies: Record<string, unknown>;
let admins: AdminListEntry[];

const jesse: AdminListEntry = {
  id: 1,
  username: "jesse",
  mustChangePassword: false,
  createdAt: "2026-01-02T10:00:00Z",
  lastLoginAt: "2026-11-23T09:00:00Z",
  you: true,
};
const sanne: AdminListEntry = {
  id: 2,
  username: "sanne",
  mustChangePassword: false,
  createdAt: "2026-02-02T10:00:00Z",
  lastLoginAt: "2026-11-20T09:00:00Z",
  you: false,
};

beforeEach(() => {
  calls = [];
  bodies = {};
  admins = [jesse, sanne];
  routes = {
    "GET /session": () => [200, { setUp: true, onboardingDone: true, admin: { id: 1, username: "jesse", mustChangePassword: false, createdAt: "2026-01-02T10:00:00Z", lastLoginAt: null }, mustChangePassword: false }],
    "GET /settings": () => [200, { serverName: "Thuisserver", customUrl: "", onboardingDone: true }],
    "GET /admins": () => [200, admins],
    "POST /admins": (b) => {
      const username = (b as { username: string }).username;
      const admin = { id: 3, username, mustChangePassword: true, createdAt: "2026-11-23T10:00:00Z", lastLoginAt: null };
      admins = [...admins, { ...admin, you: false }];
      return [201, { admin, temporaryPassword: "lamp-rivier-71" }];
    },
    "POST /admins/2/reset-password": () => [200, { temporaryPassword: "boom-zee-42" }],
    "DELETE /admins/2": () => {
      admins = admins.filter((a) => a.id !== 2);
      return [204];
    },
  };
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const path = url.replace("/admin/api/v1", "");
    const key = `${init.method ?? "GET"} ${path}`;
    calls.push(key);
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    if (body !== undefined) bodies[key] = body;
    const handler = routes[key];
    const [code, data] = handler ? handler(body) : [404, { error: "not found", code: "not_found" }];
    return new Response(code === 204 ? null : JSON.stringify(data), { status: code, headers: { "Content-Type": "application/json" } });
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  setLang("en");
  localStorage.clear();
});

function start() {
  window.history.replaceState(null, "", "/admin/administrators");
  render(() => <App />);
}

async function row(name: string): Promise<HTMLElement> {
  const list = await screen.findByRole("list", { name: "Administrators" });
  const text = await within(list).findByText(name);
  const li = text.closest("li");
  if (!li) throw new Error(`no row for ${name}`);
  return li;
}

function stubClipboard(writeText: (s: string) => Promise<void>) {
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
}

describe("Administrators", () => {
  it("adds an administrator and shows the temporary password once", async () => {
    const writeText = vi.fn(async () => {});
    stubClipboard(writeText);
    start();
    await row("sanne");
    fireEvent.click(screen.getByRole("button", { name: "Add administrator" }));
    const add = await screen.findByRole("dialog", { name: "Add administrator" });
    fireEvent.input(within(add).getByRole("textbox", { name: "Username" }), { target: { value: "daan" } });
    fireEvent.click(within(add).getByRole("button", { name: "Add" }));

    const shown = await screen.findByRole("dialog", { name: "Temporary password" });
    expect(bodies["POST /admins"]).toEqual({ username: "daan" });
    const field = within(shown).getByRole("textbox", { name: "Temporary password" }) as HTMLInputElement;
    expect(field.value).toBe("lamp-rivier-71");
    expect(field.readOnly).toBe(true);
    expect(within(shown).getByText(/shown only once/)).toBeTruthy();

    fireEvent.click(within(shown).getByRole("button", { name: "Copy" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("lamp-rivier-71"));
    expect(await within(shown).findByText("Copied")).toBeTruthy();

    // The new administrator is in the list.
    expect(await row("daan")).toBeTruthy();

    fireEvent.click(within(shown).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.queryByDisplayValue("lamp-rivier-71")).toBeNull();
  });

  it("selects the password and explains the shortcut when copying fails", async () => {
    stubClipboard(async () => {
      throw new Error("denied");
    });
    start();
    await row("sanne");
    fireEvent.click(screen.getByRole("button", { name: "Add administrator" }));
    const add = await screen.findByRole("dialog", { name: "Add administrator" });
    fireEvent.input(within(add).getByRole("textbox", { name: "Username" }), { target: { value: "daan" } });
    fireEvent.click(within(add).getByRole("button", { name: "Add" }));
    const shown = await screen.findByRole("dialog", { name: "Temporary password" });
    fireEvent.click(within(shown).getByRole("button", { name: "Copy" }));
    expect(await within(shown).findByText("Press Ctrl+C / Cmd+C to copy.")).toBeTruthy();
    const field = within(shown).getByRole("textbox", { name: "Temporary password" }) as HTMLInputElement;
    expect(document.activeElement).toBe(field);
    expect(field.selectionStart).toBe(0);
    expect(field.selectionEnd).toBe("lamp-rivier-71".length);
  });

  it("shows an add error and keeps the input", async () => {
    routes["POST /admins"] = () => [409, { error: "taken", code: "username_taken" }];
    start();
    await row("sanne");
    fireEvent.click(screen.getByRole("button", { name: "Add administrator" }));
    const add = await screen.findByRole("dialog", { name: "Add administrator" });
    const input = within(add).getByRole("textbox", { name: "Username" }) as HTMLInputElement;
    fireEvent.input(input, { target: { value: "sanne" } });
    fireEvent.click(within(add).getByRole("button", { name: "Add" }));
    expect(await within(add).findByText("That username is already taken.")).toBeTruthy();
    expect(input.value).toBe("sanne");
    expect(screen.queryByRole("dialog", { name: "Temporary password" })).toBeNull();
  });

  it("marks your own row with You and offers no Delete or New password there", async () => {
    start();
    const mine = await row("jesse");
    expect(within(mine).getByText("You")).toBeTruthy();
    expect(within(mine).queryByRole("button", { name: /Delete/ })).toBeNull();
    expect(within(mine).queryByRole("button", { name: /New password/ })).toBeNull();
    const other = await row("sanne");
    expect(within(other).queryByText("You")).toBeNull();
    expect(within(other).getByRole("button", { name: "Delete sanne" })).toBeTruthy();
    expect(within(other).getByRole("button", { name: "New password for sanne" })).toBeTruthy();
  });

  it("deletes an administrator only after confirming", async () => {
    start();
    fireEvent.click(within(await row("sanne")).getByRole("button", { name: "Delete sanne" }));
    const confirm = await screen.findByRole("dialog", { name: "Delete sanne?" });
    expect(calls).not.toContain("DELETE /admins/2");
    fireEvent.click(within(confirm).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls).not.toContain("DELETE /admins/2");

    fireEvent.click(within(await row("sanne")).getByRole("button", { name: "Delete sanne" }));
    const again = await screen.findByRole("dialog", { name: "Delete sanne?" });
    fireEvent.click(within(again).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(calls).toContain("DELETE /admins/2"));
    await waitFor(() => expect(within(screen.getByRole("list", { name: "Administrators" })).queryByText("sanne")).toBeNull());
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("shows a delete error in the confirmation", async () => {
    routes["DELETE /admins/2"] = () => [409, { error: "last", code: "last_admin" }];
    start();
    fireEvent.click(within(await row("sanne")).getByRole("button", { name: "Delete sanne" }));
    const confirm = await screen.findByRole("dialog", { name: "Delete sanne?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Delete" }));
    expect(await within(confirm).findByRole("alert")).toBeTruthy();
  });

  it("gives another administrator a new password after confirming", async () => {
    stubClipboard(async () => {});
    start();
    fireEvent.click(within(await row("sanne")).getByRole("button", { name: "New password for sanne" }));
    const confirm = await screen.findByRole("dialog", { name: "New password for sanne?" });
    expect(calls).not.toContain("POST /admins/2/reset-password");
    fireEvent.click(within(confirm).getByRole("button", { name: "New password" }));
    const shown = await screen.findByRole("dialog", { name: "Temporary password" });
    expect((within(shown).getByRole("textbox", { name: "Temporary password" }) as HTMLInputElement).value).toBe("boom-zee-42");
    expect(screen.queryByRole("dialog", { name: "New password for sanne?" })).toBeNull();
  });

  it("returns focus to Add administrator after the temporary password is closed", async () => {
    stubClipboard(async () => {});
    const user = userEvent.setup();
    start();
    await row("sanne");
    const addButton = screen.getByRole("button", { name: "Add administrator" });
    await user.click(addButton);
    const add = await screen.findByRole("dialog", { name: "Add administrator" });
    await user.type(within(add).getByRole("textbox", { name: "Username" }), "daan");
    await user.click(within(add).getByRole("button", { name: "Add" }));
    const shown = await screen.findByRole("dialog", { name: "Temporary password" });
    await row("daan");
    await user.click(within(shown).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Add administrator" }));
  });

  it("returns focus to the row's New password button after the temporary password is closed", async () => {
    stubClipboard(async () => {});
    const user = userEvent.setup();
    start();
    await user.click(within(await row("sanne")).getByRole("button", { name: "New password for sanne" }));
    const confirm = await screen.findByRole("dialog", { name: "New password for sanne?" });
    await user.click(within(confirm).getByRole("button", { name: "New password" }));
    const shown = await screen.findByRole("dialog", { name: "Temporary password" });
    await user.click(within(shown).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(within(await row("sanne")).getByRole("button", { name: "New password for sanne" }));
  });

  it("keeps the list and offers a retry when a reload fails", async () => {
    start();
    fireEvent.click(within(await row("sanne")).getByRole("button", { name: "Delete sanne" }));
    const confirm = await screen.findByRole("dialog", { name: "Delete sanne?" });
    routes["GET /admins"] = () => [500, { error: "boom", code: "internal_error" }];
    fireEvent.click(within(confirm).getByRole("button", { name: "Delete" }));
    expect(await screen.findByText(/^Couldn't refresh/)).toBeTruthy();
    // The older list is still shown below the notice.
    expect(within(screen.getByRole("list", { name: "Administrators" })).getByText("sanne")).toBeTruthy();
    routes["GET /admins"] = () => [200, admins];
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(within(screen.getByRole("list", { name: "Administrators" })).queryByText("sanne")).toBeNull());
    expect(screen.queryByText(/^Couldn't refresh/)).toBeNull();
  });
});
