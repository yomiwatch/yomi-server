// The player's overlay: top bar (back, title, cast), transport (10 s back,
// play/pause, 30 s forward), seek bar with elapsed and remaining time, and
// the volume, next episode, audio & subtitles and fullscreen buttons. Pure
// view: every action is a callback. One set of elements; player.css lays it
// out for desktop or a phone (landscape).
import { Show, type JSX } from "solid-js";
import { t } from "../i18n";
import { Meta } from "../ui/Meta";

const pad = (n: number) => (n < 10 ? `0${n}` : String(n));

/** 1:02:03 or 38:12. */
export function formatTime(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  return h > 0 ? `${h}:${pad(m)}:${pad(s % 60)}` : `${m}:${pad(s % 60)}`;
}

export interface ControlsProps {
  visible: boolean;
  title: string;
  /** An episode's code ("S2 · E3") and title; none for a movie. */
  subtitle?: { code: string; name: string };
  /** Title seconds. */
  position: number;
  buffered: number;
  duration: number;
  playing: boolean;
  muted: boolean;
  fullscreen: boolean;
  menuOpen: boolean;
  showNext: boolean;
  /** Skip intro / recap button while the position is in one. */
  skip?: { kind: "intro" | "recap"; onSkip: () => void };
  onBack: () => void;
  onPlayPause: () => void;
  onSeekBy: (deltaS: number) => void;
  /** While dragging the seek bar. */
  onScrub: (s: number) => void;
  /** The seek bar was let go at `s`. */
  onSeek: (s: number) => void;
  onMute: () => void;
  onFullscreen: () => void;
  onMenu: () => void;
  onNext: () => void;
  /** The open track menu. */
  children?: JSX.Element;
}

const percent = (v: number, of: number) => `${of > 0 ? Math.min(100, Math.max(0, (v / of) * 100)) : 0}%`;

export function Controls(props: ControlsProps): JSX.Element {
  const valueOf = (e: Event) => Number((e.currentTarget as HTMLInputElement).value);
  return (
    <>
    <div class="pl-ui" classList={{ "pl-ui-hidden": !props.visible }}>
      <div class="pl-top">
        <button type="button" class="pl-btn pl-back" aria-label={t("player.back")} onClick={() => props.onBack()}>
          <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
            <path d="M15 5l-7 7 7 7" />
          </svg>
        </button>
        <div class="pl-titles">
          <span class="pl-title">{props.title}</span>
          <Show when={props.subtitle}>
            {(s) => <Meta class="pl-subtitle" lead="last" parts={[s().code, s().name]} />}
          </Show>
        </div>
        {/* Shown on a phone only; disabled until casting exists. */}
        <button type="button" class="pl-btn pl-cast" aria-label={t("player.cast")} aria-disabled="true" title={t("player.castUnavailable")}>
          <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
            <path d="M3 8V6a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-6" />
            <path d="M3 12a8 8 0 0 1 8 8M3 16a4 4 0 0 1 4 4" />
            <path d="M3 20h.01" />
          </svg>
        </button>
      </div>

      <div class="pl-transport">
        <button type="button" class="pl-btn pl-skip" aria-label={t("player.rewind")} onClick={() => props.onSeekBy(-10)}>
          <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
            <path d="M4 12a8 8 0 1 0 2.5-5.8" />
            <path d="M4 4v4h4" />
          </svg>
        </button>
        <button
          type="button"
          class="pl-btn pl-play"
          aria-label={props.playing ? t("player.pause") : t("player.play")}
          onClick={() => props.onPlayPause()}
        >
          <Show
            when={props.playing}
            fallback={
              <svg width="22" height="22" viewBox="0 0 24 24" aria-hidden="true">
                <path d="M7 4.5v15l12-7.5z" fill="currentColor" />
              </svg>
            }
          >
            <svg width="20" height="20" viewBox="0 0 24 24" aria-hidden="true">
              <rect x="6" y="5" width="4" height="14" rx="1" fill="currentColor" />
              <rect x="14" y="5" width="4" height="14" rx="1" fill="currentColor" />
            </svg>
          </Show>
        </button>
        <button type="button" class="pl-btn pl-skip" aria-label={t("player.forward")} onClick={() => props.onSeekBy(30)}>
          <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
            <path d="M20 12a8 8 0 1 1-2.5-5.8" />
            <path d="M20 4v4h-4" />
          </svg>
        </button>
      </div>

      <button type="button" class="pl-btn pl-volume" aria-label={t("player.volume")} aria-pressed={props.muted} onClick={() => props.onMute()}>
        <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
          <path d="M4 9h4l5-4v14l-5-4H4z" />
          <Show when={!props.muted} fallback={<path d="M17 9l5 6M22 9l-5 6" />}>
            <path d="M16.5 8.5a5 5 0 0 1 0 7" />
          </Show>
        </svg>
      </button>

      <Show when={props.showNext}>
        <button type="button" class="pl-next" onClick={() => props.onNext()}>
          {t("player.next")}
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
            <path d="M6 5l9 7-9 7z" />
            <path d="M18 5v14" />
          </svg>
        </button>
      </Show>

      <button
        type="button"
        class="pl-btn pl-tracks"
        classList={{ "pl-btn-on": props.menuOpen }}
        aria-label={t("player.audioSubtitles")}
        aria-expanded={props.menuOpen}
        aria-controls="pl-tracks"
        onClick={() => props.onMenu()}
      >
        <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
          <rect x="3" y="5" width="18" height="14" rx="2" />
          <path d="M7 13h4M13 13h4M7 16h7" />
        </svg>
      </button>

      <button
        type="button"
        class="pl-btn pl-full"
        aria-label={props.fullscreen ? t("player.exitFullscreen") : t("player.fullscreen")}
        onClick={() => props.onFullscreen()}
      >
        <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
          <Show when={props.fullscreen} fallback={<path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5" />}>
            <path d="M9 4v5H4M15 4v5h5M9 20v-5H4M15 20v-5h5" />
          </Show>
        </svg>
      </button>

      <div class="pl-seek">
        <span class="pl-time">{formatTime(props.position)}</span>
        <div class="pl-bar">
          {/* Drawn with SVG attributes: the CSP allows no inline styles. */}
          <svg class="pl-bar-svg" width="100%" height="16" aria-hidden="true">
            <rect class="pl-bar-track" x="0" y="5" width="100%" height="6" rx="3" />
            <rect class="pl-bar-buffered" x="0" y="5" width={percent(props.buffered, props.duration)} height="6" rx="3" />
            <rect class="pl-bar-played" x="0" y="5" width={percent(props.position, props.duration)} height="6" rx="3" />
            <circle class="pl-bar-thumb" cx={percent(props.position, props.duration)} cy="8" r="8" />
          </svg>
          <input
            class="pl-range"
            type="range"
            min="0"
            max={Math.max(0, Math.floor(props.duration))}
            step="1"
            value={Math.floor(props.position)}
            aria-label={t("player.position")}
            aria-valuetext={`${formatTime(props.position)} / ${formatTime(props.duration)}`}
            onInput={(e) => props.onScrub(valueOf(e))}
            onChange={(e) => props.onSeek(valueOf(e))}
          />
        </div>
        <span class="pl-time">-{formatTime(props.duration - props.position)}</span>
      </div>

      {props.children}
    </div>
      {/* Outside .pl-ui: stays visible while the controls are idle. */}
      <Show when={props.skip}>
        {(skip) => (
          <button type="button" class="pl-skipseg" onClick={() => skip().onSkip()}>
            {t(skip().kind === "recap" ? "player.skip.recap" : "player.skip.intro")}
          </button>
        )}
      </Show>
    </>
  );
}
