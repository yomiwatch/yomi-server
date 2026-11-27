// The whole admin UI against the real server: first start, signing in and
// out, a profile with an age limit, pairing a TV with a local code, and a
// second administrator who must change the temporary password, and the skip
// link. Any console error, page error or CSP violation fails it.
import { expect, test, type Page } from "@playwright/test";
import { watchPage } from "./console";
import { originOf, skipReason, startServer, type RunningServer } from "./server";

const reason = skipReason();
test.skip(reason !== undefined, reason ?? "");
test.describe.configure({ mode: "serial" });

let server: RunningServer;

test.beforeAll(async () => {
  test.setTimeout(180_000);
  server = await startServer();
});

test.afterAll(async () => {
  await server?.stop();
});

async function signIn(page: Page, username: string, password: string) {
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await page.getByLabel("Username").fill(username);
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
}

async function signOut(page: Page) {
  await page.getByRole("navigation", { name: "Administration" }).getByRole("button", { name: "Sign out" }).click();
  await expect(page).toHaveURL(/\/admin\/signin$/);
}

async function goTo(page: Page, section: string) {
  await page.getByRole("navigation", { name: "Administration" }).getByRole("link", { name: section }).click();
  await expect(page.getByRole("heading", { level: 1, name: section })).toBeVisible();
}

async function tvPost<T>(path: string, body: unknown): Promise<T> {
  const res = await fetch(`${server.tvAPI}${path}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  expect(res.status, `POST ${path}`).toBe(200);
  return (await res.json()) as T;
}

test("first start, profiles, pairing and a second administrator", async ({ page }) => {
  const password = "first-admin-password";
  const problems = await watchPage(page);

  // First start: account.
  await page.goto(server.adminURL);
  await expect(page).toHaveURL(/\/admin\/setup$/);
  await expect(page.getByRole("heading", { name: "Welcome to Yomi" })).toBeVisible();
  await page.getByLabel("Server name").fill("Home");
  await page.getByLabel("Username").fill("jesse");
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByLabel("Repeat password").fill(password);
  await page.getByRole("button", { name: "Create account and continue" }).click();

  // First start: a library, chosen in the folder picker (a click opens a
  // folder, "Use this folder" chooses it).
  await expect(page).toHaveURL(/\/admin\/setup\/library$/);
  await page.getByRole("button", { name: "Browse" }).click();
  const folders = page.getByRole("group", { name: /^Folders in / });
  await folders.getByRole("button", { name: /^Movies/ }).click();
  await expect(page.getByRole("navigation", { name: "Location" })).toContainText("Movies");
  await page.getByRole("button", { name: "Use this folder" }).click();
  await expect(page.getByLabel("Folder", { exact: true })).toHaveValue(`${server.mediaDir}/Movies`);
  await expect(page.getByText(`Chosen: ${server.mediaDir}/Movies`)).toBeVisible();
  await page.getByRole("button", { name: "Add and scan" }).click();
  const added = page.getByRole("region", { name: "Added" });
  await expect(added).toContainText(`${server.mediaDir}/Movies`);
  await expect(added).toContainText("1 title", { timeout: 30_000 });

  // "Later" on the library step leads to the address step. The test server
  // runs with YOMI_CUSTOM_URL, so the address is fixed (read-only, the other
  // choices disabled) and the step goes on to the TV step, which is skipped.
  await page.getByRole("link", { name: "Do this later" }).click();
  await expect(page).toHaveURL(/\/admin\/setup\/address$/);
  await expect(page.getByRole("radio", { name: /Own address/ })).toBeChecked();
  await expect(page.getByRole("radio", { name: /Set up later/ })).toBeDisabled();
  await page.getByRole("button", { name: "Next: pair a TV" }).click();
  await expect(page).toHaveURL(/\/admin\/setup\/tv$/);
  await page.getByText("Do this later", { exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
  await expect(page.getByRole("region", { name: "Library", exact: true })).toContainText("1 movie", { timeout: 30_000 });

  // Sign out and in again.
  await signOut(page);
  await signIn(page, "jesse", password);
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();

  // Profiles: one with an age limit (the lowest the rating country offers;
  // its labels depend on the country).
  await goTo(page, "Profiles");
  await page.getByRole("main").getByRole("button", { name: "Add profile" }).click();
  const profileDialog = page.getByRole("dialog", { name: "Add profile" });
  await profileDialog.getByLabel("Name").fill("Kids");
  await profileDialog.getByLabel("Age limit").selectOption({ index: 1 });
  await profileDialog.getByRole("button", { name: "Add profile" }).click();
  await expect(profileDialog).toBeHidden();
  const kids = page.getByRole("listitem").filter({ hasText: "Kids" });
  await expect(kids).toContainText("up to ");

  // Devices: a TV asks for a local code, the admin claims it, the TV
  // exchanges it for a token and shows up as paired.
  const { code } = await tvPost<{ code: string }>("/devices/request", { deviceName: "Living room" });
  await goTo(page, "Devices");
  await page.getByLabel("Character 1 of 6").fill(code);
  await page.getByRole("button", { name: "Pair", exact: true }).click();
  await expect(page.getByText("Code accepted. Waiting for the TV to connect…")).toBeVisible();
  const { deviceToken } = await tvPost<{ deviceToken: string }>("/devices/exchange", { code, deviceName: "Living room" });
  expect(deviceToken).toBeTruthy();
  await expect(page.getByText("Paired: Living room")).toBeVisible();
  await expect(page.getByRole("list", { name: "Paired devices" })).toContainText("Living room");

  // Users: invite someone into a new household, accept the invitation through
  // the API (as the web app would) and see the user listed.
  await goTo(page, "Users");
  await page.getByRole("main").getByRole("button", { name: "Invite someone" }).click();
  const inviteDialog = page.getByRole("dialog", { name: "Invite someone" });
  await inviteDialog.getByLabel("Who is it for?").fill("Family Bakker");
  await inviteDialog.getByRole("radio", { name: "New household" }).check();
  await inviteDialog.getByLabel("Name", { exact: true }).fill("Bakker");
  await inviteDialog.getByRole("button", { name: "Make link" }).click();
  const shareDialog = page.getByRole("dialog", { name: "Share invitation" });
  const inviteURL = await shareDialog.getByRole("textbox", { name: "Link" }).inputValue();
  const token = /\/invite\/([^/?#]+)$/.exec(inviteURL)?.[1];
  expect(token, "the invitation link ends with its token").toBeTruthy();
  await shareDialog.getByRole("button", { name: "Show QR code" }).click();
  await expect(shareDialog.getByRole("img", { name: "QR code of the link" })).toBeVisible();
  await shareDialog.getByRole("button", { name: "Done" }).click();
  await expect(shareDialog).toBeHidden();
  const open = page.getByRole("listitem").filter({ hasText: "Family Bakker" });
  await expect(open).toContainText("Invitation open · 7 days left");
  const accepted = await fetch(`${server.tvAPI}/web/invitations/${token}/accept`, {
    method: "POST",
    headers: { "Content-Type": "application/json", Origin: originOf(server.tvAPI) },
    body: JSON.stringify({ username: "bakker", password: "bakkers-own-password" }),
  });
  expect(accepted.status, "accepting the invitation").toBe(201);
  await goTo(page, "Profiles");
  await goTo(page, "Users");
  // The list from the last visit shows first, then the refresh replaces it.
  await expect(page.getByRole("listitem").filter({ hasText: "Invitation open" })).toHaveCount(0);
  const bakker = page.getByRole("region", { name: "Bakker" });
  await expect(bakker).toContainText("bakker");
  await expect(bakker).toContainText("Whole household");

  // Administrators: add one and read the temporary password.
  await goTo(page, "Administrators");
  await page.getByRole("main").getByRole("button", { name: "Add administrator" }).click();
  const addDialog = page.getByRole("dialog", { name: "Add administrator" });
  await addDialog.getByLabel("Username").fill("anna");
  await addDialog.getByRole("button", { name: "Add", exact: true }).click();
  const tempDialog = page.getByRole("dialog", { name: "Temporary password" });
  const tempPassword = await tempDialog.getByRole("textbox", { name: "Temporary password" }).inputValue();
  expect(tempPassword.length).toBeGreaterThanOrEqual(8);
  await tempDialog.getByRole("button", { name: "Done" }).click();
  await expect(tempDialog).toBeHidden();
  await expect(page.getByRole("main")).toContainText("anna");

  // The new administrator signs in and must choose a password first.
  await signOut(page);
  await signIn(page, "anna", tempPassword);
  await expect(page).toHaveURL(/\/admin\/password$/);
  await expect(page.getByRole("heading", { name: "Choose a new password" })).toBeVisible();
  await page.getByLabel("Temporary password").fill(tempPassword);
  await page.getByLabel("New password", { exact: true }).fill("annas-own-password");
  await page.getByLabel("Repeat new password").fill("annas-own-password");
  await page.getByRole("button", { name: "Change password" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Administration" })).toContainText("anna");
  await expect(page.getByRole("region", { name: "Library", exact: true })).toContainText("1 movie");

  // The skip link moves focus to the content (the router alone would only scroll).
  const before = page.url();
  await page.getByRole("link", { name: "Skip to content" }).focus();
  await page.keyboard.press("Enter");
  await expect(page.locator("#main")).toBeFocused();
  expect(page.url()).toBe(before);

  expect(problems(), "console errors, page errors or CSP violations").toEqual([]);
});
