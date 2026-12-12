// /watch/:id?t=<seconds>: the full-window player. Every playback decision
// (sessions, progress, seeking, tracks, recovery) lives in core/player/session;
// this page maps the pointer, the keyboard and the playback state to the UI.
import { useNavigate, useParams, useSearchParams } from "@solidjs/router";
import { createEffect, createMemo, createSignal, on, onCleanup, onMount, Show, untrack, type JSX } from "solid-js";
import { ApiError } from "@yomiwatch/sdk/api/errors";
import { resumeAt } from "@yomiwatch/sdk/api/items";
import type { Detail } from "@yomiwatch/sdk/api/types";
import { createHlsEngine } from "@yomiwatch/sdk/player/hlsAdapter";
import { createAutoSkip, nextCard, skippable } from "@yomiwatch/sdk/player/segments";
import { createPlayback, type Playback, type PlaybackApi } from "@yomiwatch/sdk/player/session";
import { playHref } from "../browse/load";
import { trackChoice } from "../household/languages";
import { errorText, t } from "../i18n";
import { useSession } from "../state/session";
import { Button } from "../ui/Button";
import { Spinner } from "../ui/Spinner";
import { canPlayHere } from "./caps";
import { Controls } from "./Controls";
import { TrackMenu } from "./TrackMenu";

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

  let root: HTMLDivElement | undefined;
  const video = (<video class="pl-video" playsinline />) as HTMLVideoElement;
  const playback = props.makePlayback(video, { ...tv, item: loadItem }, profileId);
  const kind = () => playback.state().kind;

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
    const to = autoSkip.check(detail()?.segments, p, dur());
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

  // ---- controls visibility ----
  const [menuOpen, setMenuOpen] = createSignal(false);
  const [visible, setVisible] = createSignal(true);
  let hideTimer: ReturnType<typeof setTimeout> | undefined;
  function showControls(): void {
    setVisible(true);
    clearTimeout(hideTimer);
    hideTimer = setTimeout(() => {
      if (kind() === "playing" && !menuOpen() && scrub() === null) setVisible(false);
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
  function chooseTracks(audio: number | null, sub: number | null): void {
    const k = kind();
    if (k !== "playing" && k !== "paused" && k !== "ended") return; // the session ignores it then
    if (audio === currentAudio() && sub === currentSub()) return;
    setPending({ audio, sub });
    void playback.changeTracks(audio, sub);
    // Remembered for this title on the server, in the background: playback never waits for it.
    const choice = trackChoice(detail(), audio, sub);
    // Signed out: the session takes over; anything else is a short notice.
    if (choice)
      tv.trackChoice(itemId, choice).catch((e: unknown) => {
        if (!session.handleAuthError(e)) showNotice(t("tracks.choiceNotSaved"));
      });
  }
  const [notice, setNotice] = createSignal<string | null>(null);
  let noticeTimer: ReturnType<typeof setTimeout> | undefined;
  function showNotice(text: string): void {
    clearTimeout(noticeTimer);
    setNotice(text);
    noticeTimer = setTimeout(() => setNotice(null), NOTICE_MS);
  }
  onCleanup(() => clearTimeout(noticeTimer));

  // ---- next episode, end, failure ----
  const nextItem = () => {
    const d = detail();
    return d?.kind === "episode" ? (d.nextEpisode ?? null) : null;
  };
  // countdownAt, not showAt: the web app has no countdown, so Next appears when it would start (credits start if certain, else 30 s before the end).
  const showNext = createMemo(() => {
    const k = kind();
    return !!nextItem() && dur() > 0 && pos() >= nextCard(detail()?.segments, dur()).countdownAt && (k === "playing" || k === "paused" || k === "ended");
  });
  // A certain recap is skipped by itself; when the viewer goes back into it, it plays (no button).
  const skip = createMemo(() => {
    const s = skippable(detail()?.segments, pos(), dur());
    return s?.kind === "recap" && s.auto ? undefined : s;
  });
  function playNext(): void {
    const n = nextItem();
    if (!n) return;
    stopOnce();
    navigate(playHref(n, resumeAt(n.progress)), { replace: true });
  }
  const skipProp = () => {
    const s = skip();
    if (!s || showNext()) return undefined;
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
        if (nextItem()) playNext();
        else exit();
      } else if (s.kind === "failed") {
        setMenuOpen(false);
        if (errorCode() !== null) return; // shown in place
        // Signed out, or the profile session is gone: the session takes over and
        // brings the viewer back here, at this point, afterwards.
        navigate(`/watch/${itemId}?t=${Math.floor(playback.position())}`, { replace: true });
        session.handleAuthError(new ApiError(401, s.code));
      }
    }),
  );
  function retry(): void {
    void playback.start(itemId, playback.position());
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
      if (document.fullscreenElement) exitFullscreen();
      else if (menuOpen()) setMenuOpen(false);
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

  /** A click on the picture: shows the controls when hidden, else closes the menu or (mouse) pauses. */
  function onPictureClick(): void {
    if (!visible()) return showControls();
    if (menuOpen()) {
      setMenuOpen(false);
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
      classList={{ "pl-idle": !visible() }}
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
            menuOpen={menuOpen()}
            showNext={showNext()}
            skip={skipProp()}
            onBack={exit}
            onPlayPause={() => playback.togglePause()}
            onSeekBy={seekBy}
            onScrub={setScrub}
            onSeek={seekTo}
            onMute={toggleMute}
            onFullscreen={toggleFullscreen}
            onMenu={() => setMenuOpen((o) => !o)}
            onNext={playNext}
          >
            <Show when={menuOpen()}>
              <TrackMenu
                audio={detail()?.audio ?? []}
                subtitles={detail()?.subtitles ?? []}
                audioIndex={currentAudio()}
                subtitleIndex={currentSub()}
                onAudio={(a) => chooseTracks(a, currentSub())}
                onSubtitle={(s) => chooseTracks(currentAudio(), s)}
                quality={playback.decision()?.quality ?? null}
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
    </div>
  );
}
