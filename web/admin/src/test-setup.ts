import { afterEach } from "vitest";
import { forgetQueries } from "./queries";

// jsdom has no layout engine and lacks scrollIntoView, which the router
// calls when it navigates to a #hash. Tests that need to assert scrolling
// stub it themselves; this default keeps the rest from failing.
if (!Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = function scrollIntoView() {};
}

// The lists kept for the session (queries.ts) must not leak between tests.
afterEach(() => forgetQueries());
