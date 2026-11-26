import { splitProps, type JSX } from "solid-js";

type Props = JSX.ButtonHTMLAttributes<HTMLButtonElement> & { variant?: "primary" | "quiet" | "outline" | "danger" };

export function Button(props: Props): JSX.Element {
  const [own, rest] = splitProps(props, ["variant", "class"]);
  return <button type="button" {...rest} class={`btn btn-${own.variant ?? "primary"} ${own.class ?? ""}`} />;
}
