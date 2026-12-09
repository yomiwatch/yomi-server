// The result of a subtitle search, next to where it was started: what was
// found, that everything was there already, or why nothing was found. It
// stays until it is closed or another action starts.
import { Show } from "solid-js";
import { t } from "../i18n";
import type { SubtitleResult } from "../subtitleResult";
import Icon from "./Icon";

export default function SubtitleResultLine(props: { result?: SubtitleResult; onClose(): void; class?: string }) {
  return (
    <Show when={props.result}>
      {(r) => (
        <div class={props.class ? `sub-result ${props.class}` : "sub-result"} data-tone={r().tone} role="status">
          <Icon name={r().tone === "ok" ? "checkCircle" : "search"} size={18} class="sub-result-icon" />
          <span class="sub-result-text">{r().text}</span>
          <button type="button" class="sub-result-close" aria-label={t("common.close")} onClick={() => props.onClose()}>
            <Icon name="close" size={16} />
          </button>
        </div>
      )}
    </Show>
  );
}
