// The text for a failed call to Yomi Connect (status.connect.lastError),
// on the overview ("overview") or the settings page ("settings"). A wrong
// clock ("clock_wrong") says how far off it is and which way.
import type { StatusConnect } from "./api/types";
import { hasKey, t } from "./i18n";

type Scope = "overview" | "settings";

/** How far a clock is off, in words: minutes, then hours, then days. */
function amount(seconds: number): string {
  const s = Math.abs(seconds);
  const minutes = Math.round(s / 60);
  if (minutes < 120) return t("clock.minutes", { count: Math.max(1, minutes) });
  const hours = Math.round(s / 3600);
  if (hours < 48) return t("clock.hours", { count: hours });
  return t("clock.days", { count: Math.round(s / 86400) });
}

export function connectErrorText(scope: Scope, c: Pick<StatusConnect, "lastError" | "clockOffsetSeconds">): string {
  const key = `${scope}.connectError.${c.lastError}`;
  if (c.lastError === "clock_wrong" && typeof c.clockOffsetSeconds === "number") {
    return t(`${key}.${c.clockOffsetSeconds > 0 ? "ahead" : "behind"}`, { amount: amount(c.clockOffsetSeconds) });
  }
  return hasKey(key) ? t(key) : t(`${scope}.connectError.other`);
}
