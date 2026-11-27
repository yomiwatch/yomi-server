// Collects what a page reports as broken: console errors, uncaught errors
// (pageerror), Content-Security-Policy violations and failing requests. The
// specs expect the list to be empty at the end.
//
// Network failures: Chromium also logs every 4xx/5xx response as a console
// error ("Failed to load resource"). Those logs are judged by the response
// instead: a failing asset, font or image, or an API 5xx, is a problem; an
// API 4xx (the admin API under /admin/api/, the TV and web API under /api/)
// is the documented contract (401 from GET /me is how the UI learns it is
// signed out) and is checked by the specs' own assertions.
//
// A request cancelled (net::ERR_ABORTED) because its page went on to another
// document is not a problem either: the admin screen leaves for the web
// app's sign-in page with location.assign while its fonts may still load.
import type { Page, Request } from "@playwright/test";

const networkLog = /^Failed to load resource: /;

/** Starts watching `page` (before its first navigation); returns the problems seen so far. */
export async function watchPage(page: Page): Promise<() => string[]> {
  const problems: string[] = [];
  // Main-frame navigations so far; per request, how many there were when it started.
  let navigations = 0;
  const startedAt = new WeakMap<Request, number>();
  const aborted: { request: Request; text: string }[] = [];
  page.on("framenavigated", (f) => {
    if (f === page.mainFrame()) navigations++;
  });
  page.on("request", (r) => startedAt.set(r, navigations));
  page.on("console", (m) => {
    if (m.type() === "error" && !networkLog.test(m.text())) problems.push(`console error: ${m.text()} (${m.location().url})`);
  });
  page.on("pageerror", (e) => problems.push(`page error: ${e.message}`));
  page.on("response", (r) => {
    const api = /^\/(admin\/)?api\//.test(new URL(r.url()).pathname);
    if (r.status() >= 500 || (r.status() >= 400 && !api)) problems.push(`failed request: ${r.status()} ${r.url()}`);
  });
  page.on("requestfailed", (r) => {
    const text = `request failed: ${r.url()} (${r.failure()?.errorText ?? "?"})`;
    if (r.failure()?.errorText === "net::ERR_ABORTED") aborted.push({ request: r, text });
    else problems.push(text);
  });
  // Chromium logs most violations as console errors too; the event catches every one.
  await page.addInitScript(() => {
    document.addEventListener("securitypolicyviolation", (e) => {
      console.error(`CSP violation: ${e.violatedDirective} blocked ${e.blockedURI || "inline"}`);
    });
  });
  // Decided when asked: by then the navigation that cancelled a request has been seen.
  return () => [...problems, ...aborted.filter((a) => startedAt.get(a.request) === navigations).map((a) => a.text)];
}
