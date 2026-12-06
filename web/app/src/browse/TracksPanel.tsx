// "Audio & subtitles" on the title page: the panel of its button. On a wide screen a panel fixed
// next to the button, below it or above it (where it fits), as high as the room there and
// scrolling inside, audio and subtitles side by side. On a phone a bottom sheet (Dialog).
// Keyboard: focus starts on the chosen track, Escape and the close button close and return to the
// button, Tab out of the panel closes it. The player has its own menu (TrackMenu); the labels are
// shared.
import { createSignal, createUniqueId, For, onCleanup, onMount, Show, type JSX } from "solid-js";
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

/**
 * Where the panel goes: below the button when it fits there or when there is no more room above;
 * else above it. Its height is limited to the room on that side (it scrolls inside), and it is
 * moved left as far as needed to stay inside the viewport.
 */
export function placePanel(
  button: { top: number; bottom: number; left: number },
  panel: { width: number; height: number },
  view: { width: number; height: number },
): Placement {
  const below = view.height - button.bottom - GAP - MARGIN;
  const above = button.top - GAP - MARGIN;
  const up = panel.height > below && above > below;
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
    const p = placePanel(props.anchor.getBoundingClientRect(), { width: pop.offsetWidth, height: natural }, { width: window.innerWidth, height: window.innerHeight });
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
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, { capture: true, passive: true });
    document.addEventListener("pointerdown", outside);
    onCleanup(() => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, { capture: true });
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
            <For each={props.audio}>
              {(a) => (
                <Choice label={audioLabel(a)} chosen={props.audioIndex === a.index} autofocus={props.audioIndex === a.index} onChoose={() => props.onAudio(a.index)} />
              )}
            </For>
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
          <For each={props.subtitles}>
            {(s) => (
              <Choice
                label={subtitleLabel(s)}
                chosen={props.subtitleIndex === s.index}
                autofocus={!hasAudio() && props.subtitleIndex === s.index}
                onChoose={() => props.onSubtitle(s.index)}
              />
            )}
          </For>
        </div>
      </section>
    </div>
  );
}

function Choice(props: { label: string; chosen: boolean; autofocus: boolean; onChoose: () => void }): JSX.Element {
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
