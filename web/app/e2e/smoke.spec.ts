// The web version against the real server, served with its production CSP:
// an invitation into a new household (made by the administrator) is accepted
// at /uitnodiging/<token>, the new user creates the household's profiles,
// chooses one with a PIN, opens the test movie and plays it. A reload keeps
// the profile, a new browser (same cookie, empty sessionStorage) asks for the
// PIN again, a wrong current password is refused without signing out, and
// signing out leads to /inloggen. Any console error, page error or CSP
// violation fails it.
import { expect, test, type Page } from "@playwright/test";
import { watchPage } from "../../admin/e2e/console";
import { skipReason } from "../../admin/e2e/server";
import { acceptInvitation, addProfile, enterPin, startWebServer, type WebServer } from "./setup";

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
  const res = await page.goto(web.url(`uitnodiging/${token}`));
  // The production CSP comes from the Go server (not a dev server), so the checks below cover it.
  expect(res?.headers()["content-security-policy"], "the CSP of the web version").toContain("script-src 'self'");
  await expect(page.getByText("Whole household")).toBeVisible();
  await acceptInvitation(page, "bakker", password);
  await expect(page).toHaveURL(/\/profielen$/);

  // The household has no profiles yet: its manager adds two, one with a PIN
  // (the first change asks for the manager's own password).
  await page.getByRole("link", { name: "Manage profiles" }).click();
  await expect(page).toHaveURL(/\/account\/huishouden$/);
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
  await expect(page).toHaveURL(web.url(""));
  await expect(page.getByRole("link", { name: "Home", exact: true }).first()).toBeVisible();
  await page.getByRole("link", { name: /^Tiny/ }).first().click();
  await expect(page).toHaveURL(/\/titel\/\d+$/);
  await expect(page.getByRole("heading", { level: 1, name: /Tiny/ })).toBeVisible();
  await page.getByRole("link", { name: "Play", exact: true }).click();
  await expect(page).toHaveURL(/\/kijken\/\d+/);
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
  await expect(page).toHaveURL(web.url(""));
  await expect(page.getByRole("link", { name: /^Tiny/ }).first()).toBeVisible();
  await expect(page.getByRole("button", { name: "Profile Tom, open menu" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "PIN for Tom" })).toHaveCount(0);

  // Another browser with the same cookie but an empty sessionStorage chooses again, with the PIN.
  const other = await browser.newContext({ storageState: await context.storageState() });
  const otherPage = await other.newPage();
  const otherProblems = await watchPage(otherPage);
  await otherPage.goto(web.url(""));
  await expect(otherPage).toHaveURL(/\/profielen$/);
  await otherPage.getByRole("button", { name: "Tom, with PIN" }).click();
  await expect(otherPage.getByRole("heading", { level: 1, name: "PIN for Tom" })).toBeVisible();
  await enterPin(otherPage, "9999");
  await expect(otherPage.getByRole("alert")).toContainText("Wrong PIN");
  await enterPin(otherPage, "1234");
  await expect(otherPage).toHaveURL(web.url(""));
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
  await expect(page).toHaveURL(/\/account\/wachtwoord$/);
  await page.waitForLoadState("networkidle");
  await page.reload();
  await expect(page.getByRole("heading", { level: 1, name: "Password" })).toBeVisible();

  // Sign out.
  await page.getByRole("navigation", { name: "Account" }).getByRole("button", { name: "Sign out" }).click();
  await expect(page).toHaveURL(/\/inloggen$/);
  await expect(page.getByRole("heading", { level: 1, name: "Sign in" })).toBeVisible();

  expect(problems(), "console errors, page errors or CSP violations").toEqual([]);
  await context.close();
});
