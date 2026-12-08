import { describe, expect, it } from "vitest";
import { iso1, languageChoices, languageName } from "./languages";

describe("languages", () => {
  it("offers the admin's list of subtitle languages", () => {
    expect(languageChoices).toEqual(["nl", "en", "de", "fr", "es", "it", "pt", "sv", "da", "no", "fi", "pl", "cs", "hu", "el", "tr", "ru", "uk", "ar", "he", "ja", "ko", "zh"]);
  });

  it("names a language in the UI language", () => {
    expect(languageName("nl")).toBe("Dutch");
  });

  it("maps a track's 2- or 3-letter code to ISO 639-1, as the server does", () => {
    expect(iso1("nl")).toBe("nl");
    expect(iso1("nld")).toBe("nl");
    expect(iso1("dut")).toBe("nl");
    expect(iso1("ENG")).toBe("en");
    expect(iso1("ger")).toBe("de");
    expect(iso1("nob")).toBe("nb");
    expect(iso1("und")).toBe("");
    expect(iso1(undefined)).toBe("");
  });
});
