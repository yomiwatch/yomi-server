import { beforeAll, beforeEach, describe, expect, it } from "vitest";
import { backFallback, canGoBack, trackHistory } from "./back";

beforeAll(trackHistory);
// A fresh first entry: no tag, as when the app is opened by a link or bookmark.
beforeEach(() => window.history.replaceState({ yomiIdx: 0 }, "", "/web/start"));

describe("canGoBack", () => {
  it("is false on the entry the app was opened on", () => {
    expect(canGoBack()).toBe(false);
  });

  it("is true after an in-app push", () => {
    window.history.pushState(null, "", "/web/movies");
    expect(canGoBack()).toBe(true);
    window.history.pushState({ other: 1 }, "", "/web/title/9");
    expect(canGoBack()).toBe(true);
    expect(window.history.state.other).toBe(1);
  });

  it("ignores replace navigations (redirects, typing in search)", () => {
    window.history.replaceState(null, "", "/web/login");
    window.history.replaceState(null, "", "/web/profiles");
    expect(canGoBack()).toBe(false);
    window.history.pushState(null, "", "/web/title/9");
    window.history.replaceState(null, "", "/web/search?q=a");
    expect(canGoBack()).toBe(true);
  });

  it("follows the browser's Back to the first entry", async () => {
    window.history.pushState(null, "", "/web/movies");
    window.history.pushState(null, "", "/web/title/9");
    expect(canGoBack()).toBe(true);
    await goBack();
    expect(canGoBack()).toBe(true);
    await goBack();
    expect(canGoBack()).toBe(false);
  });
});

function goBack(): Promise<void> {
  return new Promise((resolve) => {
    window.addEventListener("popstate", () => resolve(), { once: true });
    window.history.back();
  });
}

describe("backFallback", () => {
  it("is the list of the kind, else Home", () => {
    expect(backFallback("movie")).toBe("/movies");
    expect(backFallback("series")).toBe("/series");
    expect(backFallback("episode")).toBe("/");
    expect(backFallback("")).toBe("/");
  });
});
