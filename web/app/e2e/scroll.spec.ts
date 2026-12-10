// Back returns to where the page was: the scroll position of the Movies page
// and how far a home row was scrolled sideways, after opening a title and
// going back with the app's Back button and with the browser's.
import { copyFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { skipReason } from "../../admin/e2e/server";
import { acceptInvitation, addProfile, startWebServer, type WebServer } from "./setup";

const reason = skipReason();
test.skip(reason !== undefined, reason ?? "");

const MOVIES = 40;
let web: WebServer;

test.beforeAll(async () => {
  test.setTimeout(180_000);
  web = await startWebServer();
  const movies = join(web.server.mediaDir, "Movies");
  for (let i = 1; i < MOVIES; i++) copyFileSync(join(movies, "Tiny (2020).mkv"), join(movies, `Film ${i} (2001).mkv`));
  await web.admin("POST", `/libraries/${web.libraryId}/scan`);
  await expect
    .poll(
      async () => {
        const libs = (await (await web.admin("GET", "/libraries")).json()) as { id: number; itemCount: number; scanning: boolean }[];
        const l = libs.find((x) => x.id === web.libraryId);
        return l !== undefined && !l.scanning && l.itemCount === MOVIES;
      },
      { message: "all test movies are scanned", timeout: 60_000 },
    )
    .toBe(true);
});

test.afterAll(async () => {
  await web?.server.stop();
});

async function signIn(page: Page): Promise<void> {
  const password = "scroll-test-password";
  await page.goto(web.url(`invite/${await web.invite("Scroll")}`));
  await acceptInvitation(page, "scroller", password);
  await page.getByRole("link", { name: "Add profile" }).click();
  await addProfile(page, "Sam", undefined, password);
  await page.getByRole("link", { name: "Yomi, to the home page" }).click();
  await page.getByRole("button", { name: "Sam", exact: true }).click();
  await expect(page).toHaveURL(/\/web\/?$/);
}

test("Back returns to the same spot", async ({ page }) => {
  await signIn(page);

  // A home row scrolled sideways, then a title and the app's Back button.
  const row = page.locator(".row-list").first();
  await expect(row.getByRole("link").nth(10)).toBeAttached();
  await row.evaluate((el) => (el.scrollLeft = 500));
  await expect.poll(() => row.evaluate((el) => el.scrollLeft)).toBe(500);
  await row.getByRole("link").nth(5).click();
  await expect(page).toHaveURL(/\/title\/\d+$/);
  await page.getByRole("button", { name: "Back" }).click();
  await expect(page).toHaveURL(/\/web\/?$/);
  await expect.poll(() => page.locator(".row-list").first().evaluate((el) => el.scrollLeft)).toBe(500);

  // The Movies page scrolled down, then a title and the browser's Back.
  await page.goto(web.url("movies"));
  await expect(page.getByRole("link", { name: /^Film 30/ })).toBeAttached();
  await page.evaluate(() => window.scrollTo(0, 600));
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(600);
  // A real click would first scroll the card into view.
  await page.getByRole("link", { name: /^Film 30/ }).dispatchEvent("click");
  await expect(page).toHaveURL(/\/title\/\d+$/);
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(0);
  await page.goBack();
  await expect(page).toHaveURL(/\/movies$/);
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(600);
});

// Marking reloads the list; replacing all its cards at once used to shorten the
// page for a moment and lose the scroll.
test("marking a title watched keeps the scroll position", async ({ page }) => {
  const password = "mark-test-password";
  await page.goto(web.url(`invite/${await web.invite("Mark")}`));
  await acceptInvitation(page, "marker", password);
  await page.getByRole("link", { name: "Add profile" }).click();
  await addProfile(page, "Mo", undefined, password);

  await page.goto(web.url("movies"));
  await expect(page.getByRole("link", { name: /^Film 30/ })).toBeAttached();
  await page.evaluate(() => window.scrollTo(0, 600));
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(600);
  const card = page.locator(".tile").filter({ has: page.getByRole("link", { name: /^Film 20 / }) });
  await card.hover();
  const before = await page.evaluate(() => window.scrollY);
  await card.getByRole("button", { name: /^Options for/ }).click();
  await page.getByRole("menuitem", { name: "Mark as watched" }).click();
  await expect(card.locator(".poster-watched")).toBeVisible();
  // The list reloads after the mark; the page must not jump while it does.
  await page.waitForTimeout(1000);
  expect(await page.evaluate(() => window.scrollY)).toBe(before);
});
