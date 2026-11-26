// A modal dialog rendered in a portal on <body>. Tab and Shift+Tab cycle inside
// it, Escape and the close button call `onClose`, and focus returns to the
// element that had it when the dialog opened (or to #main when that is gone).
// On open it focuses the element marked `data-autofocus`, else the first
// focusable element of the body, else the close button. Clicking the backdrop
// does nothing (no lost input). With nested dialogs only the topmost reacts to
// keys. The parent decides whether it is open: render it inside <Show>.
import { createUniqueId, onCleanup, onMount, Show, type JSX } from "solid-js";
import { Portal } from "solid-js/web";
import { t } from "../i18n";

export interface DialogProps {
  title: string;
  onClose: () => void;
  /**
   * "sheet": a bottom sheet that brings its own heading, without the header and
   * close button (`title` then only names it for assistive technology).
   * Focus trap, Escape and focus return are the same.
   */
  variant?: "sheet";
  children?: JSX.Element;
}

const FOCUSABLE = "a[href],button:not([disabled]),input:not([disabled]):not([type=hidden]),select:not([disabled]),textarea:not([disabled]),[tabindex]";

function focusables(root: Element): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>(FOCUSABLE)].filter((el) => el.tabIndex >= 0);
}

// Open dialog panels, innermost last. Only the topmost one handles keys.
const stack: HTMLElement[] = [];

export function Dialog(props: DialogProps): JSX.Element {
  const titleId = createUniqueId();
  const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  let panel!: HTMLElement;
  let body!: HTMLDivElement;
  let closeButton: HTMLButtonElement | undefined;

  // On the document (capture): a portal's events bubble to its owner in Solid, so
  // a nested dialog's keys would also reach the outer one.
  function onKeyDown(e: KeyboardEvent) {
    if (stack[stack.length - 1] !== panel) return;
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      props.onClose();
    } else if (e.key === "Tab") {
      e.stopPropagation();
      const list = focusables(panel);
      const first = list[0];
      const last = list[list.length - 1];
      const active = document.activeElement;
      const inside = active !== null && list.some((el) => el === active);
      if (list.length === 0 || (e.shiftKey && (active === first || !inside))) {
        e.preventDefault();
        (last ?? panel).focus();
      } else if (!e.shiftKey && (active === last || !inside)) {
        e.preventDefault();
        first.focus();
      }
    }
  }

  // Focus that falls out of the panel (its element went away) comes back to it, so keys keep working.
  function onFocusOut(e: FocusEvent) {
    if (e.relatedTarget !== null) return;
    setTimeout(() => {
      if (stack[stack.length - 1] === panel && panel.isConnected && !panel.contains(document.activeElement)) panel.focus();
    });
  }

  onMount(() => {
    stack.push(panel);
    document.body.classList.add("dialog-open");
    document.addEventListener("keydown", onKeyDown, true);
    (panel.querySelector<HTMLElement>("[data-autofocus]") ?? focusables(body)[0] ?? closeButton ?? panel).focus();
  });

  onCleanup(() => {
    document.removeEventListener("keydown", onKeyDown, true);
    const i = stack.indexOf(panel);
    if (i >= 0) stack.splice(i, 1);
    if (stack.length === 0) document.body.classList.remove("dialog-open");
    if (opener?.isConnected) opener.focus();
    else document.getElementById("main")?.focus();
  });

  return (
    <Portal>
      <div class="dialog-overlay" classList={{ "dialog-sheet-overlay": props.variant === "sheet" }}>
        <section
          ref={panel}
          class="dialog"
          classList={{ "dialog-sheet": props.variant === "sheet" }}
          role="dialog"
          aria-modal="true"
          aria-labelledby={props.variant === "sheet" ? undefined : titleId}
          aria-label={props.variant === "sheet" ? props.title : undefined}
          tabindex="-1"
          onFocusOut={onFocusOut}
        >
          <Show when={props.variant !== "sheet"}>
            <header class="dialog-header">
              <h2 id={titleId} class="dialog-title">
                {props.title}
              </h2>
              <button ref={closeButton} type="button" class="dialog-close" aria-label={t("common.close")} onClick={() => props.onClose()}>
                <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
                  <path d="M6 6l12 12M18 6L6 18" />
                </svg>
              </button>
            </header>
          </Show>
          <div ref={body} class="dialog-body" classList={{ "dialog-sheet-body": props.variant === "sheet" }}>
            {props.children}
          </div>
        </section>
      </div>
    </Portal>
  );
}
