import { createSignal, For, onCleanup, onMount, Show, type JSX } from "solid-js";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Avatar } from "../ui/Avatar";
import { ErrorText, failureText } from "../ui/ErrorText";
import { Mark } from "../ui/Mark";

const LENGTH = 4;
const KEYS = ["1", "2", "3", "4", "5", "6", "7", "8", "9", "", "0", "back"] as const;

export default function Pin(): JSX.Element {
  const session = useSession();
  const [digits, setDigits] = createSignal("");
  const [error, setError] = createSignal<string | null>(null);
  const [busy, setBusy] = createSignal(false);

  async function add(d: string) {
    if (busy() || digits().length >= LENGTH) return;
    const next = digits() + d;
    setDigits(next);
    setError(null);
    if (next.length < LENGTH) return;
    setBusy(true);
    try {
      // On success the status changes and the router moves on.
      await session.enterPin(next);
    } catch (e) {
      setDigits("");
      setError(failureText(e));
    } finally {
      setBusy(false);
    }
  }

  function erase() {
    if (!busy()) setDigits(digits().slice(0, -1));
  }

  function onKey(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (/^[0-9]$/.test(e.key)) void add(e.key);
    else if (e.key === "Backspace") erase();
  }
  onMount(() => window.addEventListener("keydown", onKey));
  onCleanup(() => window.removeEventListener("keydown", onKey));

  const profile = () => session.pinFor();
  return (
    <div class="page pin">
      <header class="topbar">
        <span class="topbar-mark" role="img" aria-label="Yomi">
          <Mark />
        </span>
        <button type="button" class="link-button" onClick={() => void session.signOut()}>
          {t("common.signOut")}
        </button>
      </header>
      <main class="pin-main">
        <Show when={profile()}>
          {(p) => (
            <>
              <Avatar name={p().name} color={p().color} size="m" />
              <h1>{t("pin.title", { name: p().name })}</h1>
            </>
          )}
        </Show>
        <p class="pin-sub">{t("pin.sub")}</p>
        <div class="dots" role="group" aria-label={t("pin.progress", { filled: digits().length })}>
          <For each={[0, 1, 2, 3]}>{(i) => <span class="dot" classList={{ filled: i < digits().length }} />}</For>
        </div>
        <ErrorText message={error()} />
        <div class="keypad" role="group" aria-label={t("pin.keypad")}>
          <For each={KEYS}>
            {(k) =>
              k === "" ? (
                <span />
              ) : k === "back" ? (
                <button type="button" class="key key-clear" aria-label={t("pin.clearLabel")} onClick={erase}>
                  {t("pin.clear")}
                </button>
              ) : (
                <button type="button" class="key" onClick={() => void add(k)}>
                  {k}
                </button>
              )
            }
          </For>
        </div>
        <Show when={(session.server()?.profiles.length ?? 0) > 1}>
          <button type="button" class="link-button" onClick={() => session.switchProfile()}>
            {t("pin.other")}
          </button>
        </Show>
      </main>
    </div>
  );
}
