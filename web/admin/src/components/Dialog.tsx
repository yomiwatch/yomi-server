// A modal dialog in the canvas style, rendered in a portal on <body>.
// It traps Tab / Shift+Tab, closes on Escape (and with its close button) via
// `onClose`, and gives focus back to the element that had it when it opened.
// On open it focuses the element marked `data-autofocus`, else the first
// focusable element of the body, else the close button. Below 760 px it is a
// full-width sheet. Clicking the backdrop does not close it (no lost input).
import { createUniqueId, onCleanup, onMount, Show, type JSX } from "solid-js";
import { Portal } from "solid-js/web";
import { t } from "../i18n";
import Icon from "./Icon";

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

const focusableSelector = [
  "a[href]",
  "button:not([disabled])",
  "input:not([disabled]):not([type=hidden])",
  "select:not([disabled])",
  "textarea:not([disabled])",
  "[tabindex]:not([tabindex='-1'])",
].join(",");

function focusables(root: HTMLElement): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>(focusableSelector)];
}

// Open dialogs; the page behind stops scrolling while there is one.
let openCount = 0;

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

  onMount(() => {
    if (openCount++ === 0) document.body.classList.add("dialog-open");
    const target =
      panel.querySelector<HTMLElement>("[data-autofocus]") ?? focusables(body)[0] ?? closeButton;
    target.focus();
  });

  onCleanup(() => {
    if (--openCount === 0) document.body.classList.remove("dialog-open");
    if (opener?.isConnected) opener.focus();
  });

  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      props.onClose();
      return;
    }
    if (e.key !== "Tab") return;
    const list = focusables(panel);
    if (list.length === 0) {
      e.preventDefault();
      return;
    }
    const first = list[0];
    const last = list[list.length - 1];
    const active = document.activeElement;
    if (e.shiftKey && (active === first || !panel.contains(active))) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && (active === last || !panel.contains(active))) {
      e.preventDefault();
      first.focus();
    }
  }

  return (
    <Portal>
      <div class="dialog-overlay">
        <section
          ref={panel}
          class={props.class ? `dialog ${props.class}` : "dialog"}
          role="dialog"
          aria-modal="true"
          aria-labelledby={titleId}
          onKeyDown={onKeyDown}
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
          <Show when={props.footer}>
            <footer class="dialog-footer">{props.footer}</footer>
          </Show>
        </section>
      </div>
    </Portal>
  );
}
