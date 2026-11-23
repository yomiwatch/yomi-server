// A modal dialog in the canvas style, rendered in a portal on <body>.
// It traps Tab / Shift+Tab, closes on Escape (and with its close button) via
// `onClose`, and gives focus back to the element that had it when it opened.
// On open it focuses the element marked `data-autofocus`, else the first
// focusable element of the body, else the close button. Below 760 px it is a
// full-width sheet. Clicking the backdrop does not close it (no lost input).
// With nested dialogs (a ConfirmDialog over a Dialog) only the topmost one
// reacts to keys; when it closes, focus returns to its opener, or to #main
// when the opener is gone.
import { children, createUniqueId, onCleanup, onMount, Show, type JSX } from "solid-js";
import { Portal } from "solid-js/web";
import { t } from "../i18n";
import Icon from "./Icon";
import { focusables, trapTab } from "./focus";

export interface DialogProps {
  open: boolean;
  title: string;
  onClose: () => void;
  /** Buttons, right-aligned; put a destructive action first (it sits left). */
  footer?: JSX.Element;
  children?: JSX.Element;
  /** Extra class on the dialog panel (e.g. "dialog-wide"). */
  class?: string;
}

// Open dialog panels, innermost last. Only the topmost one handles keys.
const stack: HTMLElement[] = [];

export default function Dialog(props: DialogProps) {
  return (
    <Show when={props.open}>
      <Panel {...props} />
    </Show>
  );
}

function Panel(props: DialogProps) {
  const titleId = createUniqueId();
  const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  let panel!: HTMLElement;
  let body!: HTMLDivElement;
  let closeButton!: HTMLButtonElement;

  const isTop = () => stack[stack.length - 1] === panel;

  // On the document (capture), not the panel: Solid's delegated events
  // bubble from a portal to its owner, so a nested dialog's keys would also
  // reach the outer one. Only the topmost dialog acts, and it stops the key.
  function onKeyDown(e: KeyboardEvent) {
    if (!isTop()) return;
    // An element that handles Escape itself (the folder picker) gets it.
    if (e.key === "Escape" && e.target instanceof Element && e.target.closest("[data-own-escape]")) return;
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      props.onClose();
      return;
    }
    if (e.key === "Tab") {
      e.stopPropagation();
      trapTab(e, focusables(panel));
    }
  }

  // If focus falls out of the panel (e.g. the focused element disappeared),
  // put it back on the panel so keys keep working.
  function onFocusOut(e: FocusEvent) {
    if (e.relatedTarget !== null) return;
    setTimeout(() => {
      if (isTop() && panel.isConnected && !panel.contains(document.activeElement)) panel.focus();
    });
  }

  // Resolved once: reading props.footer twice would build it twice.
  const footer = children(() => props.footer);

  onMount(() => {
    stack.push(panel);
    if (stack.length === 1) document.body.classList.add("dialog-open");
    document.addEventListener("keydown", onKeyDown, true);
    const target = panel.querySelector<HTMLElement>("[data-autofocus]") ?? focusables(body)[0] ?? closeButton;
    target.focus();
  });

  onCleanup(() => {
    document.removeEventListener("keydown", onKeyDown, true);
    const i = stack.indexOf(panel);
    if (i >= 0) stack.splice(i, 1);
    if (stack.length === 0) document.body.classList.remove("dialog-open");
    const fallback = document.getElementById("main");
    if (opener?.isConnected) opener.focus();
    else fallback?.focus();
  });

  return (
    <Portal>
      <div class="dialog-overlay">
        <section
          ref={panel}
          class={props.class ? `dialog ${props.class}` : "dialog"}
          role="dialog"
          aria-modal="true"
          aria-labelledby={titleId}
          tabindex="-1"
          onFocusOut={onFocusOut}
        >
          <header class="dialog-header">
            <h2 id={titleId} class="dialog-title">
              {props.title}
            </h2>
            <button ref={closeButton} type="button" class="icon-button" aria-label={t("common.close")} onClick={() => props.onClose()}>
              <Icon name="close" />
            </button>
          </header>
          <div ref={body} class="dialog-body">
            {props.children}
          </div>
          <Show when={footer()}>
            <footer class="dialog-footer">{footer()}</footer>
          </Show>
        </section>
      </div>
    </Portal>
  );
}
