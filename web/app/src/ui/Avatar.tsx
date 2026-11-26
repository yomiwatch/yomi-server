import type { JSX } from "solid-js";
import { colorKey } from "./profileColors";

/** The first letter of `name` on the profile colour `color` (a colour key). */
export function Avatar(props: { name: string; color: string; size: "s" | "m" | "l" }): JSX.Element {
  return (
    <span class={`avatar avatar-${props.size} avatar-${colorKey(props.color)}`} aria-hidden="true">
      {Array.from(props.name.trim())[0]?.toUpperCase() ?? ""}
    </span>
  );
}
