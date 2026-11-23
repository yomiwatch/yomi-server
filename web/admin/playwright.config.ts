// End-to-end specs against the real Go server (see e2e/server.ts). Each spec
// file starts its own server with an empty database (spec files run in
// parallel workers; a port taken between picking and binding it is retried
// once, see e2e/server.ts). `npm run e2e` builds the UI first, because the
// server embeds it.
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
    // No traces: a trace logs every action with its arguments, so the
    // passwords the specs type with fill() would land in it (also with
    // snapshots off), and Playwright cannot mask them. A screenshot on
    // failure shows password fields as dots.
    trace: "off",
    screenshot: "only-on-failure",
  },
  projects: [{ name: "chromium", use: { browserName: "chromium" } }],
});
