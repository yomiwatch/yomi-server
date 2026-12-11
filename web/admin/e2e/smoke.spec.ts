// The whole admin UI against the real server (with the web version, where
// signing in and out happens): first start, signing out and in again through
// the web app's sign-in page, a profile with an age limit, pairing a TV with
// a local code, inviting someone (accepted in the web version, where the new
// user first meets the No access page), granting them Server admin on the
// Users page and signing in as them, and the skip link. Any console error,
// page error or CSP violation fails it.
import { expect, test, type Page } from "@playwright/test";
import { watchPage } from "./console";
import { skipReason, startServer, type RunningServer } from "./server";

const reason = skipReason();
test.skip(reason !== undefined, reason ?? "");
test.describe.configure({ mode: "serial" });

let server: RunningServer;

test.beforeAll(async () => {
  test.setTimeout(180_000);
  server = await startServer({ webApp: true });
});

test.afterAll(async () => {
  await server?.stop();
});

/** Opens the admin screen signed out: the web app's sign-in page, returning to /admin/. */
async function signIn(page: Page, username: string, password: string) {
  await page.goto(server.adminURL);
  await expect(page).toHaveURL(/\/web\/login\?next=%2Fadmin%2F$/);
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await page.getByLabel("Username").fill(username);
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(/\/admin\/$/);
}

/** Signs out in the navigation: the web app's sign-in page follows. */
async function signOut(page: Page) {
  await page.getByRole("navigation", { name: "Administration" }).getByRole("button", { name: "Sign out" }).click();
  await expect(page).toHaveURL(/\/web\/login$/);
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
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

test("first start, profiles, pairing and a second server admin", async ({ page, browser }) => {
  const password = "first-admin-password";
  const problems = await watchPage(page);

  // First start: account.
  await page.goto(server.adminURL);
  await expect(page).toHaveURL(/\/admin\/setup$/);
  await expect(page.getByRole("heading", { name: "Welcome to Yomi" })).toBeVisible();
  await page.getByLabel("Username").fill("jesse");
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByLabel("Repeat password").fill(password);
  await page.getByRole("button", { name: "Create account and continue" }).click();

  // First start: languages (prefilled from the browser), then the address
  // step, the last one. The test server runs with YOMI_CUSTOM_URL, so the
  // address is fixed (read-only, the other choices disabled); Done finishes
  // the first start.
  await expect(page).toHaveURL(/\/admin\/setup\/languages$/);
  await page.getByRole("button", { name: "Next: network" }).click();
  await expect(page).toHaveURL(/\/admin\/setup\/address$/);
  await expect(page.getByRole("radio", { name: /Own address/ })).toBeChecked();
  await expect(page.getByRole("radio", { name: /Set up later/ })).toBeDisabled();
  await page.getByRole("button", { name: "Done, go to the overview" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();

  // A library, on Libraries, chosen in the folder picker (a click opens a
  // folder, "Use this folder" chooses it).
  await goTo(page, "Libraries");
  await page.getByRole("main").getByRole("button", { name: "Add library" }).click();
  const libraryDialog = page.getByRole("dialog", { name: "Add library" });
  await libraryDialog.getByRole("button", { name: "Browse" }).click();
  const folders = libraryDialog.getByRole("group", { name: /^Folders in / });
  await folders.getByRole("button", { name: /^Movies/ }).click();
  await expect(libraryDialog.getByRole("navigation", { name: "Location" })).toContainText("Movies");
  await libraryDialog.getByRole("button", { name: "Use this folder" }).click();
  await expect(libraryDialog.getByLabel("Folder", { exact: true })).toHaveValue(`${server.mediaDir}/Movies`);
  await expect(libraryDialog.getByText(`Chosen: ${server.mediaDir}/Movies`)).toBeVisible();
  await libraryDialog.getByRole("button", { name: "Add and scan" }).click();
  await expect(libraryDialog).toBeHidden();
  await goTo(page, "Overview");
  await expect(page.getByRole("region", { name: "Movies", exact: true })).toContainText("1", { timeout: 30_000 });

  // Sign out and in again, through the web app's sign-in page.
  await signOut(page);
  await signIn(page, "jesse", password);
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();

  // Profiles: one with an age limit (the lowest the rating country offers;
  // its labels depend on the country).
  await goTo(page, "Profiles");
  await page.getByRole("main").getByRole("button", { name: "Add", exact: true }).click();
  await page.getByRole("menuitem", { name: "Profile" }).click();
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

  // Users: invite someone into a new household.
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

  // The invited person accepts in the web version, in a browser of their own
  // (the link points at the custom URL; the same page on this server). Without
  // the server admin right the admin screen says so.
  const bakkerPassword = "bakkers-own-password";
  const other = await browser.newContext({ locale: "en-US" });
  const otherPage = await other.newPage();
  const otherProblems = await watchPage(otherPage);
  await otherPage.goto(new URL(`/web/invite/${token}`, server.adminURL).toString());
  await expect(otherPage.getByRole("heading", { level: 1, name: /invited you to watch along/ })).toBeVisible();
  await otherPage.getByLabel("Choose a username").fill("bakker");
  await otherPage.getByLabel("Choose a password").fill(bakkerPassword);
  await otherPage.getByRole("button", { name: "Create account" }).click();
  await expect(otherPage.getByRole("heading", { level: 1, name: "Who's watching?" })).toBeVisible();
  await otherPage.goto(server.adminURL);
  await expect(otherPage.getByRole("heading", { name: "No access" })).toBeVisible();
  await expect(otherPage.getByRole("main")).toContainText("You're signed in as bakker, who has no server admin right.");
  await expect(otherPage.getByRole("link", { name: "To the web app" })).toHaveAttribute("href", "/web/");
  await otherPage.getByRole("button", { name: "Sign out" }).click();
  await expect(otherPage).toHaveURL(/\/web\/login$/);
  expect(otherProblems(), "console errors, page errors or CSP violations in the invited browser").toEqual([]);
  await other.close();

  await goTo(page, "Profiles");
  await goTo(page, "Users");
  // The list from the last visit shows first, then the refresh replaces it.
  await expect(page.getByRole("listitem").filter({ hasText: "Invitation open" })).toHaveCount(0);
  const bakker = page.getByRole("region", { name: "Bakker" });
  await expect(bakker).toContainText("bakker");
  await expect(bakker).toContainText("Whole household");

  // Server admin: your own switch is fixed; bakker gets it.
  await expect(page.getByRole("switch", { name: "jesse is a server admin" })).toBeDisabled();
  await expect(page.getByRole("switch", { name: "jesse is a server admin" })).toHaveAttribute("aria-checked", "true");
  const grant = bakker.getByRole("switch", { name: "bakker is a server admin" });
  await expect(grant).toHaveAttribute("aria-checked", "false");
  await grant.click();
  await expect(bakker.getByRole("switch", { name: "bakker is a server admin" })).toHaveAttribute("aria-checked", "true");

  // The new server admin signs in through the web app and reaches the admin screen.
  await signOut(page);
  await signIn(page, "bakker", bakkerPassword);
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Administration" })).toContainText("bakker");
  await expect(page.getByRole("navigation", { name: "Administration" }).getByRole("link", { name: "bakker" })).toHaveAttribute(
    "href",
    "/web/account",
  );
  await expect(page.getByRole("region", { name: "Movies", exact: true })).toContainText("1");

  // The skip link moves focus to the content (the router alone would only scroll).
  const before = page.url();
  await page.getByRole("link", { name: "Skip to content" }).focus();
  await page.keyboard.press("Enter");
  await expect(page.locator("#main")).toBeFocused();
  expect(page.url()).toBe(before);

  expect(problems(), "console errors, page errors or CSP violations").toEqual([]);
});
