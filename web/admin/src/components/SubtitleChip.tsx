// A wanted subtitle language with its state: a green check when the played
// file has an embedded or synced subtitle, amber while only unchecked files
// exist, grey without. The state is also in text for screen readers.
import { Show } from "solid-js";
import type { SubtitleState } from "../api/types";
import { stateText } from "../subtitleFormat";
import { languageShort } from "../titleFormat";
import Icon from "./Icon";

export default function SubtitleChip(props: { language: string; state: SubtitleState }) {
  return (
    <span class={`media-lang media-lang-${props.state}`} title={stateText(props.state)}>
      <Show when={props.state === "ok"}>
        <Icon name="check" size={12} strokeWidth={3} />
      </Show>
      {languageShort(props.language)}
      <span class="sr-only"> ({stateText(props.state)})</span>
    </span>
  );
}
