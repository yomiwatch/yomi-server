// The languages a profile's audio and subtitles can be set to, and what a track pick stores. The
// list is a copy of the admin's (subtitleLanguageChoices in web/admin/src/pages/settings/Subtitles.tsx):
// two copies of a short list are simpler than a module shared between two apps.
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

/** Codes that say nothing about the language: such a track counts as untagged. */
const untagged = new Set(["", "und", "mul", "zxx", "mis"]);

/** A track's language code as the server takes it (trimmed, lower case); "" when untagged. */
function trackLanguage(code: string | undefined): string {
  const c = (code ?? "").trim().toLowerCase();
  return untagged.has(c) ? "" : c;
}

/**
 * What to remember for the title: the language codes of the picked tracks, 2 or 3 letters as the
 * file has them (the server normalizes them). Untagged audio is Original (""); no subtitles is "".
 * An untagged subtitle can't be remembered: null, nothing is stored.
 */
export function trackChoice(
  d: Pick<Detail, "audio" | "subtitles"> | null | undefined,
  audio: number | null,
  sub: number | null,
): { audioLanguage: string; subtitleLanguage: string } | null {
  const subtitleLanguage = sub === null ? "" : trackLanguage(d?.subtitles?.find((s) => s.index === sub)?.language);
  if (sub !== null && !subtitleLanguage) return null;
  return { audioLanguage: trackLanguage(d?.audio?.find((a) => a.index === audio)?.language), subtitleLanguage };
}
