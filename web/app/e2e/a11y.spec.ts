// Accessibility check of the web version with axe against the real server, at
// desktop (1280 px) and phone (390 px) width: the invitation, the profile
// choice (empty and with profiles), the household with its "Add profile"
// dialog, the PIN, Home, Movies, a title, search, the password page and
// signing in. Serious and critical violations fail, and so do horizontal
// scrolling at phone width and any console error, page error or CSP
// violation. Findings are soft assertions, so one run lists every problem.
import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import { watchPage } from "../../admin/e2e/console";
import { skipReason } from "../../admin/e2e/server";
import { acceptInvitation, addProfile, enterPin, startWebServer, type WebServer } from "./setup";

const reason = skipReason();
test.skip(reason !== undefined, reason ?? "");
// Not serial: when one width fails, the other still runs (each with its own household).

let web: WebServer;

test.beforeAll(async () => {
  test.setTimeout(180_000);
  web = await startWebServer();
});

test.afterAll(async () => {
  await web?.server.stop();
});

/** Waits until no request and no CSS animation or transition is running. */
async function settle(page: Page) {
  await page.waitForLoadState("networkidle");
  await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running"));
}

/** Runs axe on the page as it is now and checks for horizontal scrolling. */
async function check(page: Page, width: number, what: string) {
  await settle(page);
  const results = await new AxeBuilder({ page }).analyze();
  const bad = results.violations
    .filter((v) => v.impact === "serious" || v.impact === "critical")
    .map((v) => ({
      rule: v.id,
      impact: v.impact,
      help: v.help,
      nodes: v.nodes.map((n) => `${n.target.join(" ")} — ${n.failureSummary?.replace(/\s+/g, " ")}`),
    }));
  expect.soft(bad, `axe: ${what} at ${width} px`).toEqual([]);
  if (width <= 390) {
    const scrollWidth = await page.evaluate(() => document.documentElement.scrollWidth);
    expect.soft(scrollWidth, `horizontal scroll: ${what} at ${width} px`).toBeLessThanOrEqual(width);
  }
}

for (const width of [1280, 390]) {
  test(`no serious accessibility problems at ${width} px`, async ({ browser }) => {
    const context = await browser.newContext({ viewport: { width, height: 800 }, locale: "en-US", reducedMotion: "reduce" });
    const page = await context.newPage();
    const problems = await watchPage(page);

    const token = await web.invite(`W${width}`);
    await page.goto(web.url(`invite/${token}`));
    await expect(page.getByRole("heading", { level: 1, name: /invited you to watch along/ })).toBeVisible();
    await check(page, width, "Invitation");
    const password = "a-long-enough-password";
    await acceptInvitation(page, `user${width}`, password);
    // A phone may offer the home screen once after a fresh sign-in.
    const sheet = page.getByRole("dialog", { name: "Put Yomi on your home screen" });
    if (await sheet.isVisible()) {
      await check(page, width, "Profiles with the install sheet");
      await sheet.getByRole("button", { name: /Not now|Got it/ }).first().click();
      await expect(sheet).toBeHidden();
    }
    await check(page, width, "Profiles without profiles");

    await page.getByRole("link", { name: "Manage profiles" }).click();
    await expect(page.getByRole("heading", { level: 1, name: `W${width}` })).toBeVisible();
    await check(page, width, "Household");
    await page.getByRole("main").getByRole("button", { name: "Add profile" }).first().click();
    await expect(page.getByRole("dialog", { name: "Add profile" })).toBeVisible();
    await check(page, width, "Household with the Add profile dialog");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toBeHidden();
    await addProfile(page, "Tom", "1234", password);
    await addProfile(page, "Kids");

    await page.goto(web.url("profiles"));
    await expect(page.getByRole("heading", { level: 1, name: "Who's watching?" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Tom, with PIN" })).toBeVisible();
    await check(page, width, "Profiles");
    await page.getByRole("button", { name: "Tom, with PIN" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "PIN for Tom" })).toBeVisible();
    await check(page, width, "PIN");
    await enterPin(page, "1234");

    await expect(page).toHaveURL(/\/web\/?$/);
    await expect(page.getByRole("link", { name: /^Tiny/ }).first()).toBeVisible();
    await check(page, width, "Home");

    await page.goto(web.url("movies"));
    await expect(page.getByRole("link", { name: /^Tiny/ }).first()).toBeVisible();
    await check(page, width, "Movies");

    await page.getByRole("link", { name: /^Tiny/ }).first().click();
    await expect(page.getByRole("heading", { level: 1, name: "Tiny" })).toBeVisible();
    await check(page, width, "Title");

    await page.goto(web.url("search?q=Tiny"));
    await expect(page.getByText("1 result")).toBeVisible();
    await check(page, width, "Search");

    await page.goto(web.url("account/password"));
    await expect(page.getByRole("heading", { level: 1, name: "Password" })).toBeVisible();
    await check(page, width, "Password");

    await page.goto(web.url("account"));
    await page.getByRole("button", { name: "Sign out" }).first().click();
    await expect(page.getByRole("heading", { level: 1, name: "Sign in" })).toBeVisible();
    await check(page, width, "SignIn");

    expect.soft(problems(), `console errors, page errors or CSP violations at ${width} px`).toEqual([]);
    await context.close();
  });
}
