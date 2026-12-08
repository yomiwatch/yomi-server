import { afterEach, describe, expect, it } from "vitest";
import { forgetLocalTracks } from "./localTracks";

afterEach(() => localStorage.clear());

describe("forgetLocalTracks", () => {
  it("removes every yomi.tracks.* key and nothing else", () => {
    localStorage.setItem("yomi.tracks.1", '{"audioLang":"nl"}');
    localStorage.setItem("yomi.tracks.42", '{"subtitleLang":"off"}');
    localStorage.setItem("yomi.bandwidth", "5000");
    localStorage.setItem("yomi.tracksX", "keep");
    localStorage.setItem("other", "keep");
    forgetLocalTracks();
    expect(localStorage.getItem("yomi.tracks.1")).toBeNull();
    expect(localStorage.getItem("yomi.tracks.42")).toBeNull();
    expect(localStorage.getItem("yomi.bandwidth")).toBe("5000");
    expect(localStorage.getItem("yomi.tracksX")).toBe("keep");
    expect(localStorage.getItem("other")).toBe("keep");
  });

  it("does not throw when storage is unavailable", () => {
    const desc = Object.getOwnPropertyDescriptor(window, "localStorage")!;
    Object.defineProperty(window, "localStorage", { configurable: true, get: () => { throw new Error("denied"); } });
    try {
      expect(() => forgetLocalTracks()).not.toThrow();
    } finally {
      Object.defineProperty(window, "localStorage", desc);
    }
  });
});
