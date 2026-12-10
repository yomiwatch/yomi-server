// "Who's watching?": the profile choice. While a profile waits for its PIN the
// same route shows the PIN page.
import { A } from "@solidjs/router";
import { createSignal, For, Show, type JSX } from "solid-js";
import type { Profile } from "@yomiwatch/sdk/api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Avatar } from "../ui/Avatar";
import { ErrorText, failureText } from "../ui/ErrorText";
import Pin from "./Pin";
import { Mark } from "../ui/Mark";

export default function Profiles(): JSX.Element {
  const session = useSession();
  const [error, setError] = createSignal<string | null>(null);
  const profiles = () => session.server()?.profiles ?? [];
  // A new household has no profiles yet: who may manage it adds the first one there.
  const canManage = () => session.me()?.user.canManage === true || session.me()?.user.isAdmin === true;

  async function pick(p: Profile) {
    setError(null);
    try {
      // On success the status changes and the router moves on.
      await session.choose(p);
    } catch (e) {
      setError(failureText(e));
    }
  }

  return (
    <Show when={session.status() !== "pin"} fallback={<Pin />}>
      <div class="page profiles">
        <header class="topbar">
          <span class="topbar-mark" role="img" aria-label="Yomi">
            <Mark />
          </span>
          <button type="button" class="link-button" onClick={() => void session.signOut()}>
            {t("common.signOut")}
          </button>
        </header>
        <main class="profiles-main">
          <h1>{t("profiles.title")}</h1>
          <Show when={session.server() && profiles().length === 0}>
            <div class="profiles-empty">
              <p>{canManage() ? t("hh.noProfilesText") : t("profiles.noneAsk")}</p>
              <Show when={canManage()}>
                <A class="btn btn-primary" href="/account/household">
                  {t("hh.addProfile")}
                </A>
              </Show>
            </div>
          </Show>
          <ul class="profile-list">
            <For each={profiles()}>
              {(p) => (
                <li>
                  <button
                    type="button"
                    class="profile"
                    onClick={() => void pick(p)}
                  >
                    <span class="profile-avatar">
                      <Avatar name={p.name} color={p.color} size="l" />
                      <Show when={p.hasPin}>
                        <span class="lock" aria-hidden="true">
                          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                            <rect x="5" y="11" width="14" height="10" rx="2" />
                            <path d="M8 11V8a4 4 0 0 1 8 0v3" />
                          </svg>
                        </span>
                      </Show>
                    </span>
                    {/* Named by its content, not aria-label: a label that differs from the visible text (the avatar's letter) fails WCAG 2.5.3. */}
                    <Show when={p.hasPin} fallback={<span class="profile-name">{p.name}</span>}>
                      <span class="profile-name" aria-hidden="true">
                        {p.name}
                      </span>
                      <span class="sr-only">{t("profiles.withPin", { name: p.name })}</span>
                    </Show>
                  </button>
                </li>
              )}
            </For>
          </ul>
          <ErrorText message={error()} />
        </main>
      </div>
    </Show>
  );
}
