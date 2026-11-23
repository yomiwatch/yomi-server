// The page frame: the navigation on the left and the screen in <main>.
// Below 760 px the navigation becomes a top bar with a menu button that
// opens it as a panel (closed again by a link, Escape or the button). While
// it is open, Tab cycles through the menu button and the navigation.
import { createSignal, type JSX } from "solid-js";
import { t } from "../i18n";
import Icon from "./Icon";
import { focusables, trapTab } from "./focus";
import Nav, { Brand, type NavKey } from "./Nav";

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
  let menuButton!: HTMLButtonElement;
  let root!: HTMLDivElement;

  function onKeyDown(e: KeyboardEvent) {
    if (!menuOpen()) return;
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
      <header class="topbar">
        <Brand />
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
      <Nav
        id="main-nav"
        current={props.current}
        user={props.user}
        serverName={props.serverName}
        version={props.version}
        onSignOut={props.onSignOut}
        onNavigate={() => setMenuOpen(false)}
      />
      <main id="main" class="main" tabindex="-1">
        <div class="main-inner">{props.children}</div>
      </main>
    </div>
  );
}
