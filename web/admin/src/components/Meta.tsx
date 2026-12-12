// A line of short facts ("2021", "2 h 31 min"; "English", "E-AC-3 5.1"),
// each its own element, set apart by space (the .meta gap) instead of a
// separator character. Empty parts (undefined, null, false, "") are left
// out. With `lead` the first part keeps the text colour and the rest is
// dimmed; without it all parts take the colour around them. Screen readers
// hear a comma between the parts (visually hidden), so the facts don't run
// together.
import { For, type JSX } from "solid-js";
import { t } from "../i18n";

export type MetaPart = JSX.Element | string | undefined | null | false;

export default function Meta(props: { parts: MetaPart[]; lead?: boolean; class?: string }) {
  const parts = () => props.parts.filter((p) => p !== undefined && p !== null && p !== false && p !== "");
  const cls = () => ["meta", props.lead && "meta-lead", props.class].filter(Boolean).join(" ");
  return (
    <span class={cls()}>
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
