// The profile colours: the keys the API knows and their hex values, in the
// order of the colour picker. Translated names are `colors.<key>`.
import type { ProfileColor } from "./api/types";

export type ColorKey = ProfileColor;

export const profileColors: { key: ColorKey; hex: string }[] = [
  { key: "amber", hex: "#F2B544" },
  { key: "green", hex: "#7CC8B8" },
  { key: "blue", hex: "#8FB3F0" },
  { key: "purple", hex: "#C3A8F0" },
  { key: "pink", hex: "#F0A8C0" },
  { key: "coral", hex: "#F29B7E" },
  { key: "lime", hex: "#B9D77E" },
  { key: "sand", hex: "#D8C8A4" },
];

/** The hex value of a colour key (amber for an unknown key). */
export function colorHex(key: string): string {
  return (profileColors.find((c) => c.key === key) ?? profileColors[0]).hex;
}

/** The first colour none of `used` has, else amber. */
export function firstFreeColor(used: Iterable<string>): ColorKey {
  const taken = new Set(used);
  return (profileColors.find((c) => !taken.has(c.key)) ?? profileColors[0]).key;
}
