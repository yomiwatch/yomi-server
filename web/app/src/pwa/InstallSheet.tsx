// "Add Yomi to your home screen" (install sheet): a bottom sheet offered once after a fresh login
// on a phone that has not installed the app yet.
import { createEffect, createSignal, on, Show, type JSX } from "solid-js";
import type { KeyValueStore } from "@yomiwatch/sdk/storage";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Dialog } from "../ui/Dialog";
import { Mark } from "../ui/Mark";
import { dismissInstallHint, installHint, installStore, readInstallEnv, savedPrompt, type InstallEnv } from "./install";

export interface InstallSheetProps {
  /** Overridable for tests. */
  env?: () => InstallEnv;
  store?: KeyValueStore;
  prompt?: () => (() => Promise<void>) | null;
}

export function InstallSheet(props: InstallSheetProps): JSX.Element {
  const session = useSession();
  const store = () => props.store ?? installStore;
  const [kind, setKind] = createSignal<"ios" | "android" | null>(null);
  let now = 0;

  createEffect(
    on(
      () => session.status() === "ready",
      (ready) => {
        if (!ready || !session.consumeFreshLogin()) return;
        const env = props.env ? props.env() : readInstallEnv(store());
        now = env.now;
        setKind(installHint(env));
      },
    ),
  );

  function dismiss(how: "later" | "done") {
    dismissInstallHint(how, store(), now);
    setKind(null);
  }

  async function install() {
    const prompt = (props.prompt ?? savedPrompt)();
    setKind(null);
    await prompt?.().catch(() => {});
  }

  return (
    <Show when={kind()}>
      {(k) => (
        <Dialog title={t("install.title")} variant="sheet" onClose={() => dismiss("later")}>
          <div class="install-sheet">
            <span class="install-grip" aria-hidden="true" />
            <div class="install-head">
              <span class="install-icon">
                <Mark class="install-mark" />
              </span>
              <div>
                <h2 class="install-title">
                  {t("install.title")}
                </h2>
                <p class="install-body">{t("install.body")}</p>
              </div>
            </div>
            <Show when={k() === "ios"}>
              <ol class="install-steps">
                <li>
                  <span class="install-num">1</span>
                  <span>{t("install.step1")}</span>
                  <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" role="img" aria-label={t("install.shareButton")}>
                    <path d="M12 3v12M7 8l5-5 5 5" />
                    <path d="M5 13v6a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-6" />
                  </svg>
                </li>
                <li>
                  <span class="install-num">2</span>
                  <span>
                    {t("install.step2")} <strong>{t("install.addToHome")}</strong>
                  </span>
                </li>
              </ol>
            </Show>
            <div class="install-actions">
              <button type="button" class="btn btn-outline" onClick={() => dismiss("later")}>
                {t("install.notNow")}
              </button>
              <Show
                when={k() === "android"}
                fallback={
                  <button type="button" class="btn btn-primary" data-autofocus onClick={() => dismiss("done")}>
                    {t("install.gotIt")}
                  </button>
                }
              >
                <button type="button" class="btn btn-primary" data-autofocus onClick={() => void install()}>
                  {t("install.install")}
                </button>
              </Show>
            </div>
          </div>
        </Dialog>
      )}
    </Show>
  );
}
