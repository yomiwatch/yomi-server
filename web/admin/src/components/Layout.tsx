// The page frame: the navigation on the left and the screen in <main>.
// Below 760 px the navigation becomes a top bar (Yomi mark, page title, menu
// button) whose menu button opens it as a sheet, closed again by a link,
// Escape or the button. While it is open, Tab cycles through the menu button
// and the navigation. The frame also sets the document title and, after a
// page change, focuses the page's h1 (see page.ts).
import { createEffect, createSignal, onCleanup, Show, type Accessor, type JSX } from "solid-js";
import { t } from "../i18n";
import Icon from "./Icon";
import { focusables, trapTab } from "./focus";
import Nav, { type NavKey } from "./Nav";
import { usePage } from "./page";

/** The width below which the phone layout applies (same as the CSS). */
export const phoneQuery = "(max-width: 759.98px)";

/** Whether `query` matches now (reactive; false without matchMedia). */
function createMediaQuery(query: string): Accessor<boolean> {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return () => false;
  const mql = window.matchMedia(query);
  const [matches, setMatches] = createSignal(mql.matches);
  const update = () => setMatches(mql.matches);
  mql.addEventListener("change", update);
  onCleanup(() => mql.removeEventListener("change", update));
  return matches;
}

export interface LayoutProps {
  current: NavKey;
  user: string;
  serverName: string;
  version: string;
  onSignOut: () => void;
  children?: JSX.Element;
}

export default function Layout(props: LayoutProps) {
  const [menuOpen, setMenuOpen] = createSignal(false);
  const phone = createMediaQuery(phoneQuery);
  let menuButton: HTMLButtonElement | undefined;
  let root!: HTMLDivElement;
  let main!: HTMLElement;

  const pageName = () => t(`nav.${props.current}`);
  usePage(pageName, () => main.querySelector("h1"));

  // Back on a wide screen the side navigation shows; the sheet state goes.
  createEffect(() => {
    if (!phone()) setMenuOpen(false);
  });

  function onKeyDown(e: KeyboardEvent) {
    if (!menuOpen() || !menuButton) return;
    if (e.key === "Escape") {
      setMenuOpen(false);
      menuButton.focus();
    } else if (e.key === "Tab") {
      const nav = root.querySelector(".nav");
      trapTab(e, [menuButton, ...(nav ? focusables(nav) : [])]);
    }
  }

  return (
    <div ref={root} class="layout" classList={{ "menu-open": menuOpen() }} onKeyDown={onKeyDown}>
      <a class="skip-link" href="#main">
        {t("nav.skipToContent")}
      </a>
      <Show when={phone()}>
        <header class="topbar">
          <span class="brand-mark" aria-hidden="true">
            <Icon name="play" size={16} />
          </span>
          <span class="topbar-title">{pageName()}</span>
          <button
            ref={menuButton}
            type="button"
            class="icon-button"
            aria-label={t("nav.menu")}
            aria-expanded={menuOpen() ? "true" : "false"}
            aria-controls="main-nav"
            onClick={() => setMenuOpen(!menuOpen())}
          >
            <Icon name={menuOpen() ? "close" : "menu"} size={22} />
          </button>
        </header>
      </Show>
      <Nav
        id="main-nav"
        hidden={phone() && !menuOpen()}
        current={props.current}
        user={props.user}
        serverName={props.serverName}
        version={props.version}
        onSignOut={props.onSignOut}
        onNavigate={() => setMenuOpen(false)}
      />
      <main ref={main} id="main" class="main" tabindex="-1">
        <div class="main-inner">{props.children}</div>
      </main>
    </div>
  );
}
