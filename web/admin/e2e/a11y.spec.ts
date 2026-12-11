// Accessibility check with axe against the real server: Overview, Profiles
// (with the "Add profile" dialog open), Users, the five Settings pages (and
// the subtitle provider's Set up dialog), Movies, Series, a
// title's detail page and the No access
// page (signing in happens on the web app's page, checked there), at desktop
// (1280 px) and phone (390 px) width. Serious and critical violations fail,
// and so do horizontal scrolling at phone width and any console error, page
// error or CSP violation. All findings of a run are
// collected (soft assertions), so one failure lists every problem.
import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import { watchPage } from "./console";
import { originOf, skipReason, startServer, userCookie, type RunningServer } from "./server";

const reason = skipReason();
test.skip(reason !== undefined, reason ?? "");
// Not serial: when one width fails, the other still runs (on a fresh server).

const username = "jesse";
const password = "a-long-password";
// A user without the server admin right (an accepted invitation).
const watcher = "anna";
const watcherPassword = "annas-long-password";

let server: RunningServer;
// The id of the one movie of the set-up library, for its detail page.
let movieId = 0;

/** Calls the admin API from Node with the user cookie of the setup. */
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
  server = await startServer({ webApp: true });
  // A set-up server with a library and a profile, so the pages have content.
  const res = await fetch(`${server.adminAPI}/setup`, {
    method: "POST",
    headers: { "Content-Type": "application/json", Origin: originOf(server.adminAPI) },
    body: JSON.stringify({ serverName: "Home", username, password }),
  });
  expect(res.ok, `POST /setup: ${res.status}`).toBe(true);
  const cookie = userCookie(res);
  await adminCall(cookie, "PUT", "/settings", { onboardingDone: true });
  const lib = (await (await adminCall(cookie, "POST", "/libraries", { kind: "movies", path: `${server.mediaDir}/Movies` })).json()) as {
    id: number;
  };
  await adminCall(cookie, "POST", `/libraries/${lib.id}/scan`);
  // The scan runs in the background: wait until the movie is listed.
  await expect
    .poll(
      async () => {
        const list = (await (await adminCall(cookie, "GET", "/items?kind=movie")).json()) as { items: { id: number }[] };
        movieId = list.items[0]?.id ?? 0;
        return movieId;
      },
      { timeout: 30_000 },
    )
    .toBeGreaterThan(0);
  await adminCall(cookie, "POST", "/profiles", { name: "Kids", color: "green", maxAge: 12 });
  const invited = (await (
    await adminCall(cookie, "POST", "/invitations", {
      label: "Anna",
      householdId: 1,
      newHouseholdName: "",
      libraryIds: [],
      profileId: null,
      canManage: false,
    })
  ).json()) as { url: string };
  const token = /\/invite\/([^/?#]+)$/.exec(invited.url)?.[1];
  expect(token, `the invitation link ends with its token: ${invited.url}`).toBeTruthy();
  const accepted = await fetch(`${server.tvAPI}/web/invitations/${token}/accept`, {
    method: "POST",
    headers: { "Content-Type": "application/json", Origin: originOf(server.tvAPI) },
    body: JSON.stringify({ username: watcher, password: watcherPassword }),
  });
  expect(accepted.status, "accepting the invitation").toBe(201);
});

/** On the web app's sign-in page the admin screen sent the browser to: signs in and waits for /admin/. */
async function signIn(page: Page, name: string, pass: string) {
  await expect(page).toHaveURL(/\/web\/login\?next=%2Fadmin%2F$/);
  await page.getByLabel("Username").fill(name);
  await page.getByLabel("Password", { exact: true }).fill(pass);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(/\/admin\/$/);
}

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
    await signIn(page, username, password);
    await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Movies", exact: true })).toContainText("1", { timeout: 30_000 });
    await check(page, width, "Overview");

    await page.goto(url("profiles"));
    await expect(page.getByRole("heading", { level: 1, name: "Profiles" })).toBeVisible();
    await expect(page.getByRole("main")).toContainText("Kids");
    await check(page, width, "Profiles");
    await page.getByRole("main").getByRole("button", { name: "Add", exact: true }).click();
    await page.getByRole("menuitem", { name: "Profile" }).click();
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

    await page.goto(url("settings/general"));
    await expect(page.getByRole("heading", { level: 1, name: "General" })).toBeVisible();
    await expect(page.getByLabel("Server name")).toHaveValue("Home");
    await check(page, width, "Settings: General");

    await page.goto(url("settings/metadata"));
    await expect(page.getByRole("heading", { level: 1, name: "Metadata" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Covers and descriptions (TMDB)" })).toBeVisible();
    await check(page, width, "Settings: Metadata");

    await page.goto(url("settings/providers"));
    await expect(page.getByRole("heading", { level: 1, name: "Providers" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Metadata" })).toContainText("TMDB");
    await expect(page.getByRole("region", { name: "Segments" })).toContainText("Segment timestamps from");
    const subtitlesCard = page.getByRole("region", { name: "Subtitles" });
    if (!(await subtitlesCard.getByText("OpenSubtitles.com").isVisible())) {
      await subtitlesCard.getByRole("button", { name: "Add provider" }).click();
      await page.getByRole("menuitem", { name: "OpenSubtitles.com" }).click();
      await expect(page.getByRole("dialog", { name: "Set up OpenSubtitles.com" })).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(page.getByRole("dialog")).toBeHidden();
    }
    await expect(subtitlesCard).toContainText("OpenSubtitles.com");
    await check(page, width, "Settings: Providers");
    await subtitlesCard.getByRole("button", { name: "Set up" }).click();
    await expect(page.getByRole("dialog", { name: "Set up OpenSubtitles.com" })).toBeVisible();
    await check(page, width, "Settings: Providers with the Set up dialog");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toBeHidden();

    await page.goto(url("settings/subtitles"));
    await expect(page.getByRole("heading", { level: 1, name: "Subtitles" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Providers" })).toContainText("OpenSubtitles.com");
    await check(page, width, "Settings: Subtitles");

    await page.goto(url("settings/segments"));
    await expect(page.getByRole("heading", { level: 1, name: "Segments" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Sources" })).toContainText("TheIntroDB");
    await check(page, width, "Settings: Segments");

    await page.goto(url("settings/transcoding"));
    await expect(page.getByRole("heading", { level: 1, name: "Transcoding" })).toBeVisible();
    await expect(page.getByLabel("Transcodes at the same time (max.)")).toBeVisible();
    await check(page, width, "Settings: Transcoding");

    await page.goto(url("settings/network"));
    await expect(page.getByRole("heading", { level: 1, name: "Network" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Address and pairing" })).toBeVisible();
    await check(page, width, "Settings: Network");

    await page.goto(url("movies"));
    await expect(page.getByRole("heading", { level: 1, name: "Movies" })).toBeVisible();
    await expect(page.locator("table.media-table tbody tr")).toHaveCount(1);
    await check(page, width, "Movies (list)");

    await page.goto(url("movies?view=grid"));
    await expect(page.getByRole("heading", { level: 1, name: "Movies" })).toBeVisible();
    await expect(page.locator("ul.media-posters li")).toHaveCount(1);
    await check(page, width, "Movies (grid)");

    await page.goto(url("series"));
    await expect(page.getByRole("heading", { level: 1, name: "Series" })).toBeVisible();
    await expect(page.getByText("No series yet.")).toBeVisible();
    await check(page, width, "Series");

    await page.goto(url(`titles/${movieId}`));
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    await expect(page.locator("a.title-back")).toHaveText("Movies");
    await check(page, width, "Title detail");

    // Signed in as a user without the server admin right: the No access page.
    // (At phone width the navigation is behind the menu; the smoke spec signs out there.)
    await context.clearCookies();
    await page.goto(server.adminURL);
    await signIn(page, watcher, watcherPassword);
    await expect(page.getByRole("heading", { level: 1, name: "No access" })).toBeVisible();
    await check(page, width, "No access");

    expect.soft(problems(), `console errors, page errors or CSP violations at ${width} px`).toEqual([]);
    await context.close();
  });
}
