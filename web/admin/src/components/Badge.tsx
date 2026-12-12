// A small label for an attribute or flag of what it stands next to ("4K",
// "HDR10", "Forced", "Default"): outlined, or filled in the accent colour
// for something that should catch the eye ("New"). Plain text for screen
// readers; put it in a Meta to keep it apart from the text before it.
import type { JSX } from "solid-js";

export default function Badge(props: { children: JSX.Element; accent?: boolean; class?: string }) {
  const cls = () => ["badge", props.accent && "badge-accent", props.class].filter(Boolean).join(" ");
  return <span class={cls()}>{props.children}</span>;
}
