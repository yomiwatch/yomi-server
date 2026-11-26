// End-to-end specs of the web version against the real Go server (see
// ../admin/e2e/server.ts). Each spec file starts its own server with an empty
// database and points the browser at its web address. `npm run e2e` builds
// the web version and the admin UI first, because the server embeds both.
import { defineConfig, devices } from "@playwright/test";

export default defineConfig({
  testDir: "./e2e",
  outputDir: "./test-results",
  timeout: 120_000,
  expect: { timeout: 15_000 },
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: 0,
  reporter: process.env.CI ? "line" : "list",
  use: {
    ...devices["Desktop Chrome"],
    viewport: { width: 1280, height: 800 },
    locale: "en-US",
    // No traces: they would log the passwords the specs type (see web/admin).
    trace: "off",
    screenshot: "only-on-failure",
  },
  projects: [{ name: "chromium", use: { browserName: "chromium" } }],
});
