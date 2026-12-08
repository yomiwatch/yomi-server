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
import type { SubtitleActions } from "../subtitleActions";
import Icon from "./Icon";
import MenuButton from "./MenuButton";
import SubtitleList from "./SubtitleList";
import SubtitleChip from "./SubtitleChip";

function episodeName(e: TitleEpisode): string {
  return e.episode === null ? e.title : `E${e.episode} · ${e.title}`;
}

/** The distinct subtitle languages of the episode's file ("EN", "NL"). */
function subtitleLanguages(e: TitleEpisode): string[] {
  const langs = (mainFile(e.files)?.subtitles ?? []).map((s) => (s.language ? languageShort(s.language) : "")).filter(Boolean);
  return [...new Set(langs)];
}

/** At most this many language chips in a row; the rest becomes a "+N" chip. */
const MAX_CHIPS = 3;

interface SubProps {
  /** The wanted subtitle languages. */
  wanted: string[];
  /** Undefined while subtitles are off. */
  actions?: SubtitleActions;
  busy?: boolean;
}

function EpisodePanel(props: SubProps & { episode: TitleEpisode; id: string }) {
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
              <SubtitleList file={file()} wanted={props.wanted} embedded={false} actions={props.actions} busy={props.busy} quiet />
            </Show>
          </>
        )}
      </Show>
    </div>
  );
}

function EpisodeRow(props: SubProps & { episode: TitleEpisode; open: boolean; onToggle(): void }) {
  const e = () => props.episode;
  const panelId = () => `title-episode-${e().id}`;
  const sub = () =>
    [e().durationS > 0 ? runtimeText(e().durationS) : "", addedText(e().addedAt, serverNow())].filter(Boolean).join(" · ");
  // Wanted languages come first and are never hidden; the other languages of the file fill what is left of MAX_CHIPS.
  const others = () => subtitleLanguages(e()).filter((l) => !props.wanted.some((w) => w.toUpperCase() === l));
  const room = () => Math.max(0, MAX_CHIPS - props.wanted.length);
  const hidden = () => others().slice(room());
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
          <For each={props.wanted}>{(l) => <SubtitleChip language={l} state={e().subtitleStatus?.[l] ?? "none"} />}</For>
          <For each={others().slice(0, room())}>{(l) => <span class="media-lang">{l}</span>}</For>
          <Show when={hidden().length > 0}>
            <span
              class="media-lang"
              role="img"
              title={t("sub.moreTitle", { languages: hidden().join(", ") })}
              aria-label={t("sub.moreTitle", { languages: hidden().join(", ") })}
            >
              {t("sub.more", { n: hidden().length })}
            </span>
          </Show>
        </span>
        <span class="title-episode-quality">
          <For each={quality()}>{(q) => <span class="media-badge">{q}</span>}</For>
        </span>
        <Show when={props.actions}>
          {(actions) => (
            <MenuButton
              class="title-episode-menu"
              label={t("title.episodeOptions", { title: episodeName(e()) })}
              ariaLabel={t("title.episodeOptions", { title: episodeName(e()) })}
              icon="more"
              items={[{ label: t("title.searchSubtitles"), onSelect: () => actions().search(e().id), disabled: props.busy }]}
            />
          )}
        </Show>
      </div>
      <Show when={props.open}>
        <EpisodePanel episode={e()} id={panelId()} wanted={props.wanted} actions={props.actions} busy={props.busy} />
      </Show>
    </li>
  );
}

export default function EpisodeList(props: SubProps & { season: TitleSeason }) {
  const [open, setOpen] = createSignal<number>();
  return (
    <ul class="title-episodes">
      <For each={props.season.episodes}>
        {(e) => <EpisodeRow episode={e} wanted={props.wanted} actions={props.actions} busy={props.busy} open={open() === e.id} onToggle={() => setOpen(open() === e.id ? undefined : e.id)} />}
      </For>
    </ul>
  );
}
