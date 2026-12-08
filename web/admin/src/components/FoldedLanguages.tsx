// The other (not wanted) subtitle languages of a row, after the wanted chips:
// as many chips as fit in `room`, the rest folded behind a "+N" button that
// shows them, and a "Show fewer" button that folds them again.
import { createSignal, For, Show } from "solid-js";
import { t } from "../i18n";

/** At most this many language chips in a row, wanted ones included. */
export const MAX_CHIPS = 3;

export interface FoldedLanguagesProps {
  /** The labels of the other languages, in order. */
  languages: string[];
  /** How many of them fit before folding. */
  room: number;
}

export default function FoldedLanguages(props: FoldedLanguagesProps) {
  const [expanded, setExpanded] = createSignal(false);
  const hidden = () => props.languages.slice(props.room);
  const shown = () => (expanded() ? props.languages : props.languages.slice(0, props.room));
  const also = () => t("sub.moreTitle", { languages: hidden().join(", ") });
  return (
    <>
      <For each={shown()}>{(l) => <span class="media-lang">{l}</span>}</For>
      <Show when={hidden().length > 0}>
        <button
          type="button"
          class="media-lang media-lang-more"
          aria-expanded={expanded()}
          title={expanded() ? undefined : also()}
          aria-label={expanded() ? t("sub.showFewer") : also()}
          onClick={() => setExpanded(!expanded())}
        >
          {expanded() ? t("sub.showFewer") : t("sub.more", { n: hidden().length })}
        </button>
      </Show>
    </>
  );
}
