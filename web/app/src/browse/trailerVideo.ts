// Loads a trailer's HLS stream into a <video>: native HLS where the browser has it (Safari),
// hls.js elsewhere. Thin on purpose (needs real media): the title page's trailer logic is
// tested with this module mocked.
import Hls, { Events } from "hls.js";

/** Loads `url` into `video`; `onFail` runs once on a fatal error. Returns the teardown. */
export function loadTrailerVideo(video: HTMLVideoElement, url: string, onFail: () => void): () => void {
  let hls: Hls | null = null;
  if (!video.canPlayType("application/vnd.apple.mpegurl") && Hls.isSupported()) {
    // A local trailer is an EVENT playlist while ffmpeg runs, which hls.js treats as live: start at 0, not the edge.
    hls = new Hls({ startPosition: 0, maxBufferLength: 30, enableWorker: true });
    hls.on(Events.ERROR, (_, data) => {
      if (data.fatal) onFail();
    });
    hls.attachMedia(video);
    hls.loadSource(url);
  } else {
    video.src = url;
  }
  return () => {
    hls?.destroy();
    hls = null;
    video.removeAttribute("src");
    video.load();
  };
}
