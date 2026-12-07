// The hero of a title detail page (movie and series): backdrop with two
// gradients, back link, poster, title, a meta line with outline badges, the
// overview and the actions (Edit title, ⋯ menu).
import { A } from "@solidjs/router";
import { For, Show } from "solid-js";
import type { TitleDetail } from "../api/types";
import { t } from "../i18n";
import Icon from "./Icon";
import MenuButton, { type MenuItem } from "./MenuButton";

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
  menu: MenuItem[];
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
              <p class="title-hero-overview">{props.item.overview}</p>
            </Show>
            <div class="title-hero-actions">
              <button type="button" class="title-hero-btn" onClick={() => props.onEdit()}>
                {t("media.editTitle")}
              </button>
              <Show when={props.onSearchSubtitles}>
                {(search) => (
                  <button type="button" class="title-hero-btn" aria-disabled={props.subtitlesBusy ? "true" : undefined} onClick={() => !props.subtitlesBusy && search()()}>
                    {t("title.searchSubtitles")}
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
          </div>
        </div>
      </div>
    </header>
  );
}
