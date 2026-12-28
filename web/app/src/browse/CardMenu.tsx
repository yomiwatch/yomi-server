// The "⋯" button on a poster, wide or episode card and its menu: mark the title
// or episode watched or not; on a Continue watching card also remove it from
// that row. Keyboard: the button opens it with focus on the first entry, arrows
// move, Escape closes and returns to the button, Tab or a click outside closes.
// After a change the list reloads with new cards; the new card of the same
// title takes the focus back (see claimFocus).
import { createEffect, createSignal, createUniqueId, onCleanup, onMount, Show, type JSX } from "solid-js";
import type { Item } from "@yomiwatch/sdk/api/types";
import { t } from "../i18n";
import { createWatchedAction, whenReloadsEnd } from "./watched";

// The title whose "⋯" menu was used to mark it, while the lists reload. Its new
// card takes the focus back, but only when the focus was lost with the old card
// (nothing, or a removed element, has it) and the user has not moved it since
// (any focus elsewhere cancels). It is cleared as soon as the reloads have
// ended, so no later card of that title takes it.
let refocus: number | null = null;
let stopWatching = () => {};
function settle() {
  refocus = null;
  stopWatching();
  stopWatching = () => {};
}
/** After the old card's button has the focus again: any other focus cancels. */
function watchFocus(from: Element | null) {
  const moved = (e: FocusEvent) => {
    if (e.target !== from) settle();
  };
  document.addEventListener("focusin", moved, true);
  stopWatching = () => document.removeEventListener("focusin", moved, true);
}
function claimFocus(id: number, button: HTMLButtonElement | undefined) {
  if (refocus !== id) return;
  settle();
  const at = document.activeElement;
  if (!at || at === document.body || !at.isConnected) button?.focus();
}

/**
 * Where the focus goes when the card holding `root` leaves its row. The other cards and rows stay
 * through the reload (it merges by id), so it is found now: the next card's "⋯", else the
 * previous one's; for the row's only card the first "⋯" of the next row with one, else of the
 * previous rows; else the banner's first button (its play button).
 */
function removalFocus(root: Element | undefined): HTMLElement | null {
  const more = (el: Element | null | undefined) => el?.querySelector<HTMLElement>(".card-more") ?? null;
  const tile = root?.closest("li");
  const card = more(tile?.nextElementSibling) ?? more(tile?.previousElementSibling);
  if (card) return card;
  const row = tile?.closest(".row");
  for (const step of ["nextElementSibling", "previousElementSibling"] as const) {
    for (let r = row?.[step]; r; r = r[step]) {
      const found = more(r);
      if (found) return found;
    }
  }
  return document.querySelector<HTMLElement>(".banner a");
}

export function CardMenu(props: {
  item: Item;
  /** The card's title, for the button's name. */
  title: string;
  watched: boolean;
  /** After a successful change, with the new state. */
  onChanged: (watched: boolean) => void;
  /** When the menu opens or closes: the card keeps its hover look while it is open. */
  onOpenChange?: (open: boolean) => void;
  /** The page's action, so its other watched controls wait for this one (and the other way round). */
  action?: ReturnType<typeof createWatchedAction>;
  /**
   * Only on a Continue watching card: a second entry that removes the title from the row (the
   * call also has the page reload). Afterwards the focus goes to the next card's "⋯", else the
   * previous one's.
   */
  onRemoveFromContinue?: () => Promise<void>;
}): JSX.Element {
  const [open, setOpen] = createSignal(false);
  const [error, setError] = createSignal("");
  const action = props.action ?? createWatchedAction(setError);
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

  createEffect(() => props.onOpenChange?.(open()));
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
    const id = props.item.id;
    // Set before the request: the reload can be quicker than this function's next step.
    settle();
    refocus = id;
    if (!(await action.set(id, next, setError))) {
      if (refocus === id) settle();
      return;
    }
    close(true);
    if (refocus === id) {
      watchFocus(button ?? null);
      whenReloadsEnd(() => {
        if (refocus === id) settle();
      });
    }
    props.onChanged(next);
  }

  async function removeFromContinue(remove: () => Promise<void>) {
    const neighbour = removalFocus(root);
    settle();
    if (!(await action.run(props.item.id, remove, setError))) return;
    if (neighbour?.isConnected) {
      setOpen(false);
      neighbour.focus();
    } else close(true);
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
          <Show when={props.onRemoveFromContinue}>
            {(remove) => (
              <button type="button" role="menuitem" tabindex="-1" aria-disabled={action.busy() !== null} onClick={() => void removeFromContinue(remove())}>
                {t("browse.removeFromContinue")}
              </button>
            )}
          </Show>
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
