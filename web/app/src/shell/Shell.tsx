// The frame around every page of a signed-in profile: desktop top menu, mobile
// top bar and tab bar, the profile menu. The header lies over the banner of
// Start and the title page (transparent, with a gradient); ShellHeader is also
// the header of the account pages.
import { A, useNavigate } from "@solidjs/router";
import { createEffect, createSignal, createUniqueId, on, onCleanup, Show, type JSX, type ParentProps } from "solid-js";
import { t } from "../i18n";
import { useAppLocation } from "../appPath";
import { NavLink } from "../ui/NavLink";
import { useSession } from "../state/session";
import { Avatar } from "../ui/Avatar";
import markUrl from "../brand/yomi-mark.svg";

const ICONS = {
  home: "M3 11l9-7 9 7v9a1 1 0 0 1-1 1h-5v-6h-6v6H4a1 1 0 0 1-1-1z",
  movies: "M5 4h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2zM7 4v16M17 4v16",
  series: "M5 6h14a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2zM8 2l4 4 4-4",
  search: "M11 4a7 7 0 1 0 0 14a7 7 0 1 0 0-14zM20 20l-4-4",
  favorites: "M12 20s-7-4.4-7-10a4 4 0 0 1 7-2.6A4 4 0 0 1 19 10c0 5.6-7 10-7 10z",
};

const SECTIONS = [
  { href: "/", key: "nav.home", icon: ICONS.home, end: true, desktop: true },
  {
    href: "/movies",
    key: "nav.movies",
    icon: ICONS.movies,
    end: false,
    desktop: true,
  },
  {
    href: "/series",
    key: "nav.series",
    icon: ICONS.series,
    end: false,
    desktop: true,
  },
  {
    href: "/search",
    key: "nav.search",
    icon: ICONS.search,
    end: false,
    desktop: false,
  },
  {
    href: "/favorites",
    key: "nav.favorites",
    icon: ICONS.favorites,
    end: false,
    desktop: true,
  },
];

export default function Shell(props: ParentProps): JSX.Element {
  const session = useSession();
  const profile = () => session.profile();

  return (
    <Show when={profile()}>
      <div class="shell">
        <ShellHeader />
        <main class="shell-main" id="main">
          {props.children}
        </main>
        <nav class="shell-tabs" aria-label={t("shell.tabs")}>
          {SECTIONS.map((s) => (
            <NavLink href={s.href} end={s.end} class="tab-link">
              <svg
                width="24"
                height="24"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                aria-hidden="true"
              >
                <path d={s.icon} />
              </svg>
              <span>{t(s.key)}</span>
            </NavLink>
          ))}
        </nav>
      </div>
    </Show>
  );
}

/**
 * The top bar: mark, menu, search field and profile menu (desktop), mark and
 * profile link (phone). Without a chosen profile (an account page before the
 * profile choice) it shows the mark and the menu only. `inFlow` keeps it in
 * the page instead of over the banner (the account pages).
 */
export function ShellHeader(props: { inFlow?: boolean }): JSX.Element {
  const session = useSession();
  const location = useAppLocation();
  const navigate = useNavigate();
  const profile = () => session.profile();

  // The search field follows the term on the search page and is empty elsewhere.
  const onSearchPage = () => location.pathname === "/search";
  const term = () => (onSearchPage() ? (new URLSearchParams(location.search).get("q") ?? "") : "");
  function search(value: string) {
    navigate(value ? `/search?q=${encodeURIComponent(value)}` : "/search", {
      replace: onSearchPage(),
    });
  }

  return (
    <header class="shell-top" classList={{ "shell-top-flow": props.inFlow }}>
      <A class="shell-brand" href="/" aria-label={t("account.brand")}>
        <img class="shell-mark" src={markUrl} alt="" />
      </A>
      <nav class="shell-menu" aria-label={t("shell.menu")}>
        <DesktopLinks />
      </nav>
      <Show when={profile()}>
        {(p) => (
          <>
            <div class="shell-tools">
              <label class="shell-search">
                <svg
                  width="18"
                  height="18"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                  aria-hidden="true"
                >
                  <path d={ICONS.search} />
                </svg>
                <input
                  type="search"
                  aria-label={t("shell.search")}
                  placeholder={t("shell.search")}
                  autocomplete="off"
                  value={term()}
                  onInput={(e) => search(e.currentTarget.value)}
                />
              </label>
              <ProfileMenu name={p().name} color={p().color} />
            </div>
            <A class="shell-profile-link" href="/account" aria-label={t("shell.profileLink", { name: p().name })}>
              <Avatar name={p().name} color={p().color} size="s" />
            </A>
          </>
        )}
      </Show>
    </header>
  );
}

/** The desktop menu links (no Search: that is the field). */
function DesktopLinks(): JSX.Element {
  return (
    <>
      {SECTIONS.filter((s) => s.desktop).map((s) => (
        <NavLink href={s.href} end={s.end} class="menu-link">
          {t(s.key)}
        </NavLink>
      ))}
    </>
  );
}

/** The avatar button and its list of links. Closes on Escape, an outside click and navigation. */
function ProfileMenu(props: { name: string; color: string }): JSX.Element {
  const session = useSession();
  const location = useAppLocation();
  const [open, setOpen] = createSignal(false);
  const id = createUniqueId();
  let root: HTMLDivElement | undefined;
  let button: HTMLButtonElement | undefined;

  createEffect(
    on(
      () => location.pathname,
      () => setOpen(false),
      { defer: true },
    ),
  );
  createEffect(() => {
    if (!open()) return;
    const outside = (e: Event) => {
      if (root && !root.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", outside);
    onCleanup(() => document.removeEventListener("pointerdown", outside));
  });

  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "Escape" && open()) {
      setOpen(false);
      button?.focus();
    }
  }
  const several = () => (session.server()?.profiles.length ?? 0) > 1;
  const navigate = useNavigate();
  // To the profile choice: the account pages need no profile, so dropping it
  // alone would leave them showing.
  function otherProfile() {
    session.switchProfile();
    navigate("/profiles");
  }

  return (
    <div class="profile-menu" ref={root} onKeyDown={onKeyDown}>
      <button
        type="button"
        class="avatar-button"
        ref={button}
        aria-label={t("shell.profileMenu", { name: props.name })}
        aria-haspopup="true"
        aria-expanded={open()}
        aria-controls={id}
        onClick={() => setOpen(!open())}
      >
        <Avatar name={props.name} color={props.color} size="s" />
      </button>
      <Show when={open()}>
        <ul class="menu-pop" id={id}>
          <li>
            <A href="/account">{t("shell.account")}</A>
          </li>
          <li>
            <A href="/account/devices">{t("shell.devices")}</A>
          </li>
          <Show when={session.me()?.user.canManage || session.me()?.user.isAdmin}>
            <li>
              <A href="/account/household">{t("shell.household")}</A>
            </li>
          </Show>
          <Show when={session.me()?.user.isAdmin}>
            <li>
              <a href="/admin/">{t("shell.admin")}</a>
            </li>
          </Show>
          <Show when={several()}>
            <li>
              <button type="button" onClick={otherProfile}>
                {t("shell.otherProfile")}
              </button>
            </li>
          </Show>
          <li>
            <button type="button" onClick={() => void session.signOut()}>
              {t("common.signOut")}
            </button>
          </li>
        </ul>
      </Show>
    </div>
  );
}
