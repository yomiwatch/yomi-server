// The list view of the media page: a card with a table, a row per title with
// its poster, quality, subtitle languages, age rating, when it was added and
// the ⋯ menu. Movies and series differ in their columns (quality and
// subtitles, or the season and episode counts).
import { A } from "@solidjs/router";
import { For, Show } from "solid-js";
import type { BrowseItem } from "../api/types";
import { serverNow } from "../clock";
import { t } from "../i18n";
import { addedText, qualityLabels, runtimeText } from "../mediaFormat";
import { ratingLabel, useRatingSystem } from "../ratings";
import { languageShort } from "../titleFormat";
import FoldedLanguages, { MAX_CHIPS } from "./FoldedLanguages";
import Badge from "./Badge";
import Icon from "./Icon";
import type { MediaViewProps } from "./mediaView";
import { fileName, titleMenuItems } from "./mediaView";
import MenuButton from "./MenuButton";
import Meta from "./Meta";
import SubtitleChip from "./SubtitleChip";

export default function MediaTable(props: MediaViewProps) {
  const system = useRatingSystem();
  const movies = () => props.kind === "movie";

  /** "2021" and "2 h 31 min" (movie) or "2021" (series). */
  const sub = (item: BrowseItem) => [item.year && String(item.year), movies() && item.durationS > 0 && runtimeText(item.durationS)];

  /** The embedded languages nobody asked for, after the wanted ones. */
  const languages = () => props.languages ?? [];
  const otherLanguages = (item: BrowseItem) => item.subtitleLanguages.filter((l) => !languages().includes(l));

  const episodes = (item: BrowseItem) => [
    t("media.seasons", { count: item.seasonCount, n: item.seasonCount }),
    t("media.episodes", { count: item.episodeCount, n: item.episodeCount }),
  ];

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
                        fallback={<Meta class="media-row-sub" parts={sub(item)} />}
                      >
                        <Meta
                          class="media-row-sub"
                          parts={[
                            t("media.unrecognized"),
                            <button type="button" class="link-button media-row-link" onClick={() => props.onEdit(item)}>
                              {t("media.matchYourself")}
                            </button>,
                          ]}
                        />
                      </Show>
                    </div>
                  </div>
                </td>
                <Show
                  when={movies()}
                  fallback={
                    <>
                      <td class="media-td-plain">
                        <Meta lead parts={episodes(item)} />
                      </td>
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
                        <For each={qualityLabels(item.quality)}>{(q) => <Badge>{q}</Badge>}</For>
                      </span>
                    </Show>
                  </td>
                  <td>
                    <Show
                      when={languages().length > 0 || item.subtitleLanguages.length > 0}
                      fallback={<span class="media-none">–</span>}
                    >
                      <span class="media-cell-list">
                        <For each={languages()}>{(l) => <SubtitleChip language={l} state={item.subtitleStatus?.[l] ?? "none"} />}</For>
                        <FoldedLanguages languages={otherLanguages(item).map(languageShort)} room={Math.max(0, MAX_CHIPS - languages().length)} />
                      </span>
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
                    items={titleMenuItems({ onEdit: () => props.onEdit(item), onScanTitle: () => props.onScanTitle(item) })}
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
