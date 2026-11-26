// Full-screen QR scanner (mobile): the camera looks for the code on the TV.
// Every camera track is stopped when a code is found, on close, on unmount and on pagehide.
import { createSignal, onCleanup, onMount, Show, type JSX } from "solid-js";
import { t } from "../i18n";
import { createDetector, type Detect } from "../scan/detect";
import { scanLoop } from "../scan/loop";
import "./scanner.css";

type Status = "looking" | "denied" | "missing" | "failed";

export function Scanner(props: {
  onCode(code: string): void;
  onClose(): void;
  getUserMedia?: (c: MediaStreamConstraints) => Promise<MediaStream>;
  detector?: () => Promise<Detect>;
}): JSX.Element {
  const [status, setStatus] = createSignal<Status>("looking");
  const [foreign, setForeign] = createSignal(false);
  let video!: HTMLVideoElement;
  let stream: MediaStream | null = null;
  let stopLoop = () => {};
  let gone = false;
  let foreignTimer: ReturnType<typeof setTimeout> | undefined;

  function release() {
    gone = true;
    stopLoop();
    stopLoop = () => {};
    clearTimeout(foreignTimer);
    for (const track of stream?.getTracks() ?? []) track.stop();
    if (video) video.srcObject = null;
  }

  const getUserMedia =
    props.getUserMedia ?? ((c: MediaStreamConstraints) => {
      const md = typeof navigator === "undefined" ? undefined : navigator.mediaDevices;
      return md?.getUserMedia ? md.getUserMedia(c) : Promise.reject(new DOMException("no camera", "NotFoundError"));
    });

  onMount(() => {
    window.addEventListener("pagehide", release);
    void (async () => {
      let s: MediaStream;
      try {
        s = await getUserMedia({ video: { facingMode: { ideal: "environment" } }, audio: false });
      } catch (e) {
        const name = e instanceof DOMException ? e.name : "";
        setStatus(name === "NotAllowedError" || name === "SecurityError" ? "denied" : name === "NotFoundError" || name === "OverconstrainedError" ? "missing" : "failed");
        return;
      }
      stream = s;
      // Closed while the camera was starting: do not keep it.
      if (gone) return release();
      video.srcObject = s;
      void video.play?.()?.catch?.(() => {});
      let detect: Detect;
      try {
        detect = await (props.detector ?? createDetector)();
      } catch {
        release();
        setStatus("failed");
        return;
      }
      if (gone) return;
      stopLoop = scanLoop({
        source: video,
        detect,
        setTimer: (fn, ms) => {
          const id = setTimeout(fn, ms);
          return () => clearTimeout(id);
        },
        onCode: (code) => {
          release();
          props.onCode(code);
        },
        onForeign: () => {
          setForeign(true);
          clearTimeout(foreignTimer);
          foreignTimer = setTimeout(() => setForeign(false), 2500);
        },
      });
    })();
  });
  onCleanup(() => {
    window.removeEventListener("pagehide", release);
    release();
  });

  function close() {
    release();
    props.onClose();
  }

  const message = () => {
    const s = status();
    return s === "denied" ? t("scan.denied") : s === "missing" ? t("scan.missing") : s === "failed" ? t("scan.failed") : null;
  };

  return (
    <div class="scanner" role="dialog" aria-modal="true" aria-labelledby="scanner-title">
      <video ref={video} class="scanner-video" autoplay muted playsinline />
      <Show when={!message()}>
        <div class="scanner-frame" aria-hidden="true">
          <span class="scanner-corner scanner-tl" />
          <span class="scanner-corner scanner-tr" />
          <span class="scanner-corner scanner-bl" />
          <span class="scanner-corner scanner-br" />
        </div>
      </Show>
      <div class="scanner-top">
        <button type="button" class="scanner-close" aria-label={t("common.close")} onClick={close}>
          <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
            <path d="M6 6l12 12M18 6L6 18" />
          </svg>
        </button>
        <h1 id="scanner-title">{t("scan.title")}</h1>
      </div>
      <Show
        when={message()}
        fallback={
          <>
            <p class="scanner-hint">{t("scan.hint")}</p>
            <div class="scanner-status" role="status">
              <span class="scanner-pill">{foreign() ? t("scan.foreign") : t("scan.looking")}</span>
            </div>
          </>
        }
      >
        {(m) => (
          <p class="scanner-problem" role="alert">
            {m()}
          </p>
        )}
      </Show>
      <div class="scanner-bottom">
        <button type="button" class="scanner-manual" onClick={close}>
          {t("scan.manual")}
        </button>
        <span class="scanner-note">{t("scan.note")}</span>
      </div>
    </div>
  );
}
