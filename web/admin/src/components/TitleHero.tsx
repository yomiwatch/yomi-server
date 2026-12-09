// The hero of a title detail page (movie and series): backdrop with two
// gradients, back link, poster, title, a meta line with outline badges, the
// overview (4 lines, then More) and the actions (Edit title, ⋯ menu).
import { A } from "@solidjs/router";
import { createEffect, createSignal, For, on, onCleanup, Show } from "solid-js";
import type { TitleDetail } from "../api/types";
import { t } from "../i18n";
import Icon from "./Icon";
import type { SubtitleResult } from "../subtitleResult";
import MenuButton, { type MenuItem } from "./MenuButton";
import Spinner from "./Spinner";
import SubtitleResultLine from "./SubtitleResultLine";

export interface TitleHeroProps {
  item: TitleDetail;
  /** The meta line parts ("Movie", "2026", "2 h 31 min"), joined with "·". */
  meta: string[];
  /** Outline badges after the meta line (age label, quality). */
  badges: string[];
  onEdit(): void;
  /** Searches subtitles for the movie or series; absent while subtitles are off. */
  onSearchSubtitles?: () => void;
  subtitlesBusy?: boolean;
  /** The result of a search started with the hero's button, under the buttons. */
  subtitleResult?: SubtitleResult;
  onCloseSubtitleResult?: () => void;
  menu: MenuItem[];
}

/**
 * The overview, at most 4 lines (CSS line clamp). "More" shows the rest and
 * "Less" folds it again; the button is there only while the text is cut off.
 */
function Overview(props: { text: string }) {
  const [expanded, setExpanded] = createSignal(false);
  const [clipped, setClipped] = createSignal(false);
  let el!: HTMLParagraphElement;
  const measure = () => {
    if (!expanded()) setClipped(el.scrollHeight > el.clientHeight + 1);
  };
  // A new text (another title) starts folded.
  createEffect(
    on(
      () => props.text,
      () => {
        setExpanded(false);
        measure();
      },
    ),
  );
  if (typeof ResizeObserver !== "undefined") {
    const ro = new ResizeObserver(measure);
    queueMicrotask(() => ro.observe(el));
    onCleanup(() => ro.disconnect());
  }
  return (
    <>
      <p ref={el} id="title-hero-overview" class="title-hero-overview" classList={{ "title-hero-overview-open": expanded() }}>
        {props.text}
      </p>
      <Show when={clipped() || expanded()}>
        <button
          type="button"
          class="link-button title-hero-more"
          aria-expanded={expanded()}
          aria-controls="title-hero-overview"
          onClick={() => setExpanded(!expanded())}
        >
          {expanded() ? t("title.overviewLess") : t("title.overviewMore")}
        </button>
      </Show>
    </>
  );
}

export default function TitleHero(props: TitleHeroProps) {
  const series = () => props.item.kind === "series";
  return (
    <header class="title-hero">
      <Show when={props.item.backdrop}>
        <img class="title-hero-backdrop" src={`${props.item.backdrop}?w=1280`} alt="" />
      </Show>
      <div class="title-hero-shade-side" />
      <div class="title-hero-shade-bottom" />
      <div class="title-hero-inner">
        <A class="title-back" href={series() ? "/series" : "/movies"}>
          <Icon name="chevronRight" size={16} class="title-back-icon" />
          {t(series() ? "title.back.series" : "title.back.movie")}
        </A>
        <div class="title-hero-body">
          <Show when={props.item.poster}>
            <img class="title-hero-poster" src={`${props.item.poster}?w=300`} alt="" />
          </Show>
          <div class="title-hero-text">
            <h1>{props.item.title}</h1>
            <div class="title-hero-meta">
              <For each={props.meta}>
                {(m, i) => (
                  <>
                    <Show when={i() > 0}>
                      <span aria-hidden="true">·</span>
                    </Show>
                    <span>{m}</span>
                  </>
                )}
              </For>
              <For each={props.badges}>{(b) => <span class="title-badge">{b}</span>}</For>
            </div>
            <Show when={props.item.overview}>
              <Overview text={props.item.overview} />
            </Show>
            <div class="title-hero-actions">
              <button type="button" class="title-hero-btn" onClick={() => props.onEdit()}>
                {t("media.editTitle")}
              </button>
              <Show when={props.onSearchSubtitles}>
                {(search) => (
                  <button type="button" class="title-hero-btn" aria-disabled={props.subtitlesBusy ? "true" : undefined} onClick={() => !props.subtitlesBusy && search()()}>
                    <Show when={props.subtitlesBusy} fallback={t("title.searchSubtitles")}>
                      <Spinner size={16} />
                      {t("sub.searchingShort")}
                    </Show>
                  </button>
                )}
              </Show>
              <MenuButton
                class="title-hero-menu"
                label={t("media.options", { title: props.item.title })}
                icon="more"
                ariaLabel={t("media.options", { title: props.item.title })}
                items={props.menu}
              />
            </div>
            <SubtitleResultLine result={props.subtitleResult} onClose={() => props.onCloseSubtitleResult?.()} class="title-hero-result" />
          </div>
        </div>
      </div>
    </header>
  );
}
