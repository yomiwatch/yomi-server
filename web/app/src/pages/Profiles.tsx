// "Wie kijkt er?": the profile choice. While a profile waits for its PIN the
// same route shows the PIN page.
import { A } from "@solidjs/router";
import { createSignal, For, Show, type JSX } from "solid-js";
import type { Profile } from "@core/api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Avatar } from "../ui/Avatar";
import { ErrorText, failureText } from "../ui/ErrorText";
import { Mark } from "../ui/Mark";
import Pin from "./Pin";

export default function Profiles(): JSX.Element {
  const session = useSession();
  const [error, setError] = createSignal<string | null>(null);
  const profiles = () => session.server()?.profiles ?? [];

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
          <Mark class="topbar-mark" />
          <span class="topbar-name">Yomi</span>
          <button type="button" class="link-button" onClick={() => void session.signOut()}>
            {t("common.signOut")}
          </button>
        </header>
        <main class="profiles-main">
          <h1>{t("profiles.title")}</h1>
          <ul class="profile-list">
            <For each={profiles()}>
              {(p) => (
                <li>
                  <button
                    type="button"
                    class="profile"
                    aria-label={p.hasPin ? t("profiles.withPin", { name: p.name }) : p.name}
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
                    <span class="profile-name">{p.name}</span>
                  </button>
                </li>
              )}
            </For>
          </ul>
          <ErrorText message={error()} />
          <Show when={session.me()?.user.canManage}>
            <A class="btn btn-outline" href="/account/huishouden">
              {t("profiles.manage")}
            </A>
          </Show>
        </main>
        <footer class="page-foot">
          {t("profiles.footer", { household: session.me()?.household.name ?? "", server: session.server()?.name ?? "" })}
        </footer>
      </div>
    </Show>
  );
}
