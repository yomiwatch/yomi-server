// The episodes of one season in one card. A row is a button (aria-expanded)
// with a chevron, the still, "E1 · title" and "runtime · added", then the
// subtitle languages and the quality. An open row shows the file the TV
// plays: its path, a "Plays on TV" chip and four facts, or the problem that
// keeps it from playing. A number set by hand gets a small "set by hand" tag;
// the row's ⋯ menu offers Search subtitles (while subtitles are on), Sync
// subtitles, Set episode number and, for a number set by hand, Use number
// from file name. While a subtitle action runs for an episode (or its
// season) its row shows a spinner with "Searching…" or "Syncing…"; the
// result of an episode's action shows right under its row.
import { createSignal, For, Show } from "solid-js";
import type { TitleEpisode, TitleSeason } from "../api/types";
import { serverNow } from "../clock";
import { t } from "../i18n";
import { addedText, qualityLabels, runtimeText } from "../mediaFormat";
import { audioText, formatDuration, formatPicture, formatSize, languageShort, mainFile, subtitleText } from "../titleFormat";
import type { SubtitleActions, SyncSubtitles } from "../subtitleActions";
import type { SubtitleResult } from "../subtitleResult";
import FoldedLanguages, { MAX_CHIPS } from "./FoldedLanguages";
import Icon from "./Icon";
import MenuButton, { type MenuItem } from "./MenuButton";
import SubtitleList from "./SubtitleList";
import SubtitleChip from "./SubtitleChip";
import SubtitleResultLine from "./SubtitleResultLine";
import Spinner from "./Spinner";

function episodeName(e: TitleEpisode): string {
  return e.episode === null ? e.title : `E${e.episode} · ${e.title}`;
}

/** The distinct subtitle languages of the episode's file ("EN", "NL"). */
function subtitleLanguages(e: TitleEpisode): string[] {
  const langs = (mainFile(e.files)?.subtitles ?? []).map((s) => (s.language ? languageShort(s.language) : "")).filter(Boolean);
  return [...new Set(langs)];
}

interface SubProps {
  /** The wanted subtitle languages. */
  wanted: string[];
  /** Undefined while subtitles are off. */
  actions?: SubtitleActions;
  /** Syncs an episode's subtitles again; undefined without a subtitle worker. */
  sync?: SyncSubtitles;
  busy?: boolean;
}

/** A subtitle action running for an episode or a season (by item id). */
export interface SubtitleActivity {
  itemId: number;
  kind: "search" | "sync";
}

/** The result of a subtitle action for one episode, shown under its row. */
export interface EpisodeResult {
  itemId: number;
  result: SubtitleResult;
}

interface RowStatus {
  activity?: SubtitleActivity;
  result?: EpisodeResult;
  onCloseResult?: () => void;
}

/** What the episode menu offers for the episode number. */
export interface EpisodeNumberActions {
  /** Opens "Set episode number" for the episode (in the season it is in now). */
  set(episode: TitleEpisode, season: number): void;
  /** Drops the number set by hand: the file name counts again. */
  clear(episode: TitleEpisode): void;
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

function EpisodeRow(
  props: SubProps & RowStatus & { episode: TitleEpisode; season: number; seasonId: number; numbers?: EpisodeNumberActions; open: boolean; onToggle(): void },
) {
  const e = () => props.episode;
  const activity = () => (props.activity && (props.activity.itemId === e().id || props.activity.itemId === props.seasonId) ? props.activity : undefined);
  const result = () => (props.result?.itemId === e().id ? props.result.result : undefined);
  const panelId = () => `title-episode-${e().id}`;
  const sub = () =>
    [e().durationS > 0 ? runtimeText(e().durationS) : "", addedText(e().addedAt, serverNow())].filter(Boolean).join(" · ");
  // Wanted languages come first and are never hidden; the other languages of the file fill what is left of MAX_CHIPS.
  const others = () => subtitleLanguages(e()).filter((l) => !props.wanted.some((w) => w.toUpperCase() === l));
  const room = () => Math.max(0, MAX_CHIPS - props.wanted.length);
  const quality = () => qualityLabels(mainFile(e().files)?.video ?? null);
  const menuItems = (): MenuItem[] => {
    const items: MenuItem[] = [];
    const subs = props.actions;
    if (subs) items.push({ label: props.busy ? t("sub.searchingShort") : t("title.searchSubtitles"), onSelect: () => subs.search(e().id), disabled: props.busy });
    const sync = props.sync;
    if (sync) items.push({ label: t("title.syncSubtitles"), onSelect: () => sync(e().id), disabled: props.busy });
    const numbers = props.numbers;
    if (numbers) {
      items.push({ label: t("episodeNumber.set"), onSelect: () => numbers.set(e(), props.season) });
      if (e().numberSet) items.push({ label: t("episodeNumber.clear"), onSelect: () => numbers.clear(e()) });
    }
    return items;
  };
  return (
    <li class="title-episode-item">
      <div class="title-episode-row">
        <button type="button" class="title-episode-main" aria-expanded={props.open} aria-controls={panelId()} onClick={() => props.onToggle()}>
          <Icon name="chevronRight" size={16} class="title-episode-chevron" />
          <Show when={e().still} fallback={<span class="title-episode-still title-episode-still-empty" aria-hidden="true" />}>
            <img class="title-episode-still" src={`${e().still}?w=300`} alt="" loading="lazy" decoding="async" />
          </Show>
          <span class="title-episode-text">
            <span class="title-episode-head">
              <span class="title-episode-name">{episodeName(e())}</span>
              <Show when={e().numberSet}>
                <span class="title-episode-tag">{t("episodeNumber.setByHand")}</span>
              </Show>
            </span>
            <span class="title-episode-sub">{sub()}</span>
          </span>
        </button>
        <span class="title-episode-subs">
          <For each={props.wanted}>{(l) => <SubtitleChip language={l} state={e().subtitleStatus?.[l] ?? "none"} />}</For>
          <FoldedLanguages languages={others()} room={room()} />
        </span>
        <span class="title-episode-quality">
          <For each={quality()}>{(q) => <span class="media-badge">{q}</span>}</For>
        </span>
        <Show when={activity()}>
          {(a) => (
            <span class="title-episode-activity" role="status">
              <Spinner size={14} />
              {t(a().kind === "sync" ? "sub.syncingShort" : "sub.searchingShort")}
            </span>
          )}
        </Show>
        <Show when={menuItems().length > 0}>
          <MenuButton
            class="title-episode-menu"
            label={t("title.episodeOptions", { title: episodeName(e()) })}
            ariaLabel={t("title.episodeOptions", { title: episodeName(e()) })}
            icon="more"
            items={menuItems()}
          />
        </Show>
      </div>
      <SubtitleResultLine result={result()} onClose={() => props.onCloseResult?.()} class="title-episode-result" />
      <Show when={props.open}>
        <EpisodePanel episode={e()} id={panelId()} wanted={props.wanted} actions={props.actions} busy={props.busy} />
      </Show>
    </li>
  );
}

export default function EpisodeList(props: SubProps & RowStatus & { season: TitleSeason; numbers?: EpisodeNumberActions }) {
  const [open, setOpen] = createSignal<number>();
  return (
    <ul class="title-episodes">
      <For each={props.season.episodes}>
        {(e) => (
          <EpisodeRow
            episode={e}
            season={props.season.season}
            seasonId={props.season.id}
            numbers={props.numbers}
            wanted={props.wanted}
            actions={props.actions}
            sync={props.sync}
            busy={props.busy}
            activity={props.activity}
            result={props.result}
            onCloseResult={props.onCloseResult}
            open={open() === e.id}
            onToggle={() => setOpen(open() === e.id ? undefined : e.id)}
          />
        )}
      </For>
    </ul>
  );
}
