import type { JSX } from "solid-js";
import { BASE, useAppLocation } from "../appPath";

interface Props {
  /** Router path, without the base: "/movies". */
  href: string;
  /** Active only on exactly this path, not below it. */
  end?: boolean;
  class?: string;
  children: JSX.Element;
}

/**
 * A link that knows when it is the current page. The router's own <A> compares its
 * target without the base to the location with it, so under a base it is never active.
 * The router's click handler still makes this a client-side navigation.
 */
export function NavLink(props: Props): JSX.Element {
  const location = useAppLocation();
  const path = () => props.href.replace(/\/+$/, "") || "/";
  const here = () => location.pathname.replace(/\/+$/, "").toLowerCase() || "/";
  const exact = () => here() === path().toLowerCase();
  const active = () => exact() || (!props.end && here().startsWith(path().toLowerCase() + "/"));
  return (
    <a
      href={BASE + (props.href === "/" ? "" : props.href)}
      class={props.class}
      classList={{ active: active() }}
      aria-current={exact() ? "page" : undefined}
    >
      {props.children}
    </a>
  );
}
