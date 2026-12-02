import { describe, expect, it } from "vitest";
import { detectCapabilities } from "@yomiwatch/sdk/caps/detect";
import { canPlayHere, webCapsEnv, type WebGlobals } from "./caps";

const mse = (supports: (mime: string) => boolean) => ({ isTypeSupported: supports });

describe("webCapsEnv", () => {
  it("uses ManagedMediaSource when MediaSource is missing", async () => {
    const g: WebGlobals = { ManagedMediaSource: mse((m) => m.includes("avc1")) };
    const caps = await detectCapabilities(webCapsEnv(g));
    expect(caps.video).toEqual(["h264"]);
  });

  it("reports no HEVC when the browser lacks it", async () => {
    const g: WebGlobals = { MediaSource: mse((m) => !m.includes("hvc1") && !m.includes("hev1")) };
    const caps = await detectCapabilities(webCapsEnv(g));
    expect(caps.video).toContain("h264");
    expect(caps.video).not.toContain("hevc");
    expect(caps.video).not.toContain("hevc-main10");
  });

  it("reports nothing without any MSE", async () => {
    const caps = await detectCapabilities(webCapsEnv({}));
    expect(caps.video).toEqual([]);
    expect(caps.audio).toEqual([]);
  });

  it("asks navigator.mediaCapabilities about 4K", async () => {
    const g: WebGlobals = {
      MediaSource: mse(() => true),
      navigator: { mediaCapabilities: { decodingInfo: async () => ({ supported: true }) } },
    };
    const caps = await detectCapabilities(webCapsEnv(g));
    expect(caps.maxWidth).toBe(3840);
  });
});

describe("canPlayHere", () => {
  it("is false without any MSE", () => {
    expect(canPlayHere({})).toBe(false);
  });
});
