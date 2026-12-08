import { describe, expect, it } from "vitest";
import { languageChoices, languageName, trackChoice } from "./languages";

describe("languages", () => {
  it("offers the admin's list of subtitle languages", () => {
    expect(languageChoices).toEqual(["nl", "en", "de", "fr", "es", "it", "pt", "sv", "da", "no", "fi", "pl", "cs", "hu", "el", "tr", "ru", "uk", "ar", "he", "ja", "ko", "zh"]);
  });

  it("names a language in the UI language", () => {
    expect(languageName("nl")).toBe("Dutch");
  });

  it("stores a track's language code as the server gets it: trimmed, lower case", () => {
    const d = {
      audio: [
        { index: 1, codec: "aac", language: " ENG ", channels: 2, default: true },
        { index: 2, codec: "aac", language: "und", channels: 2, default: false },
      ],
      subtitles: [
        { index: 3, codec: "subrip", language: "Dut", image: false, default: false, forced: false },
        { index: 4, codec: "subrip", language: "zxx", image: false, default: false, forced: false },
        { index: 5, codec: "subrip", image: false, default: false, forced: false },
      ],
    };
    expect(trackChoice(d, 1, 3)).toEqual({ audioLanguage: "eng", subtitleLanguage: "dut" });
    expect(trackChoice(d, 1, null)).toEqual({ audioLanguage: "eng", subtitleLanguage: "" });
    // Untagged audio (none, und, mul, zxx, mis) is Original; an untagged subtitle is not stored.
    expect(trackChoice(d, 2, null)).toEqual({ audioLanguage: "", subtitleLanguage: "" });
    expect(trackChoice(d, 1, 4)).toBeNull();
    expect(trackChoice(d, 1, 5)).toBeNull();
  });
});
