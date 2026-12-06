// A wanted subtitle language with its state: a green check when the played
// file has an embedded or synced subtitle (a series: every episode), amber
// while files are still to be checked, muted when only some episodes have
// one or none does. A series shows how many episodes have one ("NL 14/16").
// The state is also in text for screen readers.
import { Show } from "solid-js";
import type { SubtitleCoverage, SubtitleState } from "../api/types";
import { stateText } from "../subtitleFormat";
import { languageShort } from "../titleFormat";
import Icon from "./Icon";

export default function SubtitleChip(props: { language: string; state: SubtitleState; coverage?: SubtitleCoverage }) {
  const counts = () => (props.coverage && props.coverage.total > 0 ? `${props.coverage.ok}/${props.coverage.total}` : "");
  return (
    <span class={`media-lang media-lang-${props.state}`} title={stateText(props.state)}>
      <Show when={props.state === "ok"}>
        <Icon name="check" size={12} strokeWidth={3} />
      </Show>
      {languageShort(props.language)}
      <Show when={counts()}>
        <span class="media-lang-count">{counts()}</span>
      </Show>
      <span class="sr-only"> ({stateText(props.state)})</span>
    </span>
  );
}
