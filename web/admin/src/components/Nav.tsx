// The left navigation from the canvas: brand, the sections, and at the
// bottom the signed-in user (→ My account), "Sign out", server name and
// version. Plain <a> links: the router (Task 3) handles them client-side.
import { For, Show } from "solid-js";
import { t } from "../i18n";
import Icon, { type IconName } from "./Icon";
import Mark from "./Mark";

export type NavKey = "overview" | "libraries" | "profiles" | "users" | "administrators" | "devices" | "settings" | "account";

export interface NavItem {
  key: Exclude<NavKey, "account">;
  href: string;
  icon: IconName;
}

/** The sections in the navigation, in order. */
export const navItems: NavItem[] = [
  { key: "overview", href: "/admin/", icon: "overview" },
  { key: "libraries", href: "/admin/libraries", icon: "folder" },
  { key: "profiles", href: "/admin/profiles", icon: "profiles" },
  { key: "users", href: "/admin/users", icon: "key" },
  { key: "administrators", href: "/admin/administrators", icon: "shield" },
  { key: "devices", href: "/admin/devices", icon: "tv" },
  { key: "settings", href: "/admin/settings", icon: "sliders" },
];

export const accountHref = "/admin/account";

/** The Yomi mark and name (with "Server" below). */
export function Brand() {
  return (
    <div class="brand">
      <span class="brand-mark">
        <Mark size={26} />
      </span>
      <span class="brand-text">
        <span class="brand-name">Yomi</span>
        <span class="brand-sub">{t("nav.server")}</span>
      </span>
    </div>
  );
}

export interface NavProps {
  /** The section shown now (aria-current); "account" marks the username. */
  current: NavKey;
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
  const current = (key: NavKey) => (props.current === key ? "page" : undefined);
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
            aria-current={current("account")}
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
