// The subtitle rows of a file: language with its source (embedded, separate
// file, downloaded, corrected) and the status next to it (synced, +2.4 s /
// not checked / rejected / why a search found nothing). A downloaded or
// corrected subtitle has a "Try another" button while subtitles are on.
import { createSignal, For, Show } from "solid-js";
import type { TitleFile } from "../api/types";
import { t } from "../i18n";
import type { SubtitleActions } from "../subtitleActions";
import { subtitleRows } from "../subtitleFormat";
import Button from "./Button";

/** More rows than this are folded behind a "Show all" button. */
const FOLDED_ROWS = 3;

export interface SubtitleListProps {
  file: TitleFile;
  /** The wanted languages, to explain the ones without a subtitle. */
  wanted: string[];
  /** Also list the embedded tracks (the movie file card does; the episode panel shows them in its facts). */
  embedded: boolean;
  actions?: SubtitleActions;
  busy?: boolean;
  /** Render nothing (instead of "None") when there are no rows. */
  quiet?: boolean;
}

export default function SubtitleList(props: SubtitleListProps) {
  const rows = () => subtitleRows(props.file, props.wanted, props.embedded);
  const [expanded, setExpanded] = createSignal(false);
  const folds = () => rows().length > FOLDED_ROWS;
  const visible = () => (folds() && !expanded() ? rows().slice(0, FOLDED_ROWS) : rows());
  return (
    <Show when={rows().length > 0} fallback={!props.quiet && <p class="title-tracks-none">{t("title.none")}</p>}>
      <ul class="title-tracks title-subs">
        <For each={visible()}>
          {(r) => (
            <li class="title-sub" data-tone={r.tone}>
              <span class="title-track-name">
                {r.language}
                <Show when={r.default}>
                  <span class="title-tag">{t("title.default")}</span>
                </Show>
                <Show when={r.forced}>
                  <span class="title-tag">{t("title.forced")}</span>
                </Show>
                <Show when={r.source}>
                  <span class="title-sub-source">{r.source}</span>
                </Show>
              </span>
              <span class="title-track-detail title-sub-status">{r.detail}</span>
              <Show when={r.location}>
                <span class="title-sub-location">{r.location}</span>
              </Show>
              <Show when={r.rejectId !== undefined && props.actions}>
                {(actions) => (
                  <button
                    type="button"
                    class="title-sub-btn"
                    disabled={props.busy}
                    aria-label={t("sub.tryAnotherFor", { language: r.language })}
                    onClick={() => actions().reject(r.rejectId!)}
                  >
                    {t("sub.tryAnother")}
                  </button>
                )}
              </Show>
            </li>
          )}
        </For>
      </ul>
      <Show when={folds()}>
        <Button variant="ghost" size="sm" class="title-subs-toggle" aria-expanded={expanded()} onClick={() => setExpanded(!expanded())}>
          {expanded() ? t("sub.showFewer") : t("sub.showAll", { n: rows().length })}
        </Button>
      </Show>
    </Show>
  );
}
