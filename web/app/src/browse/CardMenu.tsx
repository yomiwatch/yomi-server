// The "⋯" button on a poster or wide card and its menu: mark the title watched
// or not. Keyboard: the button opens it with focus on the first entry, arrows
// move, Escape closes and returns to the button, Tab or a click outside closes.
// After a change the list reloads with new cards; the new card of the same
// title takes the focus back (see refocusAfterReload).
import { createEffect, createSignal, createUniqueId, onCleanup, onMount, Show, type JSX } from "solid-js";
import type { Item } from "@yomiwatch/sdk/api/types";
import { t } from "../i18n";
import { createWatchedAction } from "./watched";

// The title whose "⋯" had the focus when it was marked. The first card menus to
// mount after that (the reloaded list) settle it: the one of that title takes
// the focus, and it is cleared either way.
let refocus: number | null = null;
let settling = false;
function refocusAfterReload(id: number) {
  refocus = id;
}
function claimFocus(id: number, button: HTMLButtonElement | undefined) {
  if (refocus === null) return;
  if (refocus === id) {
    refocus = null;
    button?.focus();
  }
  if (!settling) {
    settling = true;
    queueMicrotask(() => {
      refocus = null;
      settling = false;
    });
  }
}

export function CardMenu(props: {
  item: Item;
  /** The card's title, for the button's name. */
  title: string;
  watched: boolean;
  /** After a successful change, with the new state. */
  onChanged: (watched: boolean) => void;
}): JSX.Element {
  const [open, setOpen] = createSignal(false);
  const [error, setError] = createSignal("");
  const action = createWatchedAction(setError);
  const id = createUniqueId();
  let root: HTMLDivElement | undefined;
  let button: HTMLButtonElement | undefined;
  let menu: HTMLDivElement | undefined;
  onMount(() => claimFocus(props.item.id, button));

  const entries = () => [...(menu?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];

  function show() {
    setError("");
    setOpen(true);
    entries()[0]?.focus();
  }
  function close(refocus: boolean) {
    setOpen(false);
    if (refocus) button?.focus();
  }

  createEffect(() => {
    if (!open()) return;
    const outside = (e: Event) => {
      if (root && !root.contains(e.target as Node)) close(false);
    };
    document.addEventListener("pointerdown", outside);
    onCleanup(() => document.removeEventListener("pointerdown", outside));
  });

  function onKeyDown(e: KeyboardEvent) {
    if (!open()) return;
    if (e.key === "Escape") {
      e.preventDefault();
      close(true);
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const list = entries();
      const at = list.indexOf(document.activeElement as HTMLElement);
      const step = e.key === "ArrowDown" ? 1 : -1;
      list[(at + step + list.length) % list.length]?.focus();
    } else if (e.key === "Tab") {
      setOpen(false);
    }
  }

  async function toggleWatched() {
    const next = !props.watched;
    if (await action.set(props.item.id, next)) {
      close(true);
      refocusAfterReload(props.item.id);
      props.onChanged(next);
    }
  }

  return (
    <div class="card-menu" classList={{ open: open() }} ref={root} onKeyDown={onKeyDown}>
      <button
        type="button"
        class="card-more"
        ref={button}
        aria-label={t("browse.cardOptions", { title: props.title })}
        aria-haspopup="menu"
        aria-expanded={open()}
        aria-controls={id}
        onClick={() => (open() ? close(false) : show())}
      >
        <svg width="20" height="20" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
          <circle cx="5" cy="12" r="2" />
          <circle cx="12" cy="12" r="2" />
          <circle cx="19" cy="12" r="2" />
        </svg>
      </button>
      <div class="menu-pop card-pop" hidden={!open()}>
        <div id={id} role="menu" ref={menu} aria-label={props.title}>
          <button type="button" role="menuitem" tabindex="-1" aria-disabled={action.busy() !== null} onClick={() => void toggleWatched()}>
            {props.watched ? t("browse.markUnwatched") : t("browse.markWatched")}
          </button>
        </div>
        <Show when={error()}>
          <p class="error-text card-error" role="alert">
            {error()}
          </p>
        </Show>
      </div>
    </div>
  );
}
