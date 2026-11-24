// Metadata languages and rating countries: the list the admin screen offers
// and the suggestions for the first start, from the browser's languages.
import { lang, type Lang } from "./i18n";

/** The admin screen's languages, each named in itself. */
export const uiLanguages: { value: Lang; key: string }[] = [
  { value: "en", key: "account.languageEnglish" },
  { value: "nl", key: "account.languageDutch" },
];

/**
 * The metadata languages offered: common TMDB languages (the server takes
 * any "xx-YY"). Per language the first entry is the one a browser language
 * without a matching region gets ("nl" → nl-NL).
 */
export const metadataLanguages = [
  "nl-NL", "nl-BE", "en-US", "en-GB", "de-DE", "fr-FR", "es-ES", "es-MX", "it-IT", "pt-PT", "pt-BR",
  "sv-SE", "da-DK", "no-NO", "fi-FI", "pl-PL", "cs-CZ", "hu-HU", "el-GR", "tr-TR", "ru-RU", "uk-UA",
  "ja-JP", "ko-KR", "zh-CN", "zh-TW",
];

/** The metadata language when the browser's languages give none. */
export const fallbackMetadataLanguage = "en-US";

// Browser languages that TMDB files under another code.
const languageAliases: Record<string, string> = { nb: "no", nn: "no" };

// Rating countries for a browser language whose region has no rating system.
const languageCountries: Record<string, string> = { nl: "NL", de: "DE", fr: "FR", en: "US" };

/** The browser's languages, most preferred first. */
export function browserLanguages(): readonly string[] {
  if (typeof navigator === "undefined") return [];
  if (navigator.languages?.length) return navigator.languages;
  return navigator.language ? [navigator.language] : [];
}

/** Splits "de-at" into ["de", "AT"] (region "" when there is none). */
function parts(tag: string): [string, string] {
  const [l = "", r = ""] = tag.trim().split(/[-_]/);
  const base = l.toLowerCase();
  return [languageAliases[base] ?? base, /^[a-z]{2}$/i.test(r) ? r.toUpperCase() : ""];
}

/**
 * The metadata language for the browser's languages: for the first one
 * that matches, its exact code when offered ("de-DE"), else the first
 * offered entry of its language ("de-AT" → "de-DE"); else en-US.
 */
export function suggestMetadataLanguage(browser: readonly string[]): string {
  for (const tag of browser) {
    const [base, region] = parts(tag);
    const exact = `${base}-${region}`;
    if (region && metadataLanguages.includes(exact)) return exact;
    const same = metadataLanguages.find((l) => l.startsWith(`${base}-`));
    if (same) return same;
  }
  return fallbackMetadataLanguage;
}

/**
 * The rating country for the browser's languages, one of `countries`: for
 * the first one that matches, its region when it has a rating system
 * ("nl-BE" → BE), else its language's country ("de-AT" → DE, "fr-CA" → FR,
 * "en-AU" → US, "nl" → NL); else US.
 */
export function suggestRatingCountry(browser: readonly string[], countries: readonly string[]): string {
  for (const tag of browser) {
    const [base, region] = parts(tag);
    if (region && countries.includes(region)) return region;
    const c = languageCountries[base];
    if (c && countries.includes(c)) return c;
  }
  return "US";
}

/** The name of a metadata language ("German (Germany)") in the UI language, or the code. */
export function languageName(code: string): string {
  try {
    return new Intl.DisplayNames([lang()], { type: "language", languageDisplay: "standard" }).of(code) ?? code;
  } catch {
    return code;
  }
}

/** The metadata language options, by name; `current` is added when not in the list. */
export function metadataLanguageOptions(current: string): { value: string; label: string }[] {
  const codes = [...metadataLanguages];
  if (current && !codes.includes(current)) codes.push(current);
  const collator = new Intl.Collator(lang());
  return codes.map((c) => ({ value: c, label: languageName(c) })).sort((a, b) => collator.compare(a.label, b.label));
}
