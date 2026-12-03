// The Yomi mark ("Ribbon Y"), the master from yomi-tv/assets/brand
// (yomi-mark.svg): the right arm runs under the left one with a "fold"
// gradient. The brand spec puts the flat variant below 48 px, but the owner
// chose the fold for the admin sizes too (it stays visible at 24–32 px); the
// favicons stay flat. Decorative (the name "Yomi" is always next to it).
import { createUniqueId } from "solid-js";

export default function Mark(props: { size: number }) {
  // Unique per instance: two marks on one page must not share a gradient id.
  const fold = `yomi-fold-${createUniqueId()}`;
  return (
    <svg
      class="mark"
      viewBox="15.5 7.5 69 74"
      width={(props.size * 69) / 74}
      height={props.size}
      aria-hidden="true"
    >
      <defs>
        <linearGradient id={fold} gradientUnits="userSpaceOnUse" x1="74" y1="18" x2="50" y2="50">
          <stop offset="0" stop-color="#F2B544" />
          <stop offset="0.2" stop-color="#F2B544" />
          <stop offset="0.5" stop-color="#D49530" />
          <stop offset="0.8" stop-color="#7A5016" />
        </linearGradient>
      </defs>
      <g fill="none" stroke-width="21" stroke-linecap="round" stroke-linejoin="round">
        <path d="M74 18 L50 50" stroke={`url(#${fold})`} />
        <path d="M26 18 L48 47.33 A10 10 0 0 1 50 53.33 V71" stroke="#F2B544" />
      </g>
    </svg>
  );
}
