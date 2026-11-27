// The Yomi mark (yomi-tv/assets/brand/yomi-mark.svg) as a component. Presentation
// attributes only: the CSP forbids inline styles.
import type { JSX } from "solid-js";

export function Mark(props: { class?: string }): JSX.Element {
  return (
    <svg class={props.class} viewBox="15.5 7.5 69 74" aria-hidden="true">
      <defs>
        <linearGradient id="yomi-fold" gradientUnits="userSpaceOnUse" x1="74" y1="18" x2="50" y2="50">
          <stop offset="0" stop-color="#F2B544" />
          <stop offset="0.55" stop-color="#D8982F" />
          <stop offset="1" stop-color="#8C5F1B" />
        </linearGradient>
      </defs>
      <g fill="none" stroke-width="21" stroke-linecap="round" stroke-linejoin="round">
        <path d="M74 18 L50 50" stroke="url(#yomi-fold)" />
        <path d="M26 18 L48 47.33 A10 10 0 0 1 50 53.33 V71" stroke="#F2B544" />
      </g>
    </svg>
  );
}
