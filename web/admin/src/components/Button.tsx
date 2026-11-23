// A button in the canvas style. `variant`: primary (amber, dark text),
// secondary (bordered), danger (red text) or ghost (plain text). `size` sm
// is the small row button (radius 8). `busy` shows a spinner, sets aria-busy
// and aria-disabled and swallows clicks (also a form submit), so it cannot be
// triggered twice. It deliberately does not set `disabled` while busy: that
// would drop the focus to <body> and break a dialog's focus trap and Escape.
// The `disabled` prop does disable it for real.
import { splitProps, type JSX } from "solid-js";
import Spinner from "./Spinner";

export type ButtonVariant = "primary" | "secondary" | "danger" | "ghost";

export interface ButtonProps extends JSX.ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  size?: "sm" | "md";
  busy?: boolean;
  onClick?: (e: MouseEvent & { currentTarget: HTMLButtonElement }) => void;
}

export default function Button(props: ButtonProps) {
  const [local, rest] = splitProps(props, ["variant", "size", "busy", "class", "type", "disabled", "onClick", "children"]);
  const classes = () =>
    ["btn", `btn-${local.variant ?? "secondary"}`, local.size === "sm" ? "btn-sm" : "", local.class ?? ""]
      .filter(Boolean)
      .join(" ");
  return (
    <button
      {...rest}
      type={local.type ?? "button"}
      class={classes()}
      disabled={local.disabled}
      aria-busy={local.busy ? "true" : undefined}
      aria-disabled={local.busy ? "true" : undefined}
      onClick={(e) => {
        if (local.busy) {
          e.preventDefault();
          return;
        }
        if (local.disabled) return;
        local.onClick?.(e);
      }}
    >
      {local.busy && <Spinner size={16} />}
      {local.children}
    </button>
  );
}
