// The "Audio & subtitles" menu: one list of audio tracks, one of subtitles
// (with "Off" first). Choosing keeps the menu open; the page decides what a
// choice does.
import { For, Show, type JSX } from "solid-js";
import type { AudioTrack, SubtitleTrack } from "@yomiwatch/sdk/api/types";
import { lang, t } from "../i18n";
import { Badge } from "../ui/Badge";
import { Meta } from "../ui/Meta";

type DisplayNamesCtor = new (l: string[], o: { type: "language" }) => { of(code: string): string | undefined };

/** "English" for "eng"/"en"; the code itself when the name is unknown. */
export function languageName(code: string | undefined): string {
  if (!code) return t("player.unknownLanguage");
  const DisplayNames = (Intl as unknown as { DisplayNames?: DisplayNamesCtor }).DisplayNames;
  try {
    const name = DisplayNames ? new DisplayNames([lang()], { type: "language" }).of(code) : undefined;
    if (name && name !== code && name !== "root") return name.charAt(0).toLocaleUpperCase() + name.slice(1);
  } catch {
    /* an invalid code: show it as is */
  }
  return code;
}

function channels(n: number): string {
  if (n === 1) return t("player.channels.mono");
  if (n === 2) return t("player.channels.stereo");
  if (n === 6) return "5.1";
  if (n === 8) return "7.1";
  return t("player.channels.n", { n });
}

/** "English 5.1". */
export const audioLabel = (a: AudioTrack) => `${languageName(a.language)} ${channels(a.channels)}`;

/** "Dutch", "Dutch" with a "Forced" badge, or "Dutch" and the track's title. */
export function subtitleLabel(s: SubtitleTrack): JSX.Element {
  const extra = s.title || (s.forced && <Badge>{t("player.forced")}</Badge>);
  return <Meta parts={[languageName(s.language), extra]} />;
}

export interface TrackMenuProps {
  audio: AudioTrack[];
  subtitles: SubtitleTrack[];
  /** The chosen tracks; null subtitle = off; null audio = none known yet. */
  audioIndex: number | null;
  subtitleIndex: number | null;
  onAudio: (index: number) => void;
  onSubtitle: (index: number | null) => void;
  /** Set when the server limited the stream to the connection; shown read-only. */
  quality: { height: number; kbps: number } | null;
}

export function TrackMenu(props: TrackMenuProps): JSX.Element {
  return (
    <div class="pl-menu" id="pl-tracks" role="group" aria-label={t("player.audioSubtitles")}>
      <Show when={props.audio.length > 0}>
        <div class="pl-menu-head" id="pl-menu-audio">
          {t("player.audio")}
        </div>
        <div role="group" aria-labelledby="pl-menu-audio">
          <For each={props.audio}>
            {(a) => <Option label={audioLabel(a)} chosen={props.audioIndex === a.index} onChoose={() => props.onAudio(a.index)} />}
          </For>
        </div>
      </Show>
      <div class="pl-menu-head" id="pl-menu-subs">
        {t("player.subtitles")}
      </div>
      <div role="group" aria-labelledby="pl-menu-subs">
        <Option label={t("player.subtitlesOff")} chosen={props.subtitleIndex === null} onChoose={() => props.onSubtitle(null)} />
        <For each={props.subtitles}>
          {(s) => <Option label={subtitleLabel(s)} chosen={props.subtitleIndex === s.index} onChoose={() => props.onSubtitle(s.index)} />}
        </For>
      </div>
      <Show when={props.quality}>
        {(q) => (
          <>
            <div class="pl-menu-head" id="pl-menu-quality">
              {t("player.quality")}
            </div>
            <p class="pl-menu-note" aria-labelledby="pl-menu-quality">
              {t("player.qualityLimited", { height: q().height })}
            </p>
          </>
        )}
      </Show>
    </div>
  );
}

function Option(props: { label: JSX.Element; chosen: boolean; onChoose: () => void }): JSX.Element {
  return (
    <button type="button" class="pl-option" classList={{ "pl-option-on": props.chosen }} aria-pressed={props.chosen} onClick={() => props.onChoose()}>
      <span class="pl-check">
        <Show when={props.chosen}>
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true">
            <path d="M5 12l5 5 9-10" />
          </svg>
        </Show>
      </span>
      {props.label}
    </button>
  );
}
