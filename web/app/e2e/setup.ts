// What the web version's specs need on the real server (../../admin/e2e/server.ts):
// a set-up server with the tiny test movie scanned into a library, and
// invitations into a new household made through the admin API.
import { expect, type Page } from "@playwright/test";
import { originOf, startServer, userCookie, type RunningServer } from "../../admin/e2e/server";

export interface WebServer {
  server: RunningServer;
  libraryId: number;
  /** Calls the admin API from Node as the administrator of the setup (its user cookie). */
  admin(method: string, path: string, body?: unknown): Promise<Response>;
  /** A web address on the server, e.g. url("login"). */
  url(path: string): string;
  /** Invites someone into a new household `household` that manages itself; returns the token of the link. */
  invite(household: string): Promise<string>;
}

/** Starts a server with the web version embedded, sets it up and scans Movies/Tiny (2020).mkv. */
export async function startWebServer(): Promise<WebServer> {
  const server = await startServer({ webApp: true });
  const origin = originOf(server.adminAPI);
  try {
    const res = await fetch(`${server.adminAPI}/setup`, {
      method: "POST",
      headers: { "Content-Type": "application/json", Origin: origin },
      body: JSON.stringify({ serverName: "Home", username: "jesse", password: "a-long-password", language: "en" }),
    });
    expect(res.status, "POST /setup").toBe(201);
    // The setup signs the first administrator in with the user cookie.
    const cookie = userCookie(res);
    const admin = async (method: string, path: string, body?: unknown) => {
      const r = await fetch(`${server.adminAPI}${path}`, {
        method,
        headers: { "Content-Type": "application/json", Cookie: cookie, Origin: origin },
        body: body === undefined ? undefined : JSON.stringify(body),
      });
      expect(r.ok, `${method} ${path}: ${r.status}`).toBe(true);
      return r;
    };
    await admin("PUT", "/settings", { onboardingDone: true });
    const lib = (await (await admin("POST", "/libraries", { kind: "movies", path: `${server.mediaDir}/Movies` })).json()) as { id: number };
    await admin("POST", `/libraries/${lib.id}/scan`);
    await expect
      .poll(
        async () => {
          const libs = (await (await admin("GET", "/libraries")).json()) as { id: number; itemCount: number; scanning: boolean }[];
          const l = libs.find((x) => x.id === lib.id);
          return l !== undefined && !l.scanning && l.itemCount === 1;
        },
        { message: "the test movie is scanned", timeout: 60_000 },
      )
      .toBe(true);

    return {
      server,
      libraryId: lib.id,
      admin,
      url: (path) => new URL(path, server.webURL).toString(),
      async invite(household) {
        const r = await admin("POST", "/invitations", {
          label: `Family ${household}`,
          householdId: null,
          newHouseholdName: household,
          libraryIds: [lib.id],
          profileId: null,
          canManage: true,
        });
        const { url } = (await r.json()) as { url: string };
        const token = /\/invite\/([^/?#]+)$/.exec(url)?.[1];
        expect(token, `the invitation link ends with its token: ${url}`).toBeTruthy();
        return token!;
      },
    };
  } catch (e) {
    await server.stop();
    throw e;
  }
}

/** On the open invitation page: creates the account and waits for the profile choice. */
export async function acceptInvitation(page: Page, username: string, password: string): Promise<void> {
  await expect(page.getByRole("heading", { level: 1, name: /invited you to watch along/ })).toBeVisible();
  await page.getByLabel("Choose a username").fill(username);
  await page.getByLabel("Choose a password").fill(password);
  await page.getByRole("button", { name: "Create account" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Who's watching?" })).toBeVisible();
}

/** On the household page: adds a profile with an optional PIN through the "Add profile" dialog. */
/**
 * Adds a profile in Manage household. `confirmWith`: the user's password, for
 * the first change (the server then asks for it; 10 minutes not again).
 */
export async function addProfile(page: Page, name: string, pin?: string, confirmWith?: string): Promise<void> {
  // An empty household shows the button twice: in the header and in the empty state.
  await page.getByRole("main").getByRole("button", { name: "Add profile" }).first().click();
  const dialog = page.getByRole("dialog", { name: "Add profile" });
  await dialog.getByLabel("Name").fill(name);
  if (pin) {
    await dialog.getByRole("switch", { name: "PIN" }).click();
    await dialog.getByLabel("PIN", { exact: true }).and(dialog.locator("input[type=password]")).fill(pin);
  }
  await dialog.getByRole("button", { name: "Save" }).click();
  if (confirmWith !== undefined) await confirmPassword(page, confirmWith);
  await expect(dialog).toBeHidden();
  await expect(page.getByRole("main")).toContainText(name);
}

/** Answers the "Confirm with your password" dialog. */
export async function confirmPassword(page: Page, password: string): Promise<void> {
  const ask = page.getByRole("dialog", { name: "Confirm with your password" });
  await expect(ask).toBeVisible();
  await ask.getByLabel("Password").fill(password);
  await ask.getByRole("button", { name: "Confirm" }).click();
  await expect(ask).toBeHidden();
}

/** On the PIN page: taps the PIN on the keypad where it shows (touch screens), else types it. */
export async function enterPin(page: Page, pin: string): Promise<void> {
  await expect(page.getByRole("group", { name: "PIN, 0 of 4 entered" })).toBeVisible();
  const keypad = page.getByRole("group", { name: "PIN keypad" });
  if (await keypad.isVisible()) {
    for (const d of pin) await keypad.getByRole("button", { name: d, exact: true }).click();
  } else {
    await page.keyboard.type(pin);
  }
}
