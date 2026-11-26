// The profile colours by key (what the API sends) with their hex values; the
// same eight as web/admin/src/colors.ts. The avatar paints them with the
// `avatar-<key>` classes in ui.css (no inline styles), which repeat these hexes.
export const profileColors: Record<string, string> = {
  amber: "#F2B544",
  green: "#7CC8B8",
  blue: "#8FB3F0",
  purple: "#C3A8F0",
  pink: "#F0A8C0",
  coral: "#F29B7E",
  lime: "#B9D77E",
  sand: "#D8C8A4",
};

/** The colour key to paint: `color` itself when known, else amber. */
export function colorKey(color: string): string {
  return color in profileColors ? color : "amber";
}
