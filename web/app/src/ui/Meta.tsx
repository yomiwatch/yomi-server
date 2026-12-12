// Facts side by side ("Movie  2019"): no separator glyph, the spacing is in CSS. The lead part has
// the normal text colour, the others are dimmed. A hidden comma between the parts keeps them
// apart for screen readers.
import { For, Show, type JSX } from "solid-js";

/** A part: text or an element (a Badge). Empty parts ("", false, null, undefined) are left out. */
export type MetaPart = JSX.Element;

export function Meta(props: {
  parts: MetaPart[];
  /** Which part stands out: the first (default), the last (a title after its code) or none. */
  lead?: "first" | "last" | "none";
  class?: string;
}): JSX.Element {
  const shown = () => props.parts.filter((p) => p !== "" && p !== false && p !== null && p !== undefined);
  const isLead = (i: number) => {
    const lead = props.lead ?? "first";
    return lead === "first" ? i === 0 : lead === "last" ? i === shown().length - 1 : false;
  };
  return (
    <span class={props.class ? `meta ${props.class}` : "meta"}>
      <For each={shown()}>
        {(part, i) => (
          <>
            <Show when={i() > 0}>
              <span class="sr-only">, </span>
            </Show>
            <span class="meta-part" classList={{ "meta-lead": isLead(i()) }}>
              {part}
            </span>
          </>
        )}
      </For>
    </span>
  );
}
