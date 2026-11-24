// The first-start steps above the card are never wider than the card: on
// every step, in English and Dutch (longer labels), at desktop and phone
// width.
import { expect, test, type Page } from "@playwright/test";
import { watchPage } from "./console";
import { skipReason, startServer, type RunningServer } from "./server";

const reason = skipReason();
test.skip(reason !== undefined, reason ?? "");

let server: RunningServer;

test.beforeAll(async () => {
  test.setTimeout(180_000);
  server = await startServer();
});

test.afterAll(async () => {
  await server?.stop();
});

const widths = [1280, 760, 390, 320];

/** Checks the steps against the card at every width, in both languages. */
async function checkSteps(page: Page, what: string) {
  for (const lang of ["en", "nl"]) {
    await page.evaluate((l) => localStorage.setItem("yomi.lang", l), lang);
    for (const width of widths) {
      await page.setViewportSize({ width, height: 900 });
      await page.reload();
      const steps = page.getByRole("list", { name: lang === "en" ? "Steps" : "Stappen" });
      await expect(steps).toBeVisible();
      const s = (await steps.boundingBox())!;
      const c = (await page.locator("main.auth-card").boundingBox())!;
      const at = `${what}, ${lang}, ${width} px`;
      expect.soft(s.x, `steps start before the card: ${at}`).toBeGreaterThanOrEqual(c.x - 0.5);
      expect.soft(s.x + s.width, `steps end after the card: ${at}`).toBeLessThanOrEqual(c.x + c.width + 0.5);
      // No step sticks out of the list either.
      const items = await steps.getByRole("listitem").evaluateAll((lis) =>
        lis.map((li) => {
          const r = li.getBoundingClientRect();
          return { left: r.left, right: r.right };
        }),
      );
      for (const r of items) {
        expect.soft(r.left, `a step starts before the card: ${at}`).toBeGreaterThanOrEqual(c.x - 0.5);
        expect.soft(r.right, `a step ends after the card: ${at}`).toBeLessThanOrEqual(c.x + c.width + 0.5);
      }
      const scrollWidth = await page.evaluate(() => document.documentElement.scrollWidth);
      expect.soft(scrollWidth, `horizontal scroll: ${at}`).toBeLessThanOrEqual(width);
    }
  }
  await page.evaluate(() => localStorage.setItem("yomi.lang", "en"));
}

test("the first-start steps fit within the card", async ({ browser }) => {
  test.setTimeout(180_000);
  const context = await browser.newContext({ locale: "en-US", reducedMotion: "reduce" });
  const page = await context.newPage();
  const problems = await watchPage(page);
  const url = (path: string) => new URL(path, server.adminURL).toString();

  await page.goto(url("setup"));
  await expect(page.getByRole("heading", { name: "Welcome to Yomi" })).toBeVisible();
  await checkSteps(page, "account step");

  await page.setViewportSize({ width: 1280, height: 900 });
  await page.reload();
  const password = "a-long-password";
  await page.getByLabel("Server name").fill("Home");
  await page.getByLabel("Username").fill("jesse");
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByLabel("Repeat password").fill(password);
  await page.getByRole("button", { name: "Create account and continue" }).click();
  await expect(page).toHaveURL(/\/admin\/setup\/library$/);
  await checkSteps(page, "library step");

  await page.goto(url("setup/address"));
  await checkSteps(page, "address step");

  await page.goto(url("setup/tv"));
  await checkSteps(page, "TV step");

  expect.soft(problems(), "console errors, page errors or CSP violations").toEqual([]);
  await context.close();
});
