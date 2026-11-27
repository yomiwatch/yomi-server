// The account pages' frame: a side list on a desktop; on a phone `/account` is
// that list as a full screen and each item opens its page. Outside the shell,
// so the pages work before a profile is chosen.
import { A, useNavigate } from "@solidjs/router";
import { createEffect, createSignal, onCleanup, Show, type JSX, type ParentProps } from "solid-js";
import { t } from "../i18n";
import { useAppLocation } from "../appPath";
import { NavLink } from "../ui/NavLink";
import { useSession } from "../state/session";
import { Mark } from "../ui/Mark";

const NARROW = "(max-width: 767px)";

const ICONS = {
  devices: "M4 4h16a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2zM8 21h8M12 17v4",
  household: "M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7zM2.5 20c.8-3.5 3.4-5.5 6.5-5.5s5.7 2 6.5 5.5M17 12a2.5 2.5 0 1 0 0-5M18 15c1.8.6 3 2.2 3.5 4.5",
  password: "M7 11h10a2 2 0 0 1 2 2v6a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2v-6a2 2 0 0 1 2-2zM8 11V8a4 4 0 0 1 8 0v3",
  admin: "M12 3l8 3v6c0 4.5-3.2 8-8 9-4.8-1-8-4.5-8-9V6l8-3z",
  signOut: "M15 4h4a1 1 0 0 1 1 1v14a1 1 0 0 1-1 1h-4M10 16l4-4-4-4M14 12H4",
};

/** True while the viewport is a phone's (max-width 767px); follows resizes. */
function useNarrow(): () => boolean {
  const query = typeof window.matchMedia === "function" ? window.matchMedia(NARROW) : null;
  const [narrow, setNarrow] = createSignal(query?.matches ?? false);
  if (query) {
    const onChange = (e: MediaQueryListEvent) => setNarrow(e.matches);
    query.addEventListener?.("change", onChange);
    onCleanup(() => query.removeEventListener?.("change", onChange));
  }
  return narrow;
}

function Icon(props: { path: string }): JSX.Element {
  return (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
      <path d={props.path} />
    </svg>
  );
}

function AccountNav(): JSX.Element {
  const session = useSession();
  return (
    <nav class="account-nav" aria-label={t("account.nav")}>
      <NavLink href="/account/devices">
        <Icon path={ICONS.devices} />
        {t("shell.devices")}
      </NavLink>
      <Show when={session.me()?.user.canManage || session.me()?.user.isAdmin}>
        <NavLink href="/account/household">
          <Icon path={ICONS.household} />
          {t("shell.household")}
        </NavLink>
      </Show>
      <NavLink href="/account/password">
        <Icon path={ICONS.password} />
        {t("shell.password")}
      </NavLink>
      <Show when={session.me()?.user.isAdmin}>
        <a href="/admin/">
          <Icon path={ICONS.admin} />
          {t("shell.admin")}
        </a>
      </Show>
      <button type="button" onClick={() => void session.signOut()}>
        <Icon path={ICONS.signOut} />
        {t("common.signOut")}
      </button>
    </nav>
  );
}

export default function AccountLayout(props: ParentProps): JSX.Element {
  const session = useSession();
  const location = useAppLocation();
  const navigate = useNavigate();
  const narrow = useNarrow();
  const atIndex = () => location.pathname.replace(/\/+$/, "") === "/account";

  // A desktop has no menu-only screen: /account shows the first page.
  createEffect(() => {
    if (!narrow() && atIndex()) navigate("/account/devices", { replace: true });
  });

  return (
    <div class="account">
      <header class="account-top">
        <A class="account-brand" href="/" aria-label={t("account.brand")}>
          <Mark class="account-mark" />
          <span class="account-name">Yomi</span>
        </A>
      </header>
      <div class="account-body">
        <Show when={!narrow() || atIndex()}>
          <aside class="account-side">
            <div class="account-who">
              <span class="account-who-label">{t("account.signedInAs")}</span>
              <span class="account-who-name">{session.me()?.user.username}</span>
              <span class="account-who-household">{t("account.household", { name: session.me()?.household.name ?? "" })}</span>
            </div>
            <AccountNav />
          </aside>
        </Show>
        <Show when={!narrow() || !atIndex()}>
          <main class="account-main" id="main" tabindex="-1">
            <Show when={narrow()}>
              <A class="account-back" href="/account">
                ‹ {t("account.back")}
              </A>
            </Show>
            {props.children}
          </main>
        </Show>
      </div>
    </div>
  );
}
