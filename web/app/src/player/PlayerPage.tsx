// /watch/:id?t=<seconds>: the full-window player. Every playback decision
// (sessions, progress, seeking, tracks, recovery) lives in core/player/session;
// this page maps the pointer, the keyboard and the playback state to the UI.
import { useNavigate, useParams, useSearchParams } from "@solidjs/router";
import { createEffect, createMemo, createSignal, on, onCleanup, onMount, Show, untrack, type JSX } from "solid-js";
import { ApiError } from "@yomiwatch/sdk/api/errors";
import { imageUrl } from "@yomiwatch/sdk/api/images";
import { hidesSpoilers, resumeAt, spoilerHidden } from "@yomiwatch/sdk/api/items";
import type { Detail } from "@yomiwatch/sdk/api/types";
import { createCountdown } from "@yomiwatch/sdk/player/countdown";
import { createHlsEngine } from "@yomiwatch/sdk/player/hlsAdapter";
import { createAutoSkip, nextCard, skippable } from "@yomiwatch/sdk/player/segments";
import { createPlayback, type Playback, type PlaybackApi } from "@yomiwatch/sdk/player/session";
import { storage } from "@yomiwatch/sdk/storage";
import { playHref } from "../browse/load";
import { trackChoice } from "../household/languages";
import { errorText, t } from "../i18n";
import { useSession } from "../state/session";
import { Button } from "../ui/Button";
import { Spinner } from "../ui/Spinner";
import { canPlayHere } from "./caps";
import { AUDIO_PANEL_ID, AudioPanel } from "./AudioPanel";
import { Controls } from "./Controls";
import { AUTOPLAY_COUNTDOWN_S, readPlayerSettings, savePlayerSetting, type SubtitleBackground, type SubtitleSize } from "@yomiwatch/sdk/player/settings";
import { NextEpisode, type NextFill } from "./NextEpisode";
import { readTrailerAutoplay, saveTrailerAutoplay } from "@yomiwatch/sdk/player/trailer";
import { SETTINGS_PANEL_ID, SettingsPanel } from "./SettingsPanel";

export const HIDE_CONTROLS_MS = 3000;
/** How long "Couldn't remember this choice" shows. */
const NOTICE_MS = 4000;
const SEEK_KEY_S = 10;
const TICK_MS = 500;

export interface PlayerPageProps {
  /** Test seam. Default: createPlayback on hls.js. */
  makePlayback?: (video: HTMLVideoElement, api: PlaybackApi, profileId: number) => Playback;
  /** Test seam. Default: canPlayHere. */
  canPlay?: () => boolean;
}

function defaultPlayback(video: HTMLVideoElement, api: PlaybackApi, profileId: number): Playback {
  return createPlayback({
    api,
    engine: createHlsEngine(video),
    now: Date.now,
    setTimer: (fn, ms) => {
      const h = setTimeout(fn, ms);
      return () => clearTimeout(h);
    },
    profileId,
  });
}

const noop = () => {};

/** Back to where the viewer came from in this app; a player opened cold goes to the title. */
function useLeave(fallback: () => string): () => void {
  const navigate = useNavigate();
  return () => {
    const depth = (window.history.state as { _depth?: number } | null)?._depth;
    if (typeof depth === "number" && depth > 0) navigate(-1);
    else navigate(fallback(), { replace: true });
  };
}

/** A cue at or above the middle of the picture (the server's line:0 over text in the picture): not lifted with the controls. */
export function isTopCue(cue: Pick<VTTCue, "line" | "snapToLines">): boolean {
  return typeof cue.line === "number" && (cue.snapToLines ? cue.line >= 0 : cue.line <= 50);
}

export function PlayerPage(props: PlayerPageProps): JSX.Element {
  const params = useParams<{ id: string }>();
  const leave = useLeave(() => `/title/${params.id}`);
  if (!(props.canPlay ?? canPlayHere)()) {
    return (
      <main class="pl pl-message">
        <p role="alert">{t("player.unsupported")}</p>
        <Button onClick={leave}>{t("player.back")}</Button>
      </main>
    );
  }
  // A new id (the next episode) is a new player: the old one is stopped first.
  return (
    <Show when={params.id} keyed>
      {(id) => <Player itemId={Number(id)} makePlayback={props.makePlayback ?? defaultPlayback} />}
    </Show>
  );
}

function Player(props: { itemId: number; makePlayback: NonNullable<PlayerPageProps["makePlayback"]> }): JSX.Element {
  const session = useSession();
  const navigate = useNavigate();
  const [search] = useSearchParams<{ t?: string }>();
  const itemId = props.itemId;
  const startAt = Math.max(0, Math.floor(Number(untrack(() => search.t)) || 0));
  const profileId = session.profile()?.id ?? 0;
  const tv = session.tv;
  const hideSpoilers = () => hidesSpoilers(session.profile());

  // ---- the item: one request, shared with the playback's start() ----
  const [detail, setDetail] = createSignal<Detail | null>(null);
  let itemReq: Promise<Detail> | null = null;
  function loadItem(id: number): Promise<Detail> {
    if (id !== itemId) return tv.item(id);
    if (!itemReq) {
      const req = tv.item(id);
      itemReq = req;
      req.then(setDetail, () => {
        if (itemReq === req) itemReq = null; // a retry fetches again
      });
    }
    return itemReq;
  }

  // ---- settings: per browser, like the TV per device; the speed starts at 1× ----
  const stored = readPlayerSettings(storage);
  const [subtitleSize, setSubtitleSize] = createSignal<SubtitleSize>(stored.subtitleSize);
  const [subtitleBackground, setSubtitleBackground] = createSignal<SubtitleBackground>(stored.subtitleBackground);
  const [autoplay, setAutoplay] = createSignal(stored.autoplay);
  const [trailerAuto, setTrailerAuto] = createSignal(readTrailerAutoplay(storage));
  const [speed, setSpeed] = createSignal(1);

  let root: HTMLDivElement | undefined;
  const video = (
    <video
      class="pl-video"
      classList={{
        "pl-video--sub-small": subtitleSize() === "small",
        "pl-video--sub-large": subtitleSize() === "large",
        "pl-video--sub-box": subtitleBackground() === "box",
      }}
      playsinline
    />
  ) as HTMLVideoElement;
  const playback = props.makePlayback(video, { ...tv, item: loadItem }, profileId);
  const kind = () => playback.state().kind;

  // A cue the server put at the top (line:0, over text in the picture) must not be lifted with the controls.
  const [cueTop, setCueTop] = createSignal(false);
  {
    const tracks = video.textTracks as TextTrackList | undefined;
    if (tracks && typeof tracks.addEventListener === "function") {
      const watched = new Set<TextTrack>();
      const refresh = () => {
        let top = false;
        for (let i = 0; i < tracks.length && !top; i++) {
          const track = tracks[i];
          if (track.mode !== "showing" || !track.activeCues) continue;
          for (let j = 0; j < track.activeCues.length; j++) {
            if (isTopCue(track.activeCues[j] as VTTCue)) top = true;
          }
        }
        setCueTop(top);
      };
      const watch = () => {
        for (let i = 0; i < tracks.length; i++) {
          if (watched.has(tracks[i])) continue;
          watched.add(tracks[i]);
          tracks[i].addEventListener("cuechange", refresh);
        }
        refresh();
      };
      tracks.addEventListener("addtrack", watch);
      const removed = (e: Event) => {
        const track = (e as TrackEvent).track as TextTrack | null;
        if (track) {
          track.removeEventListener("cuechange", refresh);
          watched.delete(track);
        }
        refresh();
      };
      tracks.addEventListener("removetrack", removed);
      tracks.addEventListener("change", refresh); // subtitles switched off
      watch();
      onCleanup(() => {
        tracks.removeEventListener("addtrack", watch);
        tracks.removeEventListener("removetrack", removed);
        tracks.removeEventListener("change", refresh);
        for (const track of watched) track.removeEventListener("cuechange", refresh);
        watched.clear();
      });
    }
  }

  let stopped = false;
  function stopOnce(): void {
    if (stopped) return;
    stopped = true;
    void playback.stop();
  }
  onCleanup(stopOnce);
  window.addEventListener("pagehide", stopOnce);
  onCleanup(() => window.removeEventListener("pagehide", stopOnce));

  const leave = useLeave(() => `/title/${detail()?.seriesId ?? itemId}`);

  void loadItem(itemId).catch(noop); // a failure shows up as the playback's failed state
  void playback.start(itemId, startAt);

  // ---- position clock (the engine's time is not reactive) ----
  const [pos, setPos] = createSignal(playback.position());
  const [dur, setDur] = createSignal(playback.duration());
  const [buffered, setBuffered] = createSignal(0);
  function bufferedEnd(at: number): number {
    try {
      const b = video.buffered;
      const now = video.currentTime;
      for (let i = 0; i < b.length; i++) if (b.start(i) <= now + 0.5 && b.end(i) >= now) return at + b.end(i) - now;
    } catch {
      /* no media */
    }
    return at;
  }
  const autoSkip = createAutoSkip();
  function sample(): void {
    const p = playback.position();
    setPos(p);
    setDur(playback.duration() || detail()?.durationS || 0);
    setBuffered(bufferedEnd(p));
    // A recap reached later (a seek back to the start). Only while playing: the session ignores a
    // seek while it loads, and the recap would count as skipped.
    const to = kind() === "playing" ? autoSkip.check(detail()?.segments, p, dur()) : undefined;
    if (to !== undefined) {
      seekTo(to);
      showNotice(t("player.skipped.recap"));
    }
  }
  const ticker = setInterval(sample, TICK_MS);
  onCleanup(() => clearInterval(ticker));

  const [scrub, setScrub] = createSignal<number | null>(null);
  const shownPos = () => scrub() ?? pos();
  function seekTo(s: number): void {
    const d = dur();
    const to = Math.max(0, d > 0 ? Math.min(s, d) : s);
    setScrub(null);
    setPos(to); // no flash back to the old position before the next tick
    void playback.seekTo(to);
  }
  const seekBy = (delta: number) => seekTo(playback.position() + delta);

  // ---- panels: one at a time ----
  const [panel, setPanel] = createSignal<"audio" | "settings" | null>(null);
  const panelButton = (p: "audio" | "settings") => root?.querySelector<HTMLElement>(`[aria-controls="${p === "audio" ? AUDIO_PANEL_ID : SETTINGS_PANEL_ID}"]`);
  /** Like the TV: on the chosen audio track, or the first setting (Subtitle size, never the Autoplay switch). */
  function focusInPanel(p: "audio" | "settings"): void {
    const el = root?.querySelector<HTMLElement>(`#${p === "audio" ? AUDIO_PANEL_ID : SETTINGS_PANEL_ID}`);
    const chosen = p === "audio" ? el?.querySelector<HTMLElement>('[role="radio"][aria-checked="true"]') : null;
    (chosen ?? el?.querySelector<HTMLElement>("button"))?.focus();
  }
  function openPanel(p: "audio" | "settings"): void {
    setPanel(p);
    focusInPanel(p);
  }
  /** Closes the open panel; focus goes back to its button. */
  function closePanel(): void {
    const was = panel();
    if (!was) return;
    setPanel(null);
    panelButton(was)?.focus();
  }
  const togglePanel = (p: "audio" | "settings") => (panel() === p ? closePanel() : openPanel(p));

  // ---- controls visibility ----
  const [visible, setVisible] = createSignal(true);
  let hideTimer: ReturnType<typeof setTimeout> | undefined;
  function showControls(): void {
    setVisible(true);
    clearTimeout(hideTimer);
    hideTimer = setTimeout(() => {
      if (kind() === "playing" && !panel() && scrub() === null) setVisible(false);
    }, HIDE_CONTROLS_MS);
  }
  onCleanup(() => clearTimeout(hideTimer));
  createEffect(on(kind, showControls));

  // ---- volume and fullscreen ----
  const [muted, setMuted] = createSignal(false);
  function toggleMute(): void {
    video.muted = !video.muted;
    setMuted(video.muted);
  }
  const [fullscreen, setFullscreen] = createSignal(false);
  const onFullscreenChange = () => setFullscreen(document.fullscreenElement === root);
  document.addEventListener("fullscreenchange", onFullscreenChange);
  onCleanup(() => document.removeEventListener("fullscreenchange", onFullscreenChange));
  function enterFullscreen(): Promise<void> {
    try {
      return root?.requestFullscreen?.({ navigationUI: "hide" }) ?? Promise.resolve();
    } catch (e) {
      return Promise.reject(e);
    }
  }
  function exitFullscreen(): void {
    try {
      void document.exitFullscreen?.().catch(noop);
    } catch {
      /* best effort */
    }
  }
  const toggleFullscreen = () => (document.fullscreenElement ? exitFullscreen() : void enterFullscreen().catch(noop));

  onMount(() => {
    // A phone: full screen and landscape, both best effort (the browser may refuse either).
    if (!window.matchMedia?.("(pointer: coarse)").matches) return;
    const orientation = screen.orientation as ScreenOrientation & { lock?: (o: string) => Promise<void> };
    enterFullscreen()
      .catch(noop)
      .then(() => orientation?.lock?.("landscape"))
      .catch(noop);
    onCleanup(() => {
      try {
        orientation?.unlock?.();
      } catch {
        /* best effort */
      }
    });
  });

  // ---- tracks ----
  const [pending, setPending] = createSignal<{ audio: number | null; sub: number | null } | null>(null);
  createEffect(on(playback.decision, () => setPending(null), { defer: true }));
  const currentAudio = (): number | null => {
    const p = pending();
    if (p) return p.audio;
    const d = playback.decision();
    return d && d.audioIndex >= 0 ? d.audioIndex : null;
  };
  const currentSub = (): number | null => {
    const p = pending();
    if (p) return p.sub;
    const d = playback.decision();
    return d && d.subtitle ? d.subtitleIndex : null;
  };
  // Whether the title has a choice of its own on the server (what "Use profile default" undoes).
  const [ownChoice, setOwnChoice] = createSignal<boolean | null>(null);
  const hasOwnChoice = () => ownChoice() ?? detail()?.tracks?.source === "title";
  function chooseTracks(audio: number | null, sub: number | null): void {
    const k = kind();
    if (k !== "playing" && k !== "paused" && k !== "ended") return; // the session ignores it then
    if (audio === currentAudio() && sub === currentSub()) return;
    setPending({ audio, sub });
    void playback.changeTracks(audio, sub);
    // Remembered for this title on the server, in the background: playback never waits for it.
    const choice = trackChoice(detail(), audio, sub);
    // Signed out: the session takes over; anything else is a short notice.
    if (choice) {
      setOwnChoice(true);
      tv.trackChoice(itemId, choice).catch(choiceFailed);
    }
  }
  function choiceFailed(e: unknown): void {
    if (!session.handleAuthError(e)) showNotice(t("tracks.choiceNotSaved"));
  }
  let resetting = false;
  /** "Use profile default": forget the title's choice, then play the tracks the server picks now. */
  async function resetTracks(): Promise<void> {
    if (resetting) return;
    resetting = true;
    try {
      await tv.clearTrackChoice(itemId);
    } catch (e) {
      choiceFailed(e);
      resetting = false;
      return;
    }
    setOwnChoice(false); // the server no longer has a choice for the title
    try {
      const d = await tv.item(itemId);
      setDetail(d);
      const tr = d.tracks;
      const k = kind();
      if (tr && (k === "playing" || k === "paused" || k === "ended") && (tr.audioIndex !== currentAudio() || tr.subtitleIndex !== currentSub())) {
        setPending({ audio: tr.audioIndex, sub: tr.subtitleIndex });
        void playback.changeTracks(tr.audioIndex, tr.subtitleIndex);
      }
    } catch (e) {
      choiceFailed(e);
    } finally {
      resetting = false;
      // The button is gone and the reloaded tracks are new elements: keep the focus in the panel.
      if (panel() === "audio") focusInPanel("audio");
    }
  }
  const [notice, setNotice] = createSignal<string | null>(null);
  let noticeTimer: ReturnType<typeof setTimeout> | undefined;
  function showNotice(text: string): void {
    clearTimeout(noticeTimer);
    setNotice(text);
    noticeTimer = setTimeout(() => setNotice(null), NOTICE_MS);
  }
  onCleanup(() => clearTimeout(noticeTimer));

  // A start inside a certain recap opens right after it: it counts as skipped (going back into
  // it plays it), and the notice says so once the episode plays.
  let recapStartShown = false;
  createEffect(
    on(kind, (k) => {
      const s = k === "playing" ? playback.startSkip() : null;
      if (!s) return;
      autoSkip.mark(s);
      if (recapStartShown) return;
      recapStartShown = true;
      showNotice(t("player.skipped.recap"));
    }),
  );

  // ---- next episode, end, failure ----
  const nextItem = () => {
    const d = detail();
    return d?.kind === "episode" ? (d.nextEpisode ?? null) : null;
  };
  // The card shows from showAt (the credits start), the autoplay fill from countdownAt. At the end
  // the position may stop just short of the duration: ended counts as past both.
  const card = () => nextCard(detail()?.segments, dur());
  const showNext = createMemo(() => {
    const k = kind();
    return !!nextItem() && dur() > 0 && (k === "ended" || ((k === "playing" || k === "paused") && pos() >= card().showAt));
  });
  // Past countdownAt, whatever the state: loading or retrying there freezes the fill, it does not reset it.
  const pastCountdownAt = createMemo(() => !!nextItem() && dur() > 0 && (kind() === "ended" || pos() >= card().countdownAt));
  const countdownOn = createMemo(() => showNext() && pastCountdownAt());
  // A certain recap is skipped by itself; when the viewer goes back into it, it plays (no button).
  const skip = createMemo(() => {
    const s = skippable(detail()?.segments, pos(), dur());
    return s?.kind === "recap" && s.auto ? undefined : s;
  });
  // Autoplay: the Next button fills (a CSS animation) while this countdown runs; full = the next episode.
  const countdown = createCountdown({ durationMs: AUTOPLAY_COUNTDOWN_S * 1000, onDone: () => playNext() });
  onCleanup(() => countdown.reset());
  const [fill, setFill] = createSignal<NextFill | null>(null);
  // Said once to screen readers when the fill starts from empty (not again on every resume).
  const [announce, setAnnounce] = createSignal("");
  createEffect(() => {
    // Seeking back before countdownAt, or autoplay off: back to empty, no fill.
    if (!pastCountdownAt() || !autoplay()) {
      countdown.reset();
      setFill(null);
      setAnnounce("");
      return;
    }
    // It runs only while playing or ended and no panel is open (the card is hidden then); paused,
    // loading or retrying freeze it where it is, and it resumes from there.
    const k = kind();
    if ((k === "playing" || k === "ended") && !panel()) countdown.run();
    else countdown.pause();
    setFill({ progress: countdown.progress(), running: countdown.running() });
    if (countdown.running() && !untrack(announce)) setAnnounce(t("player.next.announce", { n: AUTOPLAY_COUNTDOWN_S }));
  });
  let leaving = false;
  function playNext(): void {
    const n = nextItem();
    if (!n || leaving) return;
    leaving = true;
    stopOnce();
    navigate(playHref(n, resumeAt(n.progress)), { replace: true });
  }
  const skipProp = () => {
    const s = skip();
    if (!s || showNext() || panel()) return undefined; // the card and the panel sit where the button is
    return { kind: s.kind as "intro" | "recap", onSkip: () => seekTo(s.endS ?? dur()) };
  };
  function exit(): void {
    stopOnce();
    leave();
  }
  const errorCode = (): string | null => {
    const s = playback.state();
    return s.kind === "failed" && s.code !== "unauthorized" && s.code !== "user_unauthorized" ? s.code : null;
  };
  createEffect(
    on(playback.state, (s) => {
      if (s.kind === "ended") {
        // With a next episode the card stays: autoplay finishes its fill, else it waits for a click.
        if (!nextItem()) exit();
      } else if (s.kind === "failed") {
        setPanel(null);
        if (errorCode() !== null) return; // shown in place
        // Signed out, or the profile session is gone: the session takes over and
        // brings the viewer back here, at this point, afterwards.
        navigate(`/watch/${itemId}?t=${Math.floor(playback.position())}`, { replace: true });
        session.handleAuthError(new ApiError(401, s.code));
      }
    }),
  );
  function retry(): void {
    void playback.start(itemId, playback.position(), { skipRecap: false });
  }

  // ---- keyboard ----
  function onKey(e: KeyboardEvent): void {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const target = e.target as HTMLElement | null;
    const onButton = target?.tagName === "BUTTON";
    if (target?.tagName === "INPUT" && (target as HTMLInputElement).type !== "range") return;
    showControls();
    if (e.key === "Escape") {
      e.preventDefault();
      if (panel()) closePanel();
      else if (document.fullscreenElement) exitFullscreen();
      else exit();
      return;
    }
    if (kind() === "failed") return; // the error's buttons
    switch (e.key) {
      case " ":
        if (onButton) return; // Space presses the focused button
        break;
      case "k":
      case "K":
        break;
      case "ArrowLeft":
      case "ArrowRight":
        if (target?.closest(".pl-panel")) return; // in a panel the arrows are not for the video
        e.preventDefault();
        seekBy(e.key === "ArrowLeft" ? -SEEK_KEY_S : SEEK_KEY_S);
        return;
      case "f":
      case "F":
        e.preventDefault();
        toggleFullscreen();
        return;
      case "m":
      case "M":
        e.preventDefault();
        toggleMute();
        return;
      default:
        return;
    }
    e.preventDefault();
    playback.togglePause();
  }
  window.addEventListener("keydown", onKey);
  onCleanup(() => window.removeEventListener("keydown", onKey));

  /** A click on the picture: shows the controls when hidden, else closes the panel or (mouse) pauses. */
  function onPictureClick(): void {
    if (!visible()) return showControls();
    if (panel()) {
      closePanel();
      return showControls();
    }
    if (window.matchMedia?.("(pointer: coarse)").matches) {
      clearTimeout(hideTimer);
      setVisible(false);
      return;
    }
    playback.togglePause();
    showControls();
  }

  const title = () => {
    const d = detail();
    if (!d) return "";
    return d.kind === "episode" ? d.seriesTitle || d.title : d.title;
  };
  const subtitle = () => {
    const d = detail();
    if (d?.kind !== "episode") return undefined;
    const name = d.title || t("player.episode", { n: d.episode ?? "" });
    const code = [d.season != null ? `S${d.season}` : "", d.episode != null ? `E${d.episode}` : ""].filter(Boolean).join(" · ");
    return { code, name };
  };

  return (
    <div
      ref={root}
      class="pl"
      classList={{ "pl-idle": !visible(), "pl-cue-top": cueTop() }}
      data-testid="player"
      onPointerMove={showControls}
      onPointerDown={showControls}
    >
      {video}
      <div class="pl-picture" onClick={onPictureClick} />
      <Show when={kind() === "loading"}>
        <div class="pl-status">
          <Spinner />
        </div>
      </Show>
      <Show when={notice()}>
        {(text) => (
          <div class="pl-notice" role="status">
            {text()}
          </div>
        )}
      </Show>
      <Show when={kind() === "retrying"}>
        <div class="pl-status" role="status">
          {t("player.retrying")}
        </div>
      </Show>

      <Show
        when={errorCode()}
        fallback={
          <Controls
            visible={visible()}
            title={title()}
            subtitle={subtitle()}
            position={shownPos()}
            buffered={scrub() === null ? buffered() : shownPos()}
            duration={dur()}
            playing={kind() === "playing" || kind() === "loading"}
            muted={muted()}
            fullscreen={fullscreen()}
            panel={panel()}
            skip={skipProp()}
            onBack={exit}
            onPlayPause={() => playback.togglePause()}
            onSeekBy={seekBy}
            onScrub={setScrub}
            onSeek={seekTo}
            onMute={toggleMute}
            onFullscreen={toggleFullscreen}
            onPanel={togglePanel}
          >
            <Show when={panel() === "audio"}>
              <AudioPanel
                audio={detail()?.audio ?? []}
                subtitles={detail()?.subtitles ?? []}
                audioIndex={currentAudio()}
                subtitleIndex={currentSub()}
                onAudio={(a) => chooseTracks(a, currentSub())}
                onSubtitle={(s) => chooseTracks(currentAudio(), s)}
                onReset={hasOwnChoice() ? () => void resetTracks() : undefined}
              />
            </Show>
            <Show when={panel() === "settings"}>
              <SettingsPanel
                decision={playback.decision()}
                subtitleSize={subtitleSize()}
                subtitleBackground={subtitleBackground()}
                speed={speed()}
                autoplay={autoplay()}
                trailerAutoplay={trailerAuto()}
                onSubtitleSize={(v) => {
                  setSubtitleSize(v);
                  savePlayerSetting(storage, "subtitleSize", v);
                }}
                onSubtitleBackground={(v) => {
                  setSubtitleBackground(v);
                  savePlayerSetting(storage, "subtitleBackground", v);
                }}
                onSpeed={(r) => {
                  setSpeed(r);
                  video.defaultPlaybackRate = r; // survives the reload of a new session
                  video.playbackRate = r;
                }}
                onAutoplay={(v) => {
                  setAutoplay(v);
                  savePlayerSetting(storage, "autoplay", v);
                }}
                onTrailerAutoplay={(v) => {
                  setTrailerAuto(v);
                  saveTrailerAutoplay(storage, v);
                }}
              />
            </Show>
          </Controls>
        }
      >
        {(code) => (
          <div class="pl-message">
            <p role="alert">{errorText(code())}</p>
            <div class="pl-message-buttons">
              <Button onClick={retry}>{t("common.retry")}</Button>
              <Button variant="outline" onClick={exit}>
                {t("player.back")}
              </Button>
            </div>
          </div>
        )}
      </Show>

      {/* Outside the controls: stays while they hide. */}
      <Show when={showNext() && !panel() && nextItem()}>
        {(n) => (
          <NextEpisode
            item={n()}
            stillUrl={imageUrl(tv, n().images.still, spoilerHidden(n(), hideSpoilers()) ? 248 : 960)}
            spoiler={spoilerHidden(n(), hideSpoilers())}
            fill={autoplay() && countdownOn() ? fill() : null}
            onPlay={playNext}
          />
        )}
      </Show>
      <div class="sr-only" role="status" data-testid="pl-next-announce">
        {announce()}
      </div>
    </div>
  );
}
