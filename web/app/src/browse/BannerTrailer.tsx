// The trailer in the title page's banner: by itself (muted, after a moment) when allowed, or with
// sound from the Trailer button. It covers the picture like .banner-bg and fades in once it really
// plays; at its end, or on any failure, it fades back to the picture without a message. Leaving
// the page (also for the player) or hiding the tab stops it, which ends a local trailer's session.
import { createSignal, onCleanup, onMount, Show, type JSX } from "solid-js";
import type { TvApi } from "@yomiwatch/sdk/api/tv";
import { storage } from "@yomiwatch/sdk/storage";
import { readTrailerAutoplay, startTrailer, trailerAutoplay, TRAILER_DELAY_MS, type StartedTrailer } from "@yomiwatch/sdk/player/trailer";
import { t } from "../i18n";
import { loadTrailerVideo } from "./trailerVideo";

/** How long the fade between picture and trailer takes (matches .banner-trailer in browse.css). */
const FADE_MS = 600;

/** Whether a trailer may start by itself now: the server allows it (Detail.trailer.autoplay) and so does this browser. */
export function mayAutoplayTrailer(server = true): boolean {
  const reducedMotion = window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches ?? false;
  const saveData = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection?.saveData;
  return trailerAutoplay({ setting: readTrailerAutoplay(storage), server, reducedMotion, saveData });
}

export interface BannerTrailer {
  /** The <video> over the picture and the sound button; render inside the banner. */
  view: () => JSX.Element;
  /** The Trailer button: plays it with sound, or restarts it with sound when it plays muted. */
  playWithSound: () => void;
}

export function createBannerTrailer(opts: {
  tv: TvApi;
  itemId: number;
  position: () => string | undefined;
  /** The server lets it start by itself (Detail.trailer.autoplay; absent: yes). */
  autoplay?: boolean;
}): BannerTrailer {
  const [playing, setPlaying] = createSignal(false);
  const [muted, setMuted] = createSignal(true);
  let video: HTMLVideoElement | undefined;
  let started: StartedTrailer | null = null;
  let teardown: (() => void) | null = null;
  let fadeTimer: ReturnType<typeof setTimeout> | undefined;
  let fading: (() => void) | null = null;
  // Bumped by every start and stop: a slower startTrailer() answer for an older one is dropped.
  let run = 0;
  let delay: ReturnType<typeof setTimeout> | undefined;

  /** Stops the trailer: at once (`fade` false), or after fading back to the picture. */
  function stop(fade: boolean) {
    run++;
    setPlaying(false);
    started?.stop();
    started = null;
    // A fade still running ends now.
    clearTimeout(fadeTimer);
    fading?.();
    fading = null;
    const down = teardown;
    teardown = null;
    if (!down) return;
    if (!fade) {
      down();
      return;
    }
    fading = down;
    fadeTimer = setTimeout(() => {
      fading = null;
      down();
    }, FADE_MS);
  }

  function play(v: HTMLVideoElement) {
    const p = v.play() as Promise<void> | undefined;
    p?.catch((e: unknown) => {
      // With sound not allowed (no user gesture left after the request): muted, as a fallback.
      if (e instanceof DOMException && e.name === "NotAllowedError" && !v.muted) {
        v.muted = true;
        setMuted(true);
        (v.play() as Promise<void> | undefined)?.catch(() => stop(true));
      } else if (!(e instanceof DOMException && e.name === "AbortError")) {
        stop(true);
      }
    });
  }

  async function start(withSound: boolean) {
    stop(false);
    const my = run;
    setMuted(!withSound);
    let s: StartedTrailer;
    try {
      s = await startTrailer(opts.tv, opts.itemId);
    } catch {
      return; // trailer_unavailable or anything else: the picture stays
    }
    if (my !== run || !video) {
      s.stop();
      return;
    }
    started = s;
    const v = video;
    v.muted = !withSound;
    teardown = loadTrailerVideo(v, s.url, () => {
      if (my === run) stop(true);
    });
    play(v);
  }

  function playWithSound() {
    clearTimeout(delay);
    if (playing() && video) {
      video.currentTime = 0;
      video.muted = false;
      setMuted(false);
      play(video);
      return;
    }
    void start(true);
  }

  function toggleMute() {
    if (!video) return;
    const m = !muted();
    video.muted = m;
    setMuted(m);
  }

  const onVisibility = () => {
    if (document.hidden) stop(false);
  };
  onMount(() => {
    document.addEventListener("visibilitychange", onVisibility);
    if (mayAutoplayTrailer(opts.autoplay !== false)) {
      delay = setTimeout(() => {
        if (!document.hidden && !started) void start(false);
      }, TRAILER_DELAY_MS);
    }
  });
  onCleanup(() => {
    clearTimeout(delay);
    document.removeEventListener("visibilitychange", onVisibility);
    stop(false);
  });

  const view = () => (
    <>
      <video
        ref={video}
        class="banner-trailer"
        classList={{ "banner-trailer-on": playing() }}
        style={{ "object-position": opts.position() }}
        muted
        playsinline
        preload="none"
        aria-hidden="true"
        tabindex={-1}
        onPlaying={() => {
          if (teardown) setPlaying(true);
        }}
        onEnded={() => stop(true)}
        onError={() => {
          if (teardown) stop(true);
        }}
      />
      <Show when={playing()}>
        <button
          type="button"
          class="banner-sound"
          aria-label={muted() ? t("detail.soundOn") : t("detail.soundOff")}
          title={muted() ? t("detail.soundOn") : t("detail.soundOff")}
          onClick={toggleMute}
        >
          <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M4 9.5h3.5L12 5.5v13l-4.5-4H4z" fill="currentColor" />
            <Show when={muted()} fallback={<path d="M15.5 9a4 4 0 0 1 0 6M18 6.5a7.5 7.5 0 0 1 0 11" />}>
              <path d="M16 9.5l5 5M21 9.5l-5 5" />
            </Show>
          </svg>
        </button>
      </Show>
    </>
  );

  return { view, playWithSound };
}
