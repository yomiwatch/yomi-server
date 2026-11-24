import { afterEach, describe, expect, it, vi } from "vitest";
import en from "./en.json";
import nl from "./nl.json";
import { apiCodes } from "./codes.generated";
import { errorText, setLang, t } from "./index";
import { ApiError } from "../api/client";

const enKeys = Object.keys(en as Record<string, string>);
const nlKeys = Object.keys(nl as Record<string, string>);

afterEach(() => setLang("en"));

describe("catalogs", () => {
  it("has every English key in Dutch", () => {
    expect(enKeys.filter((k) => !(k in nl))).toEqual([]);
  });

  it("has every Dutch key in English", () => {
    expect(nlKeys.filter((k) => !(k in en))).toEqual([]);
  });

  it("knows the API codes", () => {
    expect(apiCodes.length).toBeGreaterThan(50);
    expect(apiCodes).toContain("invalid_credentials");
  });

  it("translates every API error code in both languages", () => {
    const missing = apiCodes.flatMap((code) => [
      ...(`errors.${code}` in en ? [] : [`en errors.${code}`]),
      ...(`errors.${code}` in nl ? [] : [`nl errors.${code}`]),
    ]);
    expect(missing).toEqual([]);
  });

  it("calls an age rating a leeftijdskeuring in Dutch, everywhere", () => {
    const nlText = nl as Record<string, string>;
    expect(nlKeys.filter((k) => /classificatie/i.test(nlText[k]))).toEqual([]);
    expect(nlText["settings.ratingCountry"]).toBe("Leeftijdskeuring");
  });

  it("names Discard in the Dutch save bar for what it does", () => {
    expect((nl as Record<string, string>)["settings.discard"]).toBe("Ongedaan maken");
  });

  it("uses the same placeholders in both languages", () => {
    const names = (s: string) => [...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort();
    const mismatched = enKeys.filter(
      (k) => JSON.stringify(names((en as Record<string, string>)[k])) !== JSON.stringify(names((nl as Record<string, string>)[k] ?? "")),
    );
    expect(mismatched).toEqual([]);
  });
});

describe("t", () => {
  it("fills placeholders", () => {
    expect(t("codeInput.char", { n: 3 })).toBe("Character 3 of 6");
  });

  it("chooses the plural form by count", () => {
    expect(t("common.devices", { count: 1 })).toBe("1 device");
    expect(t("common.devices", { count: 4 })).toBe("4 devices");
    setLang("nl");
    expect(t("common.devices", { count: 1 })).toBe("1 apparaat");
    expect(t("common.devices", { count: 0 })).toBe("0 apparaten");
  });

  it("follows the language", () => {
    setLang("nl");
    expect(t("common.cancel")).toBe("Annuleren");
    setLang("en");
    expect(t("common.cancel")).toBe("Cancel");
  });

  it("returns the key for an unknown key and warns", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    expect(t("no.such.key")).toBe("no.such.key");
    expect(warn).toHaveBeenCalledWith(expect.stringContaining("no.such.key"));
    warn.mockRestore();
  });
});

describe("errorText", () => {
  it("translates a known code", () => {
    setLang("nl");
    expect(errorText(new ApiError(401, "invalid_credentials", "wrong username or password"))).toBe(
      "Gebruikersnaam of wachtwoord klopt niet.",
    );
  });

  it("falls back to the server's message for an unknown code", () => {
    expect(errorText(new ApiError(400, "brand_new_code", "Something new went wrong"))).toBe(
      "Something new went wrong",
    );
  });
});

// Every non-test source file under src, as text (Vite inlines them).
const sources = Object.entries(
  import.meta.glob<string>(["../**/*.ts", "../**/*.tsx", "!../**/*.test.ts", "!../**/*.test.tsx"], {
    query: "?raw",
    import: "default",
    eager: true,
  }),
);

describe("keys used in the source", () => {
  it("exist in en.json", () => {
    expect(sources.length).toBeGreaterThan(10);
    const used = sources.flatMap(([file, text]) =>
      [...text.matchAll(/\bt\(\s*"([^"]+)"/g)].map((m) => ({ file, key: m[1] })),
    );
    expect(used.length).toBeGreaterThan(5);
    const missing = used.filter(({ key }) => !(key in en) && !(`${key}.other` in en));
    expect(missing).toEqual([]);
  });
});
