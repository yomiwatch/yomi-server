// Test setup for jsdom: tests must never hit the network. A test that needs fetch stubs it itself
// (vi.stubGlobal("fetch", ...)). The guard also records the call, so a caller that swallows the
// error (request() turns it into a NetworkError) still fails the test.
import { afterEach, beforeEach, vi } from "vitest";

let leaked: string[] = [];

beforeEach(() => {
  leaked = [];
  vi.stubGlobal("fetch", (input: unknown) => {
    leaked.push(String(input));
    throw new Error(`Real fetch called in a test (${String(input)}); stub it with vi.stubGlobal("fetch", ...)`);
  });
});

afterEach(() => {
  const calls = leaked;
  leaked = [];
  if (calls.length > 0) throw new Error(`Test called the real fetch: ${calls.join(", ")}`);
});
