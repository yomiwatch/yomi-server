import { afterEach, describe, expect, it } from "vitest";
import { setLang } from "./i18n";
import { addedText, qualityLabels, runtimeText } from "./mediaFormat";

afterEach(() => {
  setLang("en");
  localStorage.clear();
});

describe("qualityLabels", () => {
  it("names the resolution and the HDR format", () => {
    expect(qualityLabels({ width: 3840, height: 2160, hdr: "hdr10" })).toEqual(["4K", "HDR10"]);
    expect(qualityLabels({ width: 1920, height: 1080 })).toEqual(["1080p"]);
    expect(qualityLabels({ width: 1280, height: 720 })).toEqual(["720p"]);
    expect(qualityLabels({ width: 720, height: 576 })).toEqual(["SD"]);
    expect(qualityLabels(null)).toEqual([]);
  });
});

describe("runtimeText", () => {
  it("writes hours and minutes in the language", () => {
    expect(runtimeText(9060)).toBe("2 h 31 min");
    expect(runtimeText(2700)).toBe("45 min");
    expect(runtimeText(7500)).toBe("2 h 05 min");
    expect(runtimeText(3600)).toBe("1 h 00 min");
    setLang("nl");
    expect(runtimeText(9060)).toBe("2 u 31 min");
    expect(runtimeText(7500)).toBe("2 u 05 min");
  });
});

describe("addedText", () => {
  it("is relative to now and empty when unknown", () => {
    const now = Date.parse("2026-12-06T12:00:00Z");
    expect(addedText(now / 1000 - 3 * 3600, now)).toBe("3 hours ago");
    expect(addedText(0, now)).toBe("");
  });
});
