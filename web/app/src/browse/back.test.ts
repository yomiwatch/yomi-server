import { beforeEach, describe, expect, it } from "vitest";
import { backFallback, canGoBack, noteNavigation, resetNavigationCount } from "./back";

describe("back target", () => {
  beforeEach(resetNavigationCount);

  it("goes back only after an in-app navigation", () => {
    expect(canGoBack()).toBe(false);
    noteNavigation();
    expect(canGoBack()).toBe(true);
    resetNavigationCount();
    expect(canGoBack()).toBe(false);
  });

  it("falls back to the list of the kind, else Home", () => {
    expect(backFallback("movie")).toBe("/movies");
    expect(backFallback("series")).toBe("/series");
    expect(backFallback("episode")).toBe("/");
    expect(backFallback("")).toBe("/");
  });
});
