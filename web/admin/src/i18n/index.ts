// Translations. en.json is the source catalog, nl.json the Dutch one; both
// are flat maps of dotted keys. A unit test keeps them in step and checks
// that every API error code has an `errors.<code>` entry.
import { createSignal } from "solid-js";
import type { ApiError } from "../api/client";
import en from "./en.json";
import nl from "./nl.json";

export type Lang = "en" | "nl";

const catalogs: Record<Lang, Record<string, string>> = { en, nl };
const storageKey = "yomi.lang";

/** The language from localStorage["yomi.lang"], else from the browser. */
export function detectLang(): Lang {
  try {
    const saved = localStorage.getItem(storageKey);
    if (saved === "en" || saved === "nl") return saved;
  } catch {
    // Storage blocked: fall through to the browser language.
  }
  return typeof navigator !== "undefined" && navigator.language?.toLowerCase().startsWith("nl") ? "nl" : "en";
}

const [langSignal, setLangSignal] = createSignal<Lang>(detectLang());
if (typeof document !== "undefined") document.documentElement.lang = langSignal();

/** The current UI language (reactive). */
export const lang = langSignal;

/** Switches the UI language and remembers the choice. */
export function setLang(l: Lang): void {
  setLangSignal(l);
  try {
    localStorage.setItem(storageKey, l);
  } catch {
    // Not remembered; the switch still applies to this page.
  }
  document.documentElement.lang = l;
}

function lookup(key: string): string | undefined {
  return catalogs[lang()][key] ?? catalogs.en[key];
}

/**
 * Translates `key`, filling `{name}` placeholders from `params`. With a
 * numeric `params.count` it uses the plural keys `key.one` / `key.other`
 * (by the language's plural rules) when they exist. Unknown keys come back
 * as the key itself, so a gap is visible rather than blank.
 */
export function t(key: string, params?: Record<string, string | number>): string {
  let text: string | undefined;
  const count = params?.count;
  if (typeof count === "number") {
    const form = new Intl.PluralRules(lang()).select(count);
    text = lookup(`${key}.${form}`) ?? lookup(`${key}.other`);
  }
  text ??= lookup(key);
  if (text === undefined) {
    if (import.meta.env.DEV) console.warn(`i18n: missing key "${key}"`);
    return key;
  }
  if (!params) return text;
  return text.replace(/\{(\w+)\}/g, (m, name: string) => (name in params ? String(params[name]) : m));
}

/** The translated text for an API error, else the server's (English) message. */
export function errorText(err: ApiError): string {
  return catalogs[lang()][`errors.${err.code}`] ?? catalogs.en[`errors.${err.code}`] ?? err.message;
}
