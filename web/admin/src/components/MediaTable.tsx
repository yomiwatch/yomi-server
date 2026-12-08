// The list view of the media page: a card with a table, a row per title with
// its poster, quality, subtitle languages, age rating, when it was added and
// the ⋯ menu. Movies and series differ in their columns (quality and
// subtitles, or the season and episode counts).
import { A } from "@solidjs/router";
import { createSignal, For, Show } from "solid-js";
import type { BrowseItem } from "../api/types";
import { serverNow } from "../clock";
import { t } from "../i18n";
import { addedText, qualityLabels, runtimeText } from "../mediaFormat";
import { ratingLabel, useRatingSystem } from "../ratings";
import { languageShort } from "../titleFormat";
import Icon from "./Icon";
import type { MediaViewProps } from "./mediaView";
import { fileName, titleMenuItems } from "./mediaView";
import MenuButton from "./MenuButton";
import SubtitleChip from "./SubtitleChip";

/** At most this many language chips in a movie row; the rest folds behind a "+N" button. */
const MAX_CHIPS = 3;

/**
 * The subtitle chips of a movie row: the wanted languages first (never hidden), then the
 * other embedded languages in what is left of MAX_CHIPS. A "+N" button shows the rest,
 * and "Show fewer" folds them again.
 */
function MovieSubtitles(props: { item: BrowseItem; wanted: string[]; others: string[] }) {
  const [expanded, setExpanded] = createSignal(false);
  const room = () => Math.max(0, MAX_CHIPS - props.wanted.length);
  const hidden = () => props.others.slice(room());
  const shown = () => (expanded() ? props.others : props.others.slice(0, room()));
  const names = () => hidden().map(languageShort).join(", ");
  return (
    <span class="media-cell-list">
      <For each={props.wanted}>{(l) => <SubtitleChip language={l} state={props.item.subtitleStatus?.[l] ?? "none"} />}</For>
      <For each={shown()}>{(l) => <span class="media-lang">{languageShort(l)}</span>}</For>
      <Show when={hidden().length > 0}>
        <button
          type="button"
          class="media-lang media-lang-more"
          aria-expanded={expanded()}
          title={expanded() ? undefined : t("sub.moreTitle", { languages: names() })}
          aria-label={expanded() ? t("sub.showFewer") : t("sub.moreTitle", { languages: names() })}
          onClick={() => setExpanded(!expanded())}
        >
          {expanded() ? t("sub.showFewer") : t("sub.more", { n: hidden().length })}
        </button>
      </Show>
    </span>
  );
}

export default function MediaTable(props: MediaViewProps) {
  const system = useRatingSystem();
  const movies = () => props.kind === "movie";

  /** "2021 · 2 h 31 min" (movie) or "2021" (series). */
  function sub(item: BrowseItem): string {
    const parts: string[] = [];
    if (item.year) parts.push(String(item.year));
    if (movies() && item.durationS > 0) parts.push(runtimeText(item.durationS));
    return parts.join(" · ");
  }

  /** The embedded languages nobody asked for, after the wanted ones. */
  const languages = () => props.languages ?? [];
  const otherLanguages = (item: BrowseItem) => item.subtitleLanguages.filter((l) => !languages().includes(l));

  const episodes = (item: BrowseItem) =>
    [t("media.seasons", { count: item.seasonCount, n: item.seasonCount }), t("media.episodes", { count: item.episodeCount, n: item.episodeCount })].join(" · ");

  return (
    <div class="media-table-card">
      <table class="media-table" aria-busy={props.busy}>
        <thead>
          <tr>
            <th scope="col" class="media-th-title">{t("media.col.title")}</th>
            <Show
              when={movies()}
              fallback={
                <>
                  <th scope="col">{t("media.col.episodes")}</th>
                  <Show when={languages().length > 0}>
                    <th scope="col">{t("media.col.subtitles")}</th>
                  </Show>
                </>
              }
            >
              <th scope="col">{t("media.col.quality")}</th>
              <th scope="col">{t("media.col.subtitles")}</th>
            </Show>
            <th scope="col">{t("media.col.age")}</th>
            <th scope="col">{t("media.col.added")}</th>
            <th scope="col" class="media-th-options">
              <span class="sr-only">{t("media.col.options")}</span>
            </th>
          </tr>
        </thead>
        <tbody>
          <For each={props.items}>
            {(item) => (
              <tr>
                <td class="media-td-title">
                  <div class="media-row-title">
                    <A class="media-row-poster" href={`/titles/${item.id}`} tabIndex={-1} aria-hidden="true">
                      <Show when={item.poster} fallback={<Icon name="film" size={18} strokeWidth={2} />}>
                        <img src={`${item.poster}?w=120`} alt="" loading="lazy" decoding="async" />
                      </Show>
                    </A>
                    <div class="media-row-text">
                      <A class={item.status === "unrecognized" ? "media-row-name media-row-file" : "media-row-name"} href={`/titles/${item.id}`}>
                        {item.status === "unrecognized" ? fileName(item.path) : item.title}
                      </A>
                      <Show
                        when={item.status === "unrecognized"}
                        fallback={<span class="media-row-sub">{sub(item)}</span>}
                      >
                        <span class="media-row-sub">
                          {t("media.unrecognized")} ·{" "}
                          <button type="button" class="link-button media-row-link" onClick={() => props.onEdit(item)}>
                            {t("media.matchYourself")}
                          </button>
                        </span>
                      </Show>
                    </div>
                  </div>
                </td>
                <Show
                  when={movies()}
                  fallback={
                    <>
                      <td class="media-td-plain">{episodes(item)}</td>
                      <Show when={languages().length > 0}>
                        <td>
                          <span class="media-cell-list">
                            <For each={languages()}>
                              {(l) => <SubtitleChip language={l} state={item.subtitleStatus?.[l] ?? "none"} coverage={item.subtitleCoverage?.[l]} />}
                            </For>
                          </span>
                        </td>
                      </Show>
                    </>
                  }
                >
                  <td>
                    <Show when={qualityLabels(item.quality).length > 0} fallback={<span class="media-none">–</span>}>
                      <span class="media-cell-list">
                        <For each={qualityLabels(item.quality)}>{(q) => <span class="media-badge">{q}</span>}</For>
                      </span>
                    </Show>
                  </td>
                  <td>
                    <Show
                      when={languages().length > 0 || item.subtitleLanguages.length > 0}
                      fallback={<span class="media-none">–</span>}
                    >
                      <MovieSubtitles item={item} wanted={languages()} others={otherLanguages(item)} />
                    </Show>
                  </td>
                </Show>
                <td>
                  <Show
                    when={item.rating !== null}
                    fallback={
                      <Show
                        when={item.status !== "unrecognized"}
                        fallback={<span class="media-none">–</span>}
                      >
                        <button type="button" class="link-button media-row-link media-fill-in" onClick={() => props.onEdit(item)}>
                          {t("media.fillIn")}
                        </button>
                      </Show>
                    }
                  >
                    <span class="media-age">{ratingLabel(system(), item.rating!)?.label ?? String(item.rating)}</span>
                  </Show>
                </td>
                <td class="media-td-added">{addedText(item.addedAt, serverNow())}</td>
                <td class="media-td-options">
                  <MenuButton
                    label={t("media.options", { title: item.title })}
                    icon="more"
                    ariaLabel={t("media.options", { title: item.title })}
                    items={titleMenuItems({ onEdit: () => props.onEdit(item), onScan: () => props.onScan(item) })}
                  />
                </td>
              </tr>
            )}
          </For>
        </tbody>
      </table>
    </div>
  );
}
