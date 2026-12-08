// The left navigation from the canvas: brand, the sections, and at the
// bottom the signed-in user (→ My account, the web app's account page),
// "Sign out", server name and version. Plain <a> links: the router handles
// the sections client-side; My account is a full page load.
import { For, Show } from "solid-js";
import { t } from "../i18n";
import { settingsSections, type SettingsSection } from "../settingsSections";
import Icon, { type IconName } from "./Icon";
import { webAccount } from "../webApp";
import logoUrl from "../brand/yomi-logo.svg";

export type NavKey = "overview" | "movies" | "series" | "libraries" | "profiles" | "users" | "devices" | "settings";

export interface NavItem {
  key: NavKey;
  href: string;
  icon: IconName;
}

/** The sections in the navigation, in order. */
export const navItems: NavItem[] = [
  { key: "overview", href: "/admin/", icon: "overview" },
  { key: "movies", href: "/admin/movies", icon: "film" },
  { key: "series", href: "/admin/series", icon: "series" },
  { key: "libraries", href: "/admin/libraries", icon: "folder" },
  { key: "profiles", href: "/admin/profiles", icon: "profiles" },
  { key: "users", href: "/admin/users", icon: "key" },
  { key: "devices", href: "/admin/devices", icon: "tv" },
  { key: "settings", href: "/admin/settings", icon: "sliders" },
];

/** My account: password, sessions and the like live in the web app. */
export const accountHref = webAccount;

/** The Yomi mark and name (with "Server" below). */
export function Brand() {
  return (
    <div class="brand">
      <span class="brand-text">
        <img class="logo logo-nav" src={logoUrl} alt="Yomi" />
        <span class="brand-sub">{t("nav.server")}</span>
      </span>
    </div>
  );
}

export interface NavProps {
  /** The section shown now (aria-current). */
  current: NavKey;
  /** The settings page shown now, under Settings (aria-current on its sub-link). */
  currentSection?: SettingsSection;
  /** Signed-in username. */
  user: string;
  serverName: string;
  /** Server version; the line is left out when empty. */
  version: string;
  onSignOut: () => void;
  /** Called when a link is followed (Layout closes the phone menu). */
  onNavigate?: () => void;
  id?: string;
  class?: string;
  /** Hidden (the closed phone menu). */
  hidden?: boolean;
  ref?: HTMLElement | ((el: HTMLElement) => void);
}

export default function Nav(props: NavProps) {
  // On a settings page the parent link is "true" (its sub-link is the page).
  const current = (key: NavKey) =>
    props.current !== key ? undefined : key === "settings" && props.currentSection ? "true" : "page";
  return (
    <nav ref={props.ref} id={props.id} class={props.class ? `nav ${props.class}` : "nav"} hidden={props.hidden} aria-label={t("nav.label")}>
      <Brand />
      <ul class="nav-list">
        <For each={navItems}>
          {(item) => (
            <li>
              <a class="nav-link" href={item.href} aria-current={current(item.key)} onClick={() => props.onNavigate?.()}>
                <Icon name={item.icon} />
                {t(`nav.${item.key}`)}
              </a>
              <Show when={item.key === "settings" && props.current === "settings"}>
                <ul class="nav-sublist">
                  <For each={settingsSections}>
                    {(section) => (
                      <li>
                        <a
                          class="nav-link nav-sublink"
                          href={`/admin/settings/${section}`}
                          aria-current={props.currentSection === section ? "page" : undefined}
                          onClick={() => props.onNavigate?.()}
                        >
                          {t(`nav.settings.${section}`)}
                        </a>
                      </li>
                    )}
                  </For>
                </ul>
              </Show>
            </li>
          )}
        </For>
      </ul>
      <div class="nav-footer">
        <div class="nav-user">
          <span class="avatar" aria-hidden="true">
            {props.user.charAt(0).toUpperCase()}
          </span>
          <a
            class="nav-user-name"
            href={accountHref}
            rel="external"
            title={t("nav.account")}
            onClick={() => props.onNavigate?.()}
          >
            {props.user}
          </a>
          <button type="button" class="link-button nav-sign-out" onClick={() => props.onSignOut()}>
            {t("nav.signOut")}
          </button>
        </div>
        <div class="nav-server">
          <span>{props.serverName}</span>
          <Show when={props.version}>
            <span>{t("nav.version", { version: props.version })}</span>
          </Show>
        </div>
      </div>
    </nav>
  );
}
