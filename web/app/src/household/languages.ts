// The languages a profile's audio and subtitles can be set to, and a track's language as the
// server stores it. A copy of the admin's list (subtitleLanguageChoices in
// web/admin/src/pages/SubtitleSettings.tsx): two copies of a short list are simpler than a module
// shared between two apps.
import type { Detail } from "@yomiwatch/sdk/api/types";
import { lang } from "../i18n";

/** ISO 639-1 codes, in the order offered. */
export const languageChoices = [
  "nl", "en", "de", "fr", "es", "it", "pt", "sv", "da", "no", "fi", "pl", "cs", "hu", "el", "tr", "ru", "uk", "ar", "he", "ja", "ko", "zh",
];

/** The language's name in the UI language ("Dutch"); the code if unknown. */
export function languageName(code: string): string {
  try {
    return new Intl.DisplayNames([lang()], { type: "language" }).of(code) ?? code;
  } catch {
    return code;
  }
}

// The server's table (subs.ISO1 in internal/subs/names.go): the 2-letter code first, then its
// 3-letter codes (terminologic and bibliographic).
const table = [
  "ar ara", "bg bul", "cs ces cze", "da dan", "de deu ger", "el ell gre", "en eng", "es spa",
  "et est", "fa fas per", "fi fin", "fr fra fre", "he heb", "hi hin", "hr hrv", "hu hun",
  "id ind", "is isl ice", "it ita", "ja jpn", "ko kor", "lt lit", "lv lav", "nl nld dut",
  "no nor", "nb nob", "pl pol", "pt por", "ro ron rum", "ru rus", "sk slk slo", "sl slv",
  "sr srp", "sv swe", "th tha", "tr tur", "uk ukr", "vi vie", "zh zho chi", "ca cat",
];
const iso1Of = new Map(table.flatMap((l) => {
  const codes = l.split(" ");
  return codes.map((c) => [c, codes[0]] as const);
}));

/** The ISO 639-1 code of a track's 2- or 3-letter language code; "" when it has none or it is unknown. */
export function iso1(code: string | undefined): string {
  return iso1Of.get((code ?? "").trim().toLowerCase()) ?? "";
}

/**
 * What to remember for the title: the languages of the picked tracks (ISO 639-1). Audio without a
 * known language is Original (""); no subtitles is "". A subtitle without a known language is
 * played but not remembered: null, nothing is stored.
 */
export function trackChoice(
  d: Pick<Detail, "audio" | "subtitles"> | null | undefined,
  audio: number | null,
  sub: number | null,
): { audioLanguage: string; subtitleLanguage: string } | null {
  const subtitleLanguage = sub === null ? "" : iso1(d?.subtitles?.find((s) => s.index === sub)?.language);
  if (sub !== null && !subtitleLanguage) return null;
  return { audioLanguage: iso1(d?.audio?.find((a) => a.index === audio)?.language), subtitleLanguage };
}
