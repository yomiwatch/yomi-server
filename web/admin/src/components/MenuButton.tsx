// A button that opens a small menu of actions (the WAI-ARIA menu button):
// aria-haspopup="menu" and aria-expanded on the button, role=menu with
// role=menuitem buttons in a popover right-aligned under it. It opens on a
// click, Enter, Space or ArrowDown (focus on the first item) and ArrowUp
// (on the last); ArrowUp/ArrowDown, Home and End move between the items.
// Escape or a click outside closes it and gives the focus back to the
// button; Tab closes it and lets the focus move on. Choosing an item closes
// the menu, puts the focus on the button (a dialog the item opens returns
// it there) and runs the item's onSelect.
import { createSignal, createUniqueId, For, onCleanup, Show, type JSX } from "solid-js";
import Button, { type ButtonVariant } from "./Button";
import Icon, { type IconName } from "./Icon";

export interface MenuItem {
  label: string;
  onSelect: () => void;
  /** Shown but not chosen (aria-disabled: it stays reachable with the arrows). */
  disabled?: boolean;
}

export interface MenuButtonProps {
  /** The button's text (a chevron follows it). */
  label: JSX.Element;
  items: MenuItem[];
  /** Shows only this icon (no label, no chevron); `ariaLabel` names the button. */
  icon?: IconName;
  ariaLabel?: string;
  variant?: ButtonVariant;
  disabled?: boolean;
  class?: string;
}

export default function MenuButton(props: MenuButtonProps) {
  const [open, setOpen] = createSignal(false);
  const buttonId = createUniqueId();
  const menuId = createUniqueId();
  let root!: HTMLDivElement;
  let button!: HTMLButtonElement;
  let menu: HTMLDivElement | undefined;

  const items = () => (menu ? [...menu.querySelectorAll<HTMLElement>('[role="menuitem"]')] : []);

  function focusItem(index: number) {
    const list = items();
    if (list.length === 0) return;
    list[(index + list.length) % list.length].focus();
  }

  // The menu is fixed to the window (not absolute in the button's box), so a
  // parent that clips its overflow, such as the detail page's hero or the
  // list's horizontally scrolling table, cannot cut it off. It opens under
  // the button, right-aligned, and above it when there is no room below.
  function place() {
    if (!menu) return;
    const b = button.getBoundingClientRect();
    const gap = 6;
    const s = menu.style;
    s.position = "fixed";
    s.right = `${window.innerWidth - b.right}px`;
    s.minWidth = `${b.width}px`;
    const height = menu.getBoundingClientRect().height;
    if (b.bottom + gap + height > window.innerHeight && b.top - gap - height >= 0) {
      s.top = "";
      s.bottom = `${window.innerHeight - b.top + gap}px`;
    } else {
      s.bottom = "";
      s.top = `${b.bottom + gap}px`;
    }
  }

  // While open, the menu follows the button when the page scrolls or the
  // window changes size.
  function onViewportChange() {
    if (open()) place();
  }
  window.addEventListener("scroll", onViewportChange, true);
  window.addEventListener("resize", onViewportChange);
  onCleanup(() => {
    window.removeEventListener("scroll", onViewportChange, true);
    window.removeEventListener("resize", onViewportChange);
  });

  function show(focus: "first" | "last") {
    setOpen(true);
    place();
    focusItem(focus === "first" ? 0 : -1);
  }

  function close(returnFocus: boolean) {
    if (!open()) return;
    setOpen(false);
    if (returnFocus) button.focus();
  }

  // A click anywhere outside closes the menu. After the click, so the focus
  // has moved already: the button gets it back only when nothing else took it.
  function onDocumentClick(e: MouseEvent) {
    if (!open() || root.contains(e.target as Node)) return;
    setOpen(false);
    const active = document.activeElement;
    if (!active || active === document.body || menu?.contains(active)) button.focus();
  }
  document.addEventListener("click", onDocumentClick, true);
  onCleanup(() => document.removeEventListener("click", onDocumentClick, true));

  function onButtonKeyDown(e: KeyboardEvent) {
    if (props.disabled) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      show(e.key === "ArrowDown" ? "first" : "last");
    } else if (e.key === "Escape" && open()) {
      e.preventDefault();
      e.stopPropagation();
      close(true);
    }
  }

  function onMenuKeyDown(e: KeyboardEvent) {
    const list = items();
    const at = list.indexOf(document.activeElement as HTMLElement);
    switch (e.key) {
      case "ArrowDown":
        e.preventDefault();
        focusItem(at + 1);
        break;
      case "ArrowUp":
        e.preventDefault();
        focusItem(at < 0 ? -1 : at - 1);
        break;
      case "Home":
        e.preventDefault();
        focusItem(0);
        break;
      case "End":
        e.preventDefault();
        focusItem(-1);
        break;
      case "Escape":
        e.preventDefault();
        e.stopPropagation();
        close(true);
        break;
      case "Tab":
        setOpen(false);
        break;
    }
  }

  function choose(item: MenuItem) {
    if (item.disabled) return;
    close(true);
    item.onSelect();
  }

  return (
    <div class={props.class ? `menu-button ${props.class}` : "menu-button"} ref={root}>
      <Button
        ref={button}
        id={buttonId}
        variant={props.variant}
        disabled={props.disabled}
        aria-label={props.icon ? props.ariaLabel : undefined}
        aria-haspopup="menu"
        aria-expanded={open() ? "true" : "false"}
        aria-controls={open() ? menuId : undefined}
        onKeyDown={onButtonKeyDown}
        onClick={() => (open() ? close(true) : show("first"))}
      >
        <Show
          when={props.icon}
          fallback={
            <>
              {props.label}
              <Icon name="chevronDown" size={16} class="menu-button-chevron" />
            </>
          }
        >
          {(icon) => <Icon name={icon()} />}
        </Show>
      </Button>
      <Show when={open()}>
        <div class="menu" id={menuId} role="menu" aria-labelledby={buttonId} ref={menu} onKeyDown={onMenuKeyDown}>
          <For each={props.items}>
            {(item) => (
              <button
                type="button"
                role="menuitem"
                tabindex="-1"
                class="menu-item"
                aria-disabled={item.disabled ? "true" : undefined}
                onClick={() => choose(item)}
              >
                {item.label}
              </button>
            )}
          </For>
        </div>
      </Show>
    </div>
  );
}
