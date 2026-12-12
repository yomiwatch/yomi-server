// A small label for a flag ("New", "Forced", "4K"): plain text, so screen readers read it.
import { splitProps, type JSX } from "solid-js";

type Props = JSX.HTMLAttributes<HTMLSpanElement> & {
  /** "accent": filled in the accent colour ("New"); "outline" (default): a grey border. */
  variant?: "accent" | "outline";
};

export function Badge(props: Props): JSX.Element {
  const [own, rest] = splitProps(props, ["variant", "class"]);
  return <span {...rest} class={`badge badge-${own.variant ?? "outline"}${own.class ? ` ${own.class}` : ""}`} />;
}
