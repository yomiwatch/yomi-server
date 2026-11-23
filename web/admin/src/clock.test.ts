import { createRoot, createEffect } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vitest";
import { noteServerTime, resetServerTime, toServerTime } from "./clock";

afterEach(() => {
  resetServerTime();
  vi.useRealTimers();
});

describe("toServerTime", () => {
  it("follows the server's clock as soon as it arrives (reactive)", () => {
    vi.useFakeTimers();
    vi.setSystemTime(Date.parse("2026-11-24T12:00:00Z"));
    const seen: number[] = [];
    const dispose = createRoot((d) => {
      createEffect(() => seen.push(toServerTime(Date.now())));
      return d;
    });
    noteServerTime("2026-11-24T11:00:00Z");
    dispose();
    expect(seen).toEqual([Date.parse("2026-11-24T12:00:00Z"), Date.parse("2026-11-24T11:00:00Z")]);
  });
});
