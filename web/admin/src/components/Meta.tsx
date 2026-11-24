// A line of short facts ("38 series", "1,204 episodes"; "4K", "HDR10"), each
// its own element, set apart by space (the .meta gap) instead of a separator
// character. Empty parts (undefined, false, "") are left out. Screen
// readers hear a comma between the parts (visually hidden), so the facts
// don't run together.
import { For, type JSX } from "solid-js";
import { t } from "../i18n";

export type MetaPart = JSX.Element | string | undefined | null | false;

export default function Meta(props: { parts: MetaPart[]; class?: string }) {
  const parts = () => props.parts.filter((p) => p !== undefined && p !== null && p !== false && p !== "");
  return (
    <span class={props.class ? `meta ${props.class}` : "meta"}>
      <For each={parts()}>
        {(p, i) => (
          <span class="meta-item">
            {p}
            {i() < parts().length - 1 && <span class="sr-only">{t("common.listSeparator")}</span>}
          </span>
        )}
      </For>
    </span>
  );
}
