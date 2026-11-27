// Accessibility check with axe against the real server: SignIn, Overview,
// Profiles (with the "Add profile" dialog open) and Settings, at desktop
// (1280 px) and phone (390 px) width. Serious and critical violations fail,
// and so do horizontal scrolling at phone width and any console error, page
// error or CSP violation. All findings of a run are
// collected (soft assertions), so one failure lists every problem.
import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import { watchPage } from "./console";
import { originOf, skipReason, startServer, type RunningServer } from "./server";

const reason = skipReason();
test.skip(reason !== undefined, reason ?? "");
// Not serial: when one width fails, the other still runs (on a fresh server).

const username = "jesse";
const password = "a-long-password";

let server: RunningServer;

/** Calls the admin API from Node with the session cookie of the setup. */
async function adminCall(cookie: string, method: string, path: string, body?: unknown): Promise<Response> {
  const res = await fetch(`${server.adminAPI}${path}`, {
    method,
    headers: { "Content-Type": "application/json", Cookie: cookie, Origin: originOf(server.adminAPI) },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  expect(res.ok, `${method} ${path}: ${res.status}`).toBe(true);
  return res;
}

test.beforeAll(async () => {
  test.setTimeout(180_000);
  server = await startServer();
  // A set-up server with a library and a profile, so the pages have content.
  const res = await fetch(`${server.adminAPI}/setup`, {
    method: "POST",
    headers: { "Content-Type": "application/json", Origin: originOf(server.adminAPI) },
    body: JSON.stringify({ serverName: "Home", username, password }),
  });
  expect(res.ok, `POST /setup: ${res.status}`).toBe(true);
  const cookie = res.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
  await adminCall(cookie, "PUT", "/settings", { onboardingDone: true });
  const lib = (await (await adminCall(cookie, "POST", "/libraries", { kind: "movies", path: `${server.mediaDir}/Movies` })).json()) as {
    id: number;
  };
  await adminCall(cookie, "POST", `/libraries/${lib.id}/scan`);
  await adminCall(cookie, "POST", "/profiles", { name: "Kids", color: "green", maxAge: 12 });
});

test.afterAll(async () => {
  await server?.stop();
});

/** Waits until no CSS animation or transition is running. */
async function settle(page: Page) {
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
    const url = (path: string) => new URL(path, server.adminURL).toString();

    await page.goto(server.adminURL);
    await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
    await check(page, width, "SignIn");

    await page.getByLabel("Username").fill(username);
    await page.getByLabel("Password", { exact: true }).fill(password);
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Library", exact: true })).toContainText("1 movie", { timeout: 30_000 });
    await check(page, width, "Overview");

    await page.goto(url("profiles"));
    await expect(page.getByRole("heading", { level: 1, name: "Profiles" })).toBeVisible();
    await expect(page.getByRole("main")).toContainText("Kids");
    await check(page, width, "Profiles");
    await page.getByRole("main").getByRole("button", { name: "Add profile" }).click();
    await expect(page.getByRole("dialog", { name: "Add profile" })).toBeVisible();
    await check(page, width, "Profiles with the Add profile dialog");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toBeHidden();

    await page.goto(url("users"));
    await expect(page.getByRole("heading", { level: 1, name: "Users" })).toBeVisible();
    // Enabled once the lists are loaded (the other width may have left an invitation).
    await expect(page.getByRole("main").getByRole("button", { name: "Invite someone" })).toBeEnabled();
    await check(page, width, "Users");
    await page.getByRole("main").getByRole("button", { name: "Invite someone" }).click();
    const invite = page.getByRole("dialog", { name: "Invite someone" });
    await invite.getByLabel("Who is it for?").fill(`Grandma ${width}`);
    await check(page, width, "Users with the Invite someone dialog");
    await invite.getByRole("button", { name: "Make link" }).click();
    const share = page.getByRole("dialog", { name: "Share invitation" });
    await share.getByRole("button", { name: "Show QR code" }).click();
    await expect(share.getByRole("img", { name: "QR code of the link" })).toBeVisible();
    await check(page, width, "Users with the share dialog and QR code");
    await share.getByRole("button", { name: "Done" }).click();
    await expect(page.getByRole("dialog")).toBeHidden();

    await page.goto(url("settings"));
    await expect(page.getByRole("heading", { level: 1, name: "Settings" })).toBeVisible();
    await expect(page.getByLabel("Server name")).toHaveValue("Home");
    await check(page, width, "Settings");

    expect.soft(problems(), `console errors, page errors or CSP violations at ${width} px`).toEqual([]);
    await context.close();
  });
}
