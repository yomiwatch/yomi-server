// "Audio & subtitles" on the title page: the panel of its button. On a wide screen a panel fixed
// next to the button, below it or above it (where it fits), as high as the room there and
// scrolling inside, audio and subtitles side by side; it flips upward only when the room below is
// small, and never over the page header. On a phone a bottom sheet (Dialog).
// Keyboard: focus starts on the chosen track, Escape and the close button close and return to the
// button, Tab out of the panel closes it. The player has its own menu (TrackMenu); the labels are
// shared. The choices are kept (Index) when the tracks reload after a pick, so the focus stays.
import { createSignal, createUniqueId, Index, onCleanup, onMount, Show, type JSX } from "solid-js";
import type { AudioTrack, SubtitleTrack } from "@yomiwatch/sdk/api/types";
import { t } from "../i18n";
import { audioLabel, subtitleLabel } from "../player/TrackMenu";
import { Dialog } from "../ui/Dialog";

/** Room kept to the viewport's edges, and between the button and the panel. */
const MARGIN = 12;
const GAP = 8;

export interface Placement {
  up: boolean;
  /** Fixed top (opening below) or bottom (opening upward) in px; the other is null. */
  top: number | null;
  bottom: number | null;
  left: number;
  maxHeight: number;
}

/** Below this much room under the button the panel may flip upward (if it doesn't fit below). */
const ENOUGH_BELOW = 240;

/**
 * Where the panel goes: below the button, unless the room there is under ENOUGH_BELOW and too
 * small for the panel while there is more room above; then above it, but never higher than
 * `headerBottom` (the page header's bottom edge in the viewport, 0 when it is out of view). Its
 * height is limited to the room on the chosen side (it scrolls inside), and it is moved left as
 * far as needed to stay inside the viewport.
 */
export function placePanel(
  button: { top: number; bottom: number; left: number },
  panel: { width: number; height: number },
  view: { width: number; height: number },
  headerBottom = 0,
): Placement {
  const below = view.height - button.bottom - GAP - MARGIN;
  const above = button.top - GAP - Math.max(MARGIN, headerBottom);
  const up = below < Math.min(panel.height, ENOUGH_BELOW) && above > below;
  const width = Math.min(panel.width, view.width - 2 * MARGIN);
  const left = Math.max(MARGIN, Math.min(button.left, view.width - MARGIN - width));
  return up
    ? { up, top: null, bottom: view.height - button.top + GAP, left, maxHeight: Math.max(0, above) }
    : { up, top: button.bottom + GAP, bottom: null, left, maxHeight: Math.max(0, below) };
}

const PHONE = "(max-width: 767px)";
const isPhone = () => window.matchMedia?.(PHONE).matches ?? false;

export interface TracksPanelProps {
  id: string;
  /** The button that opened it: the panel is placed by it and outside clicks on it are its own. */
  anchor: HTMLElement;
  audio: AudioTrack[];
  subtitles: SubtitleTrack[];
  audioIndex: number | null;
  subtitleIndex: number | null;
  onAudio: (index: number) => void;
  onSubtitle: (index: number | null) => void;
  /** Shown as "Use profile default" when the title has a choice of its own. */
  onReset?: () => void;
  /** A short line under the lists ("Couldn't remember this choice"). */
  notice?: string;
  /** `refocus`: give the focus back to the button (Escape, close button). */
  onClose: (refocus: boolean) => void;
}

export function TracksPanel(props: TracksPanelProps): JSX.Element {
  const [phone, setPhone] = createSignal(isPhone());
  onMount(() => {
    const query = window.matchMedia?.(PHONE);
    const change = () => setPhone(isPhone());
    query?.addEventListener("change", change);
    onCleanup(() => query?.removeEventListener("change", change));
  });
  return (
    <Show when={phone()} fallback={<Popover {...props} />}>
      <Dialog title={t("player.audioSubtitles")} onClose={() => props.onClose(true)}>
        <div id={props.id} class="tracks-sheet">
          <TrackLists {...props} />
        </div>
      </Dialog>
    </Show>
  );
}

function Popover(props: TracksPanelProps): JSX.Element {
  const titleId = createUniqueId();
  let pop!: HTMLDivElement;
  let lists: HTMLDivElement | undefined;

  function place() {
    // The natural height: the panel's own height with the lists at full length.
    const natural = pop.offsetHeight + (lists ? lists.scrollHeight - lists.clientHeight : 0);
    const header = Math.max(0, document.querySelector(".shell-top")?.getBoundingClientRect().bottom ?? 0);
    const view = { width: window.innerWidth, height: window.innerHeight };
    const p = placePanel(props.anchor.getBoundingClientRect(), { width: pop.offsetWidth, height: natural }, view, header);
    // CSSOM custom properties, not a style attribute: allowed by the CSP (style-src 'self').
    pop.style.setProperty("--tracks-top", p.top === null ? "auto" : `${p.top}px`);
    pop.style.setProperty("--tracks-bottom", p.bottom === null ? "auto" : `${p.bottom}px`);
    pop.style.setProperty("--tracks-left", `${p.left}px`);
    pop.style.setProperty("--tracks-max-h", `${p.maxHeight}px`);
    pop.classList.toggle("tracks-up", p.up);
  }

  onMount(() => {
    place();
    (pop.querySelector<HTMLElement>("[data-autofocus]") ?? pop.querySelector<HTMLElement>(".tracks-option"))?.focus();
    const outside = (e: Event) => {
      const target = e.target as Node;
      if (!pop.contains(target) && !props.anchor.contains(target)) props.onClose(false);
    };
    // Scrolling the lists inside the panel doesn't move it.
    const scrolled = (e: Event) => {
      if (!(e.target instanceof Node && pop.contains(e.target))) place();
    };
    window.addEventListener("resize", place);
    window.addEventListener("scroll", scrolled, { capture: true, passive: true });
    document.addEventListener("pointerdown", outside);
    onCleanup(() => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", scrolled, { capture: true });
      document.removeEventListener("pointerdown", outside);
    });
  });

  return (
    <div
      ref={pop}
      id={props.id}
      class="tracks-pop"
      classList={{ "tracks-pop-two": props.audio.length > 0 }}
      role="dialog"
      aria-labelledby={titleId}
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.preventDefault();
          e.stopPropagation();
          props.onClose(true);
        }
      }}
      onFocusOut={(e) => {
        // Tab (or anything) moving the focus out closes it; back to its button keeps it (that toggles it).
        const to = e.relatedTarget as Node | null;
        if (to && !pop.contains(to) && !props.anchor.contains(to)) props.onClose(false);
      }}
    >
      <div class="tracks-head">
        <h2 id={titleId} class="tracks-title">
          {t("player.audioSubtitles")}
        </h2>
        <button type="button" class="dialog-close" aria-label={t("common.close")} onClick={() => props.onClose(true)}>
          <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
            <path d="M6 6l12 12M18 6L6 18" />
          </svg>
        </button>
      </div>
      <TrackLists {...props} ref={(el) => (lists = el)} />
    </div>
  );
}

/** Audio and subtitles, each a labelled group of choices; the chosen one is pressed and checked. */
function TrackLists(props: TracksPanelProps & { ref?: (el: HTMLDivElement) => void }): JSX.Element {
  const audioId = createUniqueId();
  const subsId = createUniqueId();
  const hasAudio = () => props.audio.length > 0;
  return (
    <div class="tracks-lists" classList={{ "tracks-two": hasAudio() }} ref={(el) => props.ref?.(el)}>
      <Show when={hasAudio()}>
        <section class="tracks-col">
          <h3 class="tracks-col-head" id={audioId}>
            {t("detail.tracksAudio")}
          </h3>
          <div role="group" aria-labelledby={audioId}>
            <Index each={props.audio}>
              {(a) => (
                <Choice
                  label={audioLabel(a())}
                  chosen={props.audioIndex === a().index}
                  autofocus={props.audioIndex === a().index}
                  onChoose={() => props.onAudio(a().index)}
                />
              )}
            </Index>
          </div>
        </section>
      </Show>
      <section class="tracks-col">
        <h3 class="tracks-col-head" id={subsId}>
          {t("detail.tracksSubtitles")}
        </h3>
        <div role="group" aria-labelledby={subsId}>
          <Choice
            label={t("player.subtitlesOff")}
            chosen={props.subtitleIndex === null}
            autofocus={!hasAudio() && props.subtitleIndex === null}
            onChoose={() => props.onSubtitle(null)}
          />
          <Index each={props.subtitles}>
            {(s) => (
              <Choice
                label={subtitleLabel(s())}
                chosen={props.subtitleIndex === s().index}
                autofocus={!hasAudio() && props.subtitleIndex === s().index}
                onChoose={() => props.onSubtitle(s().index)}
              />
            )}
          </Index>
        </div>
      </section>
      <Show when={props.notice || props.onReset}>
        <div class="tracks-foot">
          <Show when={props.notice}>
            <p class="tracks-notice" role="status">
              {props.notice}
            </p>
          </Show>
          <Show when={props.onReset}>
            {(reset) => (
              <button type="button" class="btn btn-glass tracks-reset" onClick={() => reset()()}>
                {t("detail.tracksProfileDefault")}
              </button>
            )}
          </Show>
        </div>
      </Show>
    </div>
  );
}

function Choice(props: { label: JSX.Element; chosen: boolean; autofocus: boolean; onChoose: () => void }): JSX.Element {
  return (
    <button
      type="button"
      class="pl-option tracks-option"
      classList={{ "pl-option-on": props.chosen }}
      aria-pressed={props.chosen}
      data-autofocus={props.autofocus ? "" : undefined}
      onClick={() => props.onChoose()}
    >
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
