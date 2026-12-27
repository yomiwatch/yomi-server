// The "Settings" panel, like the TV's: Quality (read-only), Subtitle size,
// Subtitle background, Playback speed, Autoplay and Play trailers automatically
// (switches), then the playback info. Each row is a button that shows its value; a click (or Enter/Space)
// moves to the next value, as OK does on the TV.
import { Show, type JSX } from "solid-js";
import type { Decision } from "@yomiwatch/sdk/api/types";
import { cycle, SPEEDS, SUBTITLE_BACKGROUNDS, SUBTITLE_SIZES, type SubtitleBackground, type SubtitleSize } from "@yomiwatch/sdk/player/settings";
import { t } from "../i18n";
import { Meta } from "../ui/Meta";
import { playbackInfo, speedLabel } from "./format";

export const SETTINGS_PANEL_ID = "pl-settings";

export interface SettingsPanelProps {
  decision: Decision | null;
  subtitleSize: SubtitleSize;
  subtitleBackground: SubtitleBackground;
  speed: number;
  autoplay: boolean;
  /** "Play trailers automatically" on the title page (per browser). */
  trailerAutoplay: boolean;
  onSubtitleSize: (s: SubtitleSize) => void;
  onSubtitleBackground: (b: SubtitleBackground) => void;
  onSpeed: (r: number) => void;
  onAutoplay: (on: boolean) => void;
  onTrailerAutoplay: (on: boolean) => void;
}

export function SettingsPanel(props: SettingsPanelProps): JSX.Element {
  const info = () => (props.decision ? playbackInfo(props.decision) : null);
  return (
    <section class="pl-panel" id={SETTINGS_PANEL_ID} aria-labelledby="pl-settings-title">
      <h2 class="pl-panel-title" id="pl-settings-title">
        {t("player.settings")}
      </h2>
      <div class="pl-panel-group">
        {/* read-only: says so when the server matched the stream to the connection */}
        <div class="pl-setting pl-setting-static">
          <span class="pl-setting-label">{t("player.quality")}</span>
          <span class="pl-setting-value">
            {props.decision?.quality ? t("player.quality.limited", { height: props.decision.quality.height }) : t("player.quality.original")}
          </span>
        </div>
        <Row
          label={t("player.subtitleSize")}
          value={t(`player.subtitleSize.${props.subtitleSize}`)}
          onStep={() => props.onSubtitleSize(cycle(SUBTITLE_SIZES, props.subtitleSize))}
        />
        <Row
          label={t("player.subtitleBackground")}
          value={t(`player.subtitleBackground.${props.subtitleBackground}`)}
          onStep={() => props.onSubtitleBackground(cycle(SUBTITLE_BACKGROUNDS, props.subtitleBackground))}
        />
        <Row label={t("player.speed")} value={speedLabel(props.speed)} onStep={() => props.onSpeed(cycle(SPEEDS, props.speed))} />
        <Toggle label={t("player.autoplay")} on={props.autoplay} onChange={props.onAutoplay} />
        <Toggle label={t("player.trailerAutoplay")} on={props.trailerAutoplay} onChange={props.onTrailerAutoplay} />
      </div>
      <Show when={info()}>
        {(i) => (
          <div class="pl-info">
            <div class="pl-panel-head">{t("player.info.title")}</div>
            <div class="pl-info-grid">
              <span class="pl-info-key">{t("player.info.method")}</span>
              <span>{i().method}</span>
              <span class="pl-info-key">{t("player.info.video")}</span>
              <Meta parts={i().video} />
              <span class="pl-info-key">{t("player.info.audio")}</span>
              <Meta parts={i().audio} />
              <span class="pl-info-key">{t("player.info.subtitles")}</span>
              <span>{i().subtitles}</span>
            </div>
          </div>
        )}
      </Show>
    </section>
  );
}

/** A setting that is on or off. */
function Toggle(props: { label: string; on: boolean; onChange: (on: boolean) => void }): JSX.Element {
  return (
    <button type="button" role="switch" class="pl-setting" aria-checked={props.on} onClick={() => props.onChange(!props.on)}>
      <span class="pl-setting-label">{props.label}</span>
      <span class="pl-switch" classList={{ "pl-switch-on": props.on }} aria-hidden="true">
        <span class="pl-switch-knob" />
      </span>
    </button>
  );
}

/** A setting with a value: its accessible name says both ("Subtitle size: Normal"). */
function Row(props: { label: string; value: string; onStep: () => void }): JSX.Element {
  return (
    <button type="button" class="pl-setting" aria-label={`${props.label}: ${props.value}`} onClick={() => props.onStep()}>
      <span class="pl-setting-label">{props.label}</span>
      <span class="pl-setting-value">{props.value}</span>
      <svg class="pl-chevron" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true">
        <path d="M9 6l6 6-6 6" />
      </svg>
    </button>
  );
}
