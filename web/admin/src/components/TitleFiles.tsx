// The Files block of a movie: per file a card. The file the TV plays (or the
// first when none does) is open: file name and folder, a "Plays on TV" chip,
// the facts (picture, codec, duration, size) and the audio and subtitle
// tracks, or the problem that keeps it from playing. The other files are
// collapsed to one line with a Show tracks / Hide tracks toggle.
import { createSignal, createUniqueId, For, Show } from "solid-js";
import type { TitleFile } from "../api/types";
import { t } from "../i18n";
import {
  audioDetail,
  formatDuration,
  formatPicture,
  formatSize,
  languageName,
  mainFile,
  videoCodecName,
} from "../titleFormat";
import type { SubtitleActions } from "../subtitleActions";
import Icon from "./Icon";
import SubtitleList from "./SubtitleList";

/** "/media/films/Dune.mkv" -> { name: "Dune.mkv", folder: "/media/films/" }. */
export function splitPath(path: string): { name: string; folder: string } {
  const i = Math.max(path.lastIndexOf("/"), path.lastIndexOf("\\"));
  return { name: path.slice(i + 1), folder: path.slice(0, i + 1) };
}

function Facts(props: { items: [label: string, value: string][] }) {
  return (
    <dl class="title-facts-panel">
      <For each={props.items}>
        {([label, value]) => (
          <div>
            <dt>{label}</dt>
            <dd>{value}</dd>
          </div>
        )}
      </For>
    </dl>
  );
}

function Tracks(props: { heading: string; rows: { name: string; detail: string; default: boolean }[] }) {
  return (
    <div class="title-tracks-col">
      <h3>{props.heading}</h3>
      <Show when={props.rows.length > 0} fallback={<p class="title-tracks-none">{t("title.none")}</p>}>
        <ul class="title-tracks">
          <For each={props.rows}>
            {(r) => (
              <li>
                <span class="title-track-name">
                  {r.name}
                  <Show when={r.default}>
                    <span class="title-tag">{t("title.default")}</span>
                  </Show>
                </span>
                <span class="title-track-detail">{r.detail}</span>
              </li>
            )}
          </For>
        </ul>
      </Show>
    </div>
  );
}

function FileCard(props: { file: TitleFile; open: boolean; wanted: string[]; actions?: SubtitleActions; busy?: boolean }) {
  const [open, setOpen] = createSignal(props.open);
  const id = createUniqueId();
  const f = () => props.file;
  const path = () => splitPath(f().path);
  const audioLanguages = () => [...new Set(f().audio.map((a) => languageName(a.language)))].join(", ");
  const summary = () =>
    [formatPicture(f().video), videoCodecName(f().videoCodec), f().durationS > 0 ? formatDuration(f().durationS) : "", formatSize(f().size), audioLanguages()]
      .filter(Boolean)
      .join(" · ");
  return (
    <li class="title-file" classList={{ "title-file-open": open() }}>
      <div class="title-file-head">
        <div class="title-file-names">
          <span class="title-file-name">{path().name}</span>
          <span class="title-file-folder">{path().folder}</span>
          <Show when={!open()}>
            <span class="title-file-summary">{summary()}</span>
          </Show>
        </div>
        <Show when={f().playable}>
          <span class="title-chip">
            <Icon name="tv" size={14} />
            {t("title.playable")}
          </span>
        </Show>
        <Show when={!props.open}>
          <button type="button" class="title-toggle" aria-expanded={open()} aria-controls={id} onClick={() => setOpen(!open())}>
            {open() ? t("title.hideTracks") : t("title.showTracks")}
            <Icon name="chevronDown" size={14} class="title-toggle-icon" />
          </button>
        </Show>
      </div>
      <Show when={open()}>
        <div id={id} class="title-file-detail">
          <Show
            when={f().problem === ""}
            fallback={<p class="title-file-problem">{t("title.problem", { problem: f().problem })}</p>}
          >
            <Facts
              items={[
                [t("title.facts.picture"), formatPicture(f().video) || "–"],
                [t("title.facts.codec"), videoCodecName(f().videoCodec) || "–"],
                [t("title.facts.duration"), f().durationS > 0 ? formatDuration(f().durationS) : "–"],
                [t("title.facts.size"), formatSize(f().size)],
              ]}
            />
            <div class="title-tracks-row">
              <Tracks
                heading={t("title.audio")}
                rows={f().audio.map((a) => ({ name: languageName(a.language), detail: audioDetail(a), default: a.default }))}
              />
              <div class="title-tracks-col">
                <h3>{t("title.subtitles")}</h3>
                <SubtitleList file={f()} wanted={props.wanted} embedded actions={props.actions} busy={props.busy} />
              </div>
            </div>
          </Show>
        </div>
      </Show>
    </li>
  );
}

export default function TitleFiles(props: { files: TitleFile[]; wanted?: string[]; actions?: SubtitleActions; busy?: boolean }) {
  const main = () => mainFile(props.files);
  return (
    <ul class="title-files">
      <For each={props.files}>{(f) => <FileCard file={f} open={f === main()} wanted={props.wanted ?? []} actions={props.actions} busy={props.busy} />}</For>
    </ul>
  );
}
