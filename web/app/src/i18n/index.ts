// The web app's translations: en.json is the source catalog, nl.json the
// Dutch one. The logic lives in core/i18n/translate.ts, shared with the TV.
import { createI18n } from "@yomiwatch/sdk/i18n/translate";
import en from "./en.json";
import nl from "./nl.json";

export const { lang, t, hasKey, errorText } = createI18n({ en, nl });

if (typeof document !== "undefined") document.documentElement.lang = lang();
