// Yomi Connect's own pages in Chromium, under their production CSP: the
// pairing page of a QR code (/p/K7MQ2F), the entry page (/go)
// and the remember pass's refusal for a server Connect does not know
// (/remember, 400 with a "Back" button). pages.js must run (the server list
// from localStorage, the address form, the iPhone hint only on an iPhone)
// and no page may log a console error, throw, or violate its CSP.
//
// Builds and runs the yomi-connect next to this repository
// (../yomi-connect, or YOMI_CONNECT_DIR) with in-memory DNS, a temp
// database and a free local port: no secrets, no network. Skipped when that
// checkout or Go is missing.
import { spawn, spawnSync, type ChildProcess } from "node:child_process";
import { existsSync, mkdtempSync, realpathSync, rmSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { devices, expect, test, type Page, type Route } from "@playwright/test";

const here = dirname(fileURLToPath(import.meta.url));
const connectDir = resolve(process.env.YOMI_CONNECT_DIR ?? join(here, "../../../../yomi-connect"));

function skipReason(): string | undefined {
  if (!existsSync(join(connectDir, "cmd/yomi-connect"))) return `needs a yomi-connect checkout at ${connectDir} (or YOMI_CONNECT_DIR)`;
  if (spawnSync("go", ["version"], { stdio: "ignore" }).status !== 0) return "needs go in the PATH";
  return undefined;
}

const reason = skipReason();
test.skip(reason !== undefined, reason ?? "");
test.describe.configure({ mode: "serial" });

let child: ChildProcess | undefined;
let tmp = "";
let base = "";

function freePort(): Promise<number> {
  return new Promise((ok, fail) => {
    const s = createServer();
    s.once("error", fail);
    s.listen(0, "127.0.0.1", () => {
      const addr = s.address();
      const port = typeof addr === "object" && addr ? addr.port : 0;
      s.close(() => ok(port));
    });
  });
}

const cleanUp = () => {
  child?.kill("SIGKILL");
  if (tmp) rmSync(tmp, { recursive: true, force: true });
};
process.once("exit", cleanUp);

test.beforeAll(async () => {
  test.setTimeout(120_000);
  tmp = mkdtempSync(join(realpathSync(tmpdir()), "yomi-connect-e2e-"));
  const bin = join(tmp, "yomi-connect");
  const built = spawnSync("go", ["build", "-o", bin, "./cmd/yomi-connect"], { cwd: connectDir, encoding: "utf8" });
  expect(built.status, `go build yomi-connect:\n${built.stderr}`).toBe(0);
  const port = await freePort();
  base = `http://127.0.0.1:${port}`;
  child = spawn(bin, [], {
    cwd: tmp,
    stdio: "ignore",
    env: {
      PATH: process.env.PATH ?? "",
      HOME: tmp,
      YOMI_DNS: "memory",
      YOMI_CONNECT_ADDR: `127.0.0.1:${port}`,
      YOMI_CONNECT_DB: join(tmp, "connect.db"),
    },
  });
  await expect
    .poll(
      async () => {
        try {
          return (await fetch(`${base}/go`, { signal: AbortSignal.timeout(1_000) })).status;
        } catch {
          return 0;
        }
      },
      { message: "yomi-connect answers", timeout: 30_000 },
    )
    .toBe(200);
});

test.afterAll(async () => {
  if (child && child.exitCode === null && child.signalCode === null) {
    const exited = new Promise<void>((r) => child!.once("exit", () => r()));
    child.kill("SIGTERM");
    await exited;
  }
  child = undefined;
  rmSync(tmp, { recursive: true, force: true });
  tmp = "";
});

/** Console errors, page errors and CSP violations; `allow`ed responses (an expected 400) are not problems. */
async function watch(page: Page, allow: (status: number, url: string) => boolean = () => false): Promise<() => string[]> {
  const problems: string[] = [];
  page.on("console", (m) => {
    // Chromium logs every 4xx/5xx as "Failed to load resource": judged by the response below.
    if (m.type() === "error" && !/^Failed to load resource: /.test(m.text())) problems.push(`console error: ${m.text()}`);
  });
  page.on("pageerror", (e) => problems.push(`page error: ${e.message}`));
  page.on("response", (r) => {
    if (r.status() >= 400 && !allow(r.status(), r.url())) problems.push(`failed request: ${r.status()} ${r.url()}`);
  });
  page.on("requestfailed", (r) => problems.push(`request failed: ${r.url()} (${r.failure()?.errorText ?? "?"})`));
  await page.addInitScript(() => {
    document.addEventListener("securitypolicyviolation", (e) => {
      console.error(`CSP violation: ${e.violatedDirective} blocked ${e.blockedURI || "inline"}`);
    });
  });
  return () => [...problems];
}

/** Puts a remembered server in Connect's localStorage before any page script runs. */
async function remember(page: Page, url: string, name: string): Promise<void> {
  await page.addInitScript(
    ([u, n]) => localStorage.setItem("yomi.servers", JSON.stringify([{ url: u, name: n, lastUsed: Date.now() }])),
    [url, name],
  );
}

const home = "https://thuis.example";

test("the pairing page of a QR code (/p/K7MQ2F)", async ({ page }) => {
  const problems = await watch(page);
  await remember(page, home, "Thuis");
  // The address form leads to the server's /koppelen: answered here, nothing goes out.
  const server = (r: Route) => r.fulfill({ contentType: "text/html", body: "<!doctype html><title>server</title>" });
  await page.route(`${home}/**`, server);
  await page.route("https://ander.example:8098/**", server);
  const res = await page.goto(`${base}/p/K7MQ2F`);
  expect(res?.status()).toBe(200);
  expect(res?.headers()["content-security-policy"]).toContain("script-src 'self'");
  await expect(page.locator(".code")).toHaveAttribute("aria-label", "K7MQ2F");
  // pages.js ran: the remembered server is listed with the code.
  await expect(page.locator("#servers-section")).toBeVisible();
  await expect(page.locator("#servers a.server")).toHaveAttribute("href", `${home}/koppelen?code=K7MQ2F`);
  await expect(page.locator("#servers .server-name")).toHaveText("Thuis");
  // Under the list the field is the other choice.
  await expect(page.locator("#address-label")).toHaveText("Another server");
  // A desktop browser gets no iPhone hint.
  await expect(page.locator("#address-form")).toBeVisible();
  await expect(page.locator("#iphone-hint")).toBeHidden();
  // Garbage is refused in the page; an address goes to that server's /koppelen.
  await page.locator("#address").fill("http://not-https.example");
  await page.locator("#address-form button[type=submit]").click();
  await expect(page.locator("#address-error")).toBeVisible();
  await expect(page.locator("#address")).toHaveAttribute("aria-invalid", "true");
  await page.locator("#address").fill("ander.example:8098");
  await expect(page.locator("#address-error")).toBeHidden();
  await page.locator("#address-form button[type=submit]").click();
  await expect(page).toHaveURL("https://ander.example:8098/koppelen?code=K7MQ2F");
  expect(problems()).toEqual([]);
});

test("the pairing page shows the iPhone hint on an iPhone", async ({ browser }) => {
  const { userAgent, viewport, deviceScaleFactor, isMobile, hasTouch } = devices["iPhone 13"];
  const context = await browser.newContext({ userAgent, viewport, deviceScaleFactor, isMobile, hasTouch });
  const page = await context.newPage();
  const problems = await watch(page);
  await page.goto(`${base}/p/K7MQ2F`);
  await expect(page.locator("#iphone-hint")).toBeVisible();
  // No remembered servers: no list, and the field is the server's address.
  await expect(page.locator("#servers-section")).toBeHidden();
  await expect(page.locator("#address-label")).toHaveText("Your server's address");
  expect(problems()).toEqual([]);
  await context.close();
});

test("the entry page (/go) and the refused remember pass (/remember)", async ({ page }) => {
  const refused = (status: number, url: string) => status === 400 && new URL(url).pathname === "/remember";
  const problems = await watch(page, refused);
  await remember(page, home, "");
  const res = await page.goto(`${base}/go`);
  expect(res?.status()).toBe(200);
  expect(res?.headers()["content-security-policy"]).toContain("script-src 'self'");
  await expect(page.locator("#address-form")).toBeVisible();
  // A server without a name shows its host; the link signs in there.
  await expect(page.locator("#servers a.server")).toHaveAttribute("href", `${home}/inloggen`);
  await expect(page.locator("#servers .server-name")).toHaveText("thuis.example");
  // An empty field asks for the address; garbage is called invalid.
  await page.locator("#address").fill("");
  await page.locator("#address-form button[type=submit]").click();
  await expect(page.locator("#address-empty")).toBeVisible();
  await expect(page.locator("#address-error")).toBeHidden();
  await page.locator("#address").fill("http://not-https.example");
  await page.locator("#address-form button[type=submit]").click();
  await expect(page.locator("#address-error")).toBeVisible();
  await expect(page.locator("#address-empty")).toBeHidden();

  // Connect knows no server at all here: the pass refuses, without a link, and offers Back.
  const unknown = new URLSearchParams({ server: "https://onbekend.example", back: "https://onbekend.example/" });
  const pass = await page.goto(`${base}/remember?${unknown}`);
  expect(pass?.status()).toBe(400);
  expect(pass?.headers()["content-security-policy"]).toContain("script-src 'self'");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Unknown address");
  await expect(page.locator("main a")).toHaveCount(0);
  await expect(page.locator("body")).not.toContainText("onbekend.example");
  const back = page.locator("#go-back");
  await expect(back).toBeVisible();
  await back.click();
  await expect(page).toHaveURL(`${base}/go`);
  expect(problems()).toEqual([]);
});
