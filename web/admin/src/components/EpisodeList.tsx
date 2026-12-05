// The episodes of one season in one card. A row is a button (aria-expanded)
// with a chevron, the still, "E1 · title" and "runtime · added", then the
// subtitle languages and the quality. An open row shows the file the TV
// plays: its path, a "Plays on TV" chip and four facts, or the problem that
// keeps it from playing.
import { createSignal, For, Show } from "solid-js";
import type { TitleEpisode, TitleSeason } from "../api/types";
import { serverNow } from "../clock";
import { t } from "../i18n";
import { addedText, qualityLabels, runtimeText } from "../mediaFormat";
import { audioText, formatDuration, formatPicture, formatSize, languageShort, mainFile, subtitleText } from "../titleFormat";
import Icon from "./Icon";

function episodeName(e: TitleEpisode): string {
  return e.episode === null ? e.title : `E${e.episode} · ${e.title}`;
}

/** The distinct subtitle languages of the episode's file ("EN", "NL"). */
function subtitleLanguages(e: TitleEpisode): string[] {
  const langs = (mainFile(e.files)?.subtitles ?? []).map((s) => (s.language ? languageShort(s.language) : "")).filter(Boolean);
  return [...new Set(langs)];
}

function EpisodePanel(props: { episode: TitleEpisode; id: string }) {
  const f = () => mainFile(props.episode.files);
  return (
    <div class="title-episode-panel" id={props.id}>
      <Show when={f()} fallback={<p class="title-tracks-none">{t("title.none")}</p>}>
        {(file) => (
          <>
            <div class="title-file-head">
              <span class="title-episode-path">{file().path}</span>
              <Show when={file().playable}>
                <span class="title-chip title-chip-sm">{t("title.playable")}</span>
              </Show>
            </div>
            <Show when={file().problem === ""} fallback={<p class="title-file-problem">{t("title.problem", { problem: file().problem })}</p>}>
              <dl class="title-facts-panel title-facts-small">
                <div>
                  <dt>{t("title.facts.picture")}</dt>
                  <dd>{formatPicture(file().video) || "–"}</dd>
                </div>
                <div>
                  <dt>{t("title.facts.durationSize")}</dt>
                  <dd>{[file().durationS > 0 ? formatDuration(file().durationS) : "", formatSize(file().size)].filter(Boolean).join(" · ")}</dd>
                </div>
                <div>
                  <dt>{t("title.audio")}</dt>
                  <dd>{file().audio.map(audioText).join(", ") || t("title.none")}</dd>
                </div>
                <div>
                  <dt>{t("title.subtitles")}</dt>
                  <dd>{file().subtitles.map(subtitleText).join(", ") || t("title.none")}</dd>
                </div>
              </dl>
            </Show>
          </>
        )}
      </Show>
    </div>
  );
}

function EpisodeRow(props: { episode: TitleEpisode; open: boolean; onToggle(): void }) {
  const e = () => props.episode;
  const panelId = () => `title-episode-${e().id}`;
  const sub = () =>
    [e().durationS > 0 ? runtimeText(e().durationS) : "", addedText(e().addedAt, serverNow())].filter(Boolean).join(" · ");
  const quality = () => qualityLabels(mainFile(e().files)?.video ?? null);
  return (
    <li class="title-episode-item">
      <div class="title-episode-row">
        <button type="button" class="title-episode-main" aria-expanded={props.open} aria-controls={panelId()} onClick={() => props.onToggle()}>
          <Icon name="chevronRight" size={16} class="title-episode-chevron" />
          <Show when={e().still} fallback={<span class="title-episode-still title-episode-still-empty" aria-hidden="true" />}>
            <img class="title-episode-still" src={`${e().still}?w=300`} alt="" loading="lazy" decoding="async" />
          </Show>
          <span class="title-episode-text">
            <span class="title-episode-name">{episodeName(e())}</span>
            <span class="title-episode-sub">{sub()}</span>
          </span>
        </button>
        <span class="title-episode-subs">
          <For each={subtitleLanguages(e())}>{(l) => <span class="media-lang">{l}</span>}</For>
        </span>
        <span class="title-episode-quality">
          <For each={quality()}>{(q) => <span class="media-badge">{q}</span>}</For>
        </span>
      </div>
      <Show when={props.open}>
        <EpisodePanel episode={e()} id={panelId()} />
      </Show>
    </li>
  );
}

export default function EpisodeList(props: { season: TitleSeason }) {
  const [open, setOpen] = createSignal<number>();
  return (
    <ul class="title-episodes">
      <For each={props.season.episodes}>
        {(e) => <EpisodeRow episode={e} open={open() === e.id} onToggle={() => setOpen(open() === e.id ? undefined : e.id)} />}
      </For>
    </ul>
  );
}
