// The web version against the real server, served with its production CSP:
// an invitation into a new household (made by the administrator) is accepted
// at /invite/<token>, the new user creates the household's profiles,
// chooses one with a PIN, opens the test movie and plays it. A reload keeps
// the profile, a new browser (same cookie, empty sessionStorage) asks for the
// PIN again, a wrong current password is refused without signing out, and
// signing out leads to /login. Any console error, page error or CSP
// violation fails it.
//
// Self-pairing (part 4): a profile-only user pairs a TV from its QR link
// (/pair?code=…) without a password; the TV is locked to their profile,
// and unpairing it ends the TV's device token.
import { expect, test, type Page } from "@playwright/test";
import { watchPage } from "../../admin/e2e/console";
import { originOf, skipReason } from "../../admin/e2e/server";
import { acceptInvitation, addProfile, enterPin, startWebServer, type WebServer } from "./setup";

const json = { "Content-Type": "application/json" };

const reason = skipReason();
test.skip(reason !== undefined, reason ?? "");
test.describe.configure({ mode: "serial" });

let web: WebServer;

/** Records in the page the furthest position any video reaches (media events do not bubble, but are captured). */
async function recordPlayback(page: Page): Promise<void> {
  await page.addInitScript(() => {
    const w = window as unknown as { playedUpTo: number };
    w.playedUpTo = 0;
    document.addEventListener(
      "timeupdate",
      (e) => {
        if (e.target instanceof HTMLVideoElement) w.playedUpTo = Math.max(w.playedUpTo, e.target.currentTime);
      },
      true,
    );
  });
}

const playedUpTo = (page: Page) => page.evaluate(() => (window as unknown as { playedUpTo: number }).playedUpTo);

test.beforeAll(async () => {
  test.setTimeout(180_000);
  web = await startWebServer();
});

test.afterAll(async () => {
  await web?.server.stop();
});

test("invitation, profiles with a PIN, playing, and signing out", async ({ browser }) => {
  const password = "bakkers-own-password";
  const context = await browser.newContext();
  const page = await context.newPage();
  const problems = await watchPage(page);
  await recordPlayback(page);

  // The administrator invites someone into a new household; they accept in the browser.
  const token = await web.invite("Bakker");
  const res = await page.goto(web.url(`invite/${token}`));
  // The production CSP comes from the Go server (not a dev server), so the checks below cover it.
  expect(res?.headers()["content-security-policy"], "the CSP of the web version").toContain("script-src 'self'");
  await expect(page.getByText("Whole household")).toBeVisible();
  await acceptInvitation(page, "bakker", password);
  await expect(page).toHaveURL(/\/profiles$/);

  // The household has no profiles yet: its manager adds two, one with a PIN
  // (the first change asks for the manager's own password).
  await page.getByRole("link", { name: "Manage profiles" }).click();
  await expect(page).toHaveURL(/\/account\/household$/);
  await expect(page.getByRole("heading", { level: 1, name: "Bakker" })).toBeVisible();
  await addProfile(page, "Tom", "1234", password);
  await addProfile(page, "Kids");

  // Back to the profile choice: Tom asks for his PIN.
  await page.getByRole("link", { name: "Yomi, to the home page" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Who's watching?" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Kids", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Tom, with PIN" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "PIN for Tom" })).toBeVisible();
  await enterPin(page, "1234");

  // Home ("Start" in Dutch), then the movie's page and the player.
  await expect(page).toHaveURL(/\/web\/?$/);
  await expect(page.getByRole("link", { name: "Home", exact: true }).first()).toBeVisible();
  await page.getByRole("link", { name: /^Tiny/ }).first().click();
  await expect(page).toHaveURL(/\/title\/\d+$/);
  await expect(page.getByRole("heading", { level: 1, name: /Tiny/ })).toBeVisible();
  await page.getByRole("link", { name: "Play", exact: true }).click();
  await expect(page).toHaveURL(/\/watch\/\d+/);
  // The test movie lasts one second and the player leaves when it ends, so
  // the furthest position reached is recorded (see playedUpTo).
  await expect(page.locator("video")).toHaveCount(1);
  const play = page.getByRole("button", { name: "Play", exact: true });
  // Autoplay may be held back: then the play button starts it.
  if ((await playedUpTo(page)) === 0 && (await play.isVisible())) await play.click();
  await expect.poll(() => playedUpTo(page), { message: "the video plays", timeout: 20_000 }).toBeGreaterThan(0);

  // A reload keeps the profile chosen in this tab.
  await page.goto(web.url(""));
  // Loaded before the reload: a reload aborts the requests still running.
  await expect(page.getByRole("link", { name: /^Tiny/ }).first()).toBeVisible();
  await page.waitForLoadState("networkidle");
  await page.reload();
  await expect(page).toHaveURL(/\/web\/?$/);
  await expect(page.getByRole("link", { name: /^Tiny/ }).first()).toBeVisible();
  await expect(page.getByRole("button", { name: "Profile Tom, open menu" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "PIN for Tom" })).toHaveCount(0);

  // Another browser with the same cookie but an empty sessionStorage chooses again, with the PIN.
  const other = await browser.newContext({ storageState: await context.storageState() });
  const otherPage = await other.newPage();
  const otherProblems = await watchPage(otherPage);
  await otherPage.goto(web.url(""));
  await expect(otherPage).toHaveURL(/\/profiles$/);
  await otherPage.getByRole("button", { name: "Tom, with PIN" }).click();
  await expect(otherPage.getByRole("heading", { level: 1, name: "PIN for Tom" })).toBeVisible();
  await enterPin(otherPage, "9999");
  await expect(otherPage.getByRole("alert")).toContainText("Wrong PIN");
  await enterPin(otherPage, "1234");
  await expect(otherPage).toHaveURL(/\/web\/?$/);
  expect(otherProblems(), "console errors, page errors or CSP violations in the second browser").toEqual([]);
  await other.close();

  // A wrong current password is refused and keeps you signed in.
  await page.getByRole("button", { name: "Profile Tom, open menu" }).click();
  await page.getByRole("link", { name: "Password", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Password" })).toBeVisible();
  await page.getByLabel("Current password").fill("not-my-password");
  await page.getByLabel("New password", { exact: true }).fill("a-new-long-password");
  await page.getByLabel("Repeat new password").fill("a-new-long-password");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Your current password is wrong.")).toBeVisible();
  await expect(page).toHaveURL(/\/account\/password$/);
  await page.waitForLoadState("networkidle");
  await page.reload();
  await expect(page.getByRole("heading", { level: 1, name: "Password" })).toBeVisible();

  // Sign out.
  await page.getByRole("navigation", { name: "Account" }).getByRole("button", { name: "Sign out" }).click();
  await expect(page).toHaveURL(/\/login$/);
  await expect(page.getByRole("heading", { level: 1, name: "Sign in" })).toBeVisible();

  expect(problems(), "console errors, page errors or CSP violations").toEqual([]);
  await context.close();
});

test("a profile-only user pairs a TV from its QR link, locked to their profile, and unpairs it", async ({ browser }) => {
  // The administrator makes household "Family Jansen" with profiles Tom (PIN 1234)
  // and Sanne, and invites a user for Tom only.
  const household = (await (await web.admin("POST", "/households", { name: "Family Jansen", libraryIds: [web.libraryId] })).json()) as {
    id: number;
  };
  const tom = (await (await web.admin("POST", "/profiles", { name: "Tom", householdId: household.id, pin: "1234" })).json()) as { id: number };
  await web.admin("POST", "/profiles", { name: "Sanne", householdId: household.id });
  const inv = (await (
    await web.admin("POST", "/invitations", {
      label: "Tom",
      householdId: household.id,
      profileId: tom.id,
      canManage: false,
      libraryIds: [],
    })
  ).json()) as { url: string };
  const token = /\/invite\/([^/?#]+)$/.exec(inv.url)?.[1];
  expect(token, `the invitation link ends with its token: ${inv.url}`).toBeTruthy();
  const password = "toms-own-password";
  const accepted = await fetch(`${web.server.tvAPI}/web/invitations/${token}/accept`, {
    method: "POST",
    headers: { ...json, Origin: originOf(web.server.tvAPI) },
    body: JSON.stringify({ username: "tom", password }),
  });
  expect(accepted.ok, `accepting the invitation: ${accepted.status}`).toBe(true);

  // The test server is not registered at Connect: no remember pass after signing in.
  const info = (await (await fetch(`${web.server.tvAPI}/web/server`)).json()) as { rememberUrl: string };
  expect(info.rememberUrl, "rememberUrl without Connect").toBe("");

  // The TV (a plain fetch client) asks for a local code.
  const requested = await fetch(`${web.server.tvAPI}/devices/request`, {
    method: "POST",
    headers: json,
    body: JSON.stringify({ deviceName: "Living room" }),
  });
  expect(requested.status, "POST /devices/request").toBe(200);
  const { code } = (await requested.json()) as { code: string };
  expect(code).toMatch(/^[A-Z0-9]{6}$/);

  // Tom opens the QR link signed out, signs in and lands on the pairing card with the code filled in.
  const context = await browser.newContext();
  const page = await context.newPage();
  const problems = await watchPage(page);
  const origin = new URL(web.server.webURL).origin;
  const elsewhere: string[] = [];
  page.on("framenavigated", (f) => {
    if (f === page.mainFrame() && new URL(f.url()).origin !== origin) elsewhere.push(f.url());
  });
  await page.goto(web.url(`pair?code=${code}`));
  await expect(page).toHaveURL(/\/login$/);
  await page.getByLabel("Username").fill("tom");
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(/\/account\/devices$/);
  await expect(page.getByRole("heading", { level: 2, name: "Pair a TV" })).toBeVisible();
  await expect(page.getByText("Code taken from the QR code")).toBeVisible();
  const boxes = page.getByRole("group", { name: "Pairing code" }).getByRole("textbox");
  await expect(boxes).toHaveCount(6);
  for (let i = 0; i < 6; i++) await expect(boxes.nth(i)).toHaveValue(code[i]);
  await expect(page.getByText("This TV will be locked to your profile Tom. It asks for your PIN when it starts.")).toBeVisible();

  // Pair: no password is asked.
  await page.getByRole("button", { name: "Pair", exact: true }).click();
  await expect(page.getByRole("status")).toHaveText("The TV is paired. It will start Yomi in a moment.");
  await expect(page.getByRole("dialog")).toHaveCount(0);

  // The TV exchanges its code and sees only Tom, locked.
  const exchanged = await fetch(`${web.server.tvAPI}/devices/exchange`, {
    method: "POST",
    headers: json,
    body: JSON.stringify({ code, deviceName: "Living room" }),
  });
  expect(exchanged.status, "POST /devices/exchange").toBe(200);
  const { deviceToken } = (await exchanged.json()) as { deviceToken: string };
  const serverInfo = () => fetch(`${web.server.tvAPI}/server`, { headers: { Authorization: `Bearer ${deviceToken}` } });
  const tv = await serverInfo();
  expect(tv.status, "GET /server with the device token").toBe(200);
  const seen = (await tv.json()) as { profiles: { id: number; name: string }[]; lockedProfileId: number | null };
  expect(seen.profiles.map((p) => p.name)).toEqual(["Tom"]);
  expect(seen.lockedProfileId).toBe(tom.id);

  // The list shows the TV, locked to Tom, with Unpair and no lock select (Tom manages nothing).
  const unpair = page.getByRole("button", { name: "Unpair Living room" });
  await expect(unpair).toBeVisible();
  const row = page.getByRole("listitem").filter({ has: unpair });
  await expect(row).toContainText("TV · locked to profile Tom");
  await expect(page.getByRole("combobox")).toHaveCount(0);

  // Unpairing removes it; the TV's token stops working.
  await unpair.click();
  const confirm = page.getByRole("dialog", { name: "Unpair this device?" });
  await expect(confirm).toContainText("Unpair Living room? The TV then shows a code again.");
  await confirm.getByRole("button", { name: "Unpair" }).click();
  await expect(confirm).toBeHidden();
  await expect(unpair).toHaveCount(0);
  expect((await serverInfo()).status, "GET /server after unpairing").toBe(401);

  expect(page.url().startsWith(origin), `still on the server: ${page.url()}`).toBe(true);
  expect(elsewhere, "navigations away from the server (remember pass)").toEqual([]);
  expect(problems(), "console errors, page errors or CSP violations").toEqual([]);
  await context.close();
});
