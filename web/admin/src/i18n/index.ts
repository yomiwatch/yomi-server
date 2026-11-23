// Translations. en.json is the source catalog, nl.json the Dutch one; both
// are flat maps of dotted keys. A unit test keeps them in step and checks
// that every API error code has an `errors.<code>` entry.
import { createSignal, type JSX } from "solid-js";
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

/** Whether `key` has a translation (in the current language or English). */
export function hasKey(key: string): boolean {
  return lookup(key) !== undefined;
}

/**
 * Translates `key`, filling `{name}` placeholders from `params`. With a
 * numeric `params.count` it uses the plural keys `key.one` / `key.other`
 * (by the language's plural rules) when they exist, and is written with the
 * language's digit grouping. Unknown keys come back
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
  return text.replace(/\{(\w+)\}/g, (m, name: string) => {
    if (!(name in params)) return m;
    const v = params[name];
    // Counts get the language's digit grouping ("1,204" / "1.204").
    return name === "count" && typeof v === "number" ? new Intl.NumberFormat(lang()).format(v) : String(v);
  });
}

/**
 * Translates `key` and puts elements in its `{name}` placeholders (e.g. a
 * <strong> name or a <code> command), returning text and elements in order
 * for use as JSX children. Placeholders not in `parts` stay as written.
 */
export function tParts(key: string, parts: Record<string, JSX.Element>): JSX.Element[] {
  const text = t(key);
  const out: JSX.Element[] = [];
  let last = 0;
  for (const m of text.matchAll(/\{(\w+)\}/g)) {
    if (!(m[1] in parts)) continue;
    if (m.index > last) out.push(text.slice(last, m.index));
    out.push(parts[m[1]]);
    last = m.index + m[0].length;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}

/** The translated text for an API error, else the server's (English) message. */
export function errorText(err: ApiError): string {
  return catalogs[lang()][`errors.${err.code}`] ?? catalogs.en[`errors.${err.code}`] ?? err.message;
}
