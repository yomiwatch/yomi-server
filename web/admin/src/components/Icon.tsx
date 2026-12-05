// Inline SVG icons from the canvas. They use currentColor, so set the colour
// with CSS `color`. Decorative by default (aria-hidden); pass `label` when the
// icon is the only content that says what something is.
import { Show, type JSX } from "solid-js";

export type IconName =
  | "overview"
  | "folder"
  | "profiles"
  | "tv"
  | "sliders"
  | "check"
  | "chevronRight"
  | "chevronDown"
  | "close"
  | "lock"
  | "refresh"
  | "menu"
  | "alert"
  | "film"
  | "series"
  | "more"
  | "checkCircle"
  | "key"
  | "qr"
  | "search"
  | "list"
  | "grid";

// Stroke icons draw with currentColor strokes.
const paths: Record<IconName, () => JSX.Element> = {
  overview: () => (
    <>
      <rect x="3" y="3" width="7" height="9" rx="1.5" />
      <rect x="14" y="3" width="7" height="5" rx="1.5" />
      <rect x="14" y="12" width="7" height="9" rx="1.5" />
      <rect x="3" y="16" width="7" height="5" rx="1.5" />
    </>
  ),
  folder: () => <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />,
  profiles: () => (
    <>
      <circle cx="9" cy="8" r="3.5" />
      <path d="M2.5 20a6.5 6.5 0 0 1 13 0" />
      <circle cx="17.5" cy="9" r="2.5" />
      <path d="M16 14.5a5 5 0 0 1 6 5" />
    </>
  ),
  tv: () => (
    <>
      <rect x="2" y="4" width="20" height="13" rx="2" />
      <path d="M8 21h8M12 17v4" />
    </>
  ),
  sliders: () => (
    <>
      <path d="M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12" />
      <circle cx="16" cy="6" r="2" />
      <circle cx="10" cy="12" r="2" />
      <circle cx="18" cy="18" r="2" />
    </>
  ),
  check: () => <path d="M5 12l5 5 9-10" />,
  chevronRight: () => <path d="M9 6l6 6-6 6" />,
  chevronDown: () => <path d="M6 9l6 6 6-6" />,
  close: () => <path d="M6 6l12 12M18 6L6 18" />,
  lock: () => (
    <>
      <rect x="5" y="11" width="14" height="10" rx="2" />
      <path d="M8 11V8a4 4 0 0 1 8 0v3" />
    </>
  ),
  refresh: () => <path d="M20 11a8 8 0 0 0-14.3-4.9L4 8M4 4v4h4M4 13a8 8 0 0 0 14.3 4.9L20 16M20 20v-4h-4" />,
  menu: () => <path d="M4 7h16M4 12h16M4 17h16" />,
  alert: () => (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 7v6M12 16.5v.5" />
    </>
  ),
  film: () => (
    <>
      <rect x="3" y="4" width="18" height="16" rx="2" />
      <path d="M7 4v16M17 4v16M3 9h4M3 15h4M17 9h4M17 15h4" />
    </>
  ),
  series: () => (
    <>
      <rect x="2" y="5" width="20" height="13" rx="2" />
      <path d="M8 21h8M8 2l4 3 4-3" />
    </>
  ),
  more: () => (
    <>
      <circle cx="5" cy="12" r="1" />
      <circle cx="12" cy="12" r="1" />
      <circle cx="19" cy="12" r="1" />
    </>
  ),
  key: () => (
    <>
      <circle cx="8" cy="15" r="4.5" />
      <path d="M11.2 11.8L20 3M16 7l3 3M14 9l2 2" />
    </>
  ),
  qr: () => (
    <>
      <rect x="3" y="3" width="7" height="7" rx="1" />
      <rect x="14" y="3" width="7" height="7" rx="1" />
      <rect x="3" y="14" width="7" height="7" rx="1" />
      <path d="M14 14h3v3M21 14v.5M14 21h3M21 18v3h-2" />
    </>
  ),
  search: () => (
    <>
      <circle cx="11" cy="11" r="7" />
      <path d="M20 20l-3.5-3.5" />
    </>
  ),
  list: () => (
    <>
      <path d="M8 6h13M8 12h13M8 18h13" />
      <rect x="3" y="4.5" width="2.5" height="3" rx="0.5" />
      <rect x="3" y="10.5" width="2.5" height="3" rx="0.5" />
      <rect x="3" y="16.5" width="2.5" height="3" rx="0.5" />
    </>
  ),
  grid: () => (
    <>
      <rect x="3" y="3" width="7" height="9" rx="1.5" />
      <rect x="14" y="3" width="7" height="9" rx="1.5" />
      <rect x="3" y="15" width="7" height="6" rx="1.5" />
      <rect x="14" y="15" width="7" height="6" rx="1.5" />
    </>
  ),
  checkCircle: () => (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M8 12l3 3 5-6" />
    </>
  ),
};

export interface IconProps {
  name: IconName;
  /** Width and height in px (default 20). */
  size?: number;
  /** Stroke width (default 2). */
  strokeWidth?: number;
  /** Accessible name; without it the icon is hidden from assistive tech. */
  label?: string;
  class?: string;
}

export default function Icon(props: IconProps) {
  return (
    <svg
      class={props.class ? `icon ${props.class}` : "icon"}
      width={props.size ?? 20}
      height={props.size ?? 20}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width={props.strokeWidth ?? 2}
      stroke-linecap="round"
      stroke-linejoin="round"
      role={props.label ? "img" : undefined}
      aria-label={props.label}
      aria-hidden={props.label ? undefined : "true"}
    >
      <Show when={props.label}>
        <title>{props.label}</title>
      </Show>
      {paths[props.name]()}
    </svg>
  );
}
