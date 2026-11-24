import { afterEach, describe, expect, it } from "vitest";
import { setLang } from "./i18n";
import { languageName, metadataLanguages, suggestMetadataLanguage, suggestRatingCountry } from "./locale";

afterEach(() => setLang("en"));

const countries = ["NL", "US", "GB", "DE", "FR", "BE"];

describe("suggestMetadataLanguage", () => {
  it.each([
    [["de-DE", "en-US"], "de-DE"],
    [["nl"], "nl-NL"],
    [["nl-BE", "nl"], "nl-BE"],
    [["de-AT", "de"], "de-DE"],
    [["en-GB"], "en-GB"],
    [["en-AU"], "en-US"],
    [["pt-br"], "pt-BR"],
    [["pt"], "pt-PT"],
    [["nb-NO"], "no-NO"],
    [["xx-YY", "fr-CA"], "fr-FR"],
    [["is-IS"], "en-US"],
    [[], "en-US"],
  ])("%j → %s", (browser, want) => {
    expect(suggestMetadataLanguage(browser)).toBe(want);
  });

  it("only suggests languages from the list", () => {
    for (const l of ["nl-NL", "de-AT", "ja", "zh-HK", "sv"]) expect(metadataLanguages).toContain(suggestMetadataLanguage([l]));
  });
});

describe("suggestRatingCountry", () => {
  it.each([
    [["nl-NL"], "NL"],
    [["nl-BE", "nl"], "BE"],
    [["en-GB", "en"], "GB"],
    [["de-AT", "de"], "DE"],
    [["de"], "DE"],
    [["fr-FR"], "FR"],
    [["fr-CA"], "FR"],
    [["fr"], "FR"],
    [["en-AU", "fr-CA"], "US"],
    [["en-US"], "US"],
    [["nl"], "NL"],
    [["en"], "US"],
    [["es-ES", "nl-NL"], "NL"],
    [["ja-JP"], "US"],
    [[], "US"],
  ])("%j → %s", (browser, want) => {
    expect(suggestRatingCountry(browser, countries)).toBe(want);
  });

  it("only suggests offered countries", () => {
    expect(suggestRatingCountry(["nl-BE"], ["NL", "US"])).toBe("NL");
    expect(suggestRatingCountry(["de-DE"], ["NL", "US"])).toBe("US");
  });
});

describe("languageName", () => {
  it("names a language in the UI language", () => {
    expect(languageName("de-DE")).toBe("German (Germany)");
    setLang("nl");
    expect(languageName("de-DE")).toBe("Duits (Duitsland)");
  });
});
