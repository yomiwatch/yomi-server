// "Pair a TV": the code a TV shows (six boxes in two groups of three) and
// where the TV will end up. Pairing is a plain request: no password (D2).
import { createEffect, createSignal, For, on, Show, type JSX } from "solid-js";
import { CODE_ALPHABET, codeFromScan, normalizeCode } from "@yomiwatch/sdk/pairing/code";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Avatar } from "../ui/Avatar";
import { Button } from "../ui/Button";
import { ErrorText, failureText } from "../ui/ErrorText";

const LENGTH = 6;
const empty = () => Array.from({ length: LENGTH }, () => "");

/** Only the characters a code can hold, upper-cased. */
const codeChars = (text: string) => Array.from(text.toUpperCase()).filter((c) => CODE_ALPHABET.includes(c));

const hasCamera = () => typeof navigator !== "undefined" && typeof navigator.mediaDevices?.getUserMedia === "function";

export function PairCard(props: { initialCode?: string; fromQr?: boolean; onPaired(): void; onScan?: () => void }): JSX.Element {
  const session = useSession();
  const [chars, setChars] = createSignal<string[]>(empty());
  const [fromQr, setFromQr] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  const [problem, setProblem] = createSignal<string | null>(null);
  const [done, setDone] = createSignal(false);
  const boxes: HTMLInputElement[] = [];

  const code = () => normalizeCode(chars().join(""));
  const focus = (i: number) => boxes[Math.max(0, Math.min(LENGTH - 1, i))]?.focus();

  function edited(next: string[]) {
    setChars(next);
    setDone(false);
    setProblem(null);
  }

  // A code handed in (from /pair or, later, the scanner) fills all six boxes.
  createEffect(
    on(
      () => [props.initialCode, props.fromQr] as const,
      ([raw, qr]) => {
        const c = raw ? codeFromScan(raw) : null;
        if (!c) return;
        edited(c.split(""));
        setFromQr(qr === true);
      },
    ),
  );

  /** Text typed or pasted into box `i`: a whole code (also a /p/ URL) fills every box, else characters from `i` on. */
  function put(i: number, text: string, el: HTMLInputElement) {
    const whole = codeFromScan(text);
    if (whole) {
      edited(whole.split(""));
      el.value = whole[i];
      focus(LENGTH - 1);
      return;
    }
    const typed = codeChars(text);
    const next = [...chars()];
    if (typed.length === 0) {
      if (text === "") next[i] = "";
      else {
        el.value = next[i];
        return;
      }
    }
    let j = i;
    for (const c of typed) {
      if (j >= LENGTH) break;
      next[j++] = c;
    }
    edited(next);
    el.value = next[i];
    if (typed.length > 0) focus(j);
  }

  function onPaste(i: number, e: ClipboardEvent & { currentTarget: HTMLInputElement }) {
    e.preventDefault();
    const text = e.clipboardData?.getData("text") ?? "";
    // Something that is neither a code nor a /p/ URL fills nothing.
    if (codeFromScan(text) || /^[\s\w-]*$/.test(text)) put(i, text, e.currentTarget);
  }

  function onKeyDown(i: number, e: KeyboardEvent & { currentTarget: HTMLInputElement }) {
    if (e.key === "Backspace" && e.currentTarget.value === "" && i > 0) {
      e.preventDefault();
      const next = [...chars()];
      next[i - 1] = "";
      edited(next);
      focus(i - 1);
    } else if (e.key === "ArrowLeft" && i > 0) {
      e.preventDefault();
      focus(i - 1);
    } else if (e.key === "ArrowRight" && i < LENGTH - 1) {
      e.preventDefault();
      focus(i + 1);
    }
  }

  async function submit(e: Event) {
    e.preventDefault();
    const c = code();
    if (!c || busy()) return;
    setBusy(true);
    setProblem(null);
    try {
      await session.web.claimDevice(c);
      setChars(empty());
      setFromQr(false);
      setDone(true);
      props.onPaired();
    } catch (err) {
      // The code stays in the boxes, so the user can fix it or try again.
      if (!session.handleAuthError(err)) setProblem(failureText(err));
    } finally {
      setBusy(false);
    }
  }

  /** A profile-only user's TV is locked to their profile. */
  const ownProfile = () => {
    const me = session.me();
    return me && me.user.profileId !== null ? me.profile : null;
  };

  const box = (i: number) => (
    <input
      ref={(el) => (boxes[i] = el)}
      class="pair-box"
      type="text"
      inputmode="text"
      autocomplete="off"
      autocapitalize="characters"
      spellcheck={false}
      aria-label={t("pair.char", { n: i + 1 })}
      value={chars()[i]}
      onFocus={(e) => e.currentTarget.select()}
      onInput={(e) => put(i, e.currentTarget.value, e.currentTarget)}
      onPaste={(e) => onPaste(i, e)}
      onKeyDown={(e) => onKeyDown(i, e)}
    />
  );

  return (
    <section class="pair-card" aria-labelledby="pair-title">
      <div class="pair-head">
        <h2 id="pair-title">{t("pair.title")}</h2>
        <p>{t("pair.text")}</p>
      </div>
      <Show when={fromQr()}>
        <div class="pair-qr">
          <span class="pair-qr-icon" aria-hidden="true">
            <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <rect x="2" y="4" width="20" height="13" rx="2" />
              <path d="M8 21h8M12 17v4" />
            </svg>
          </span>
          <div class="pair-qr-text">
            <span class="pair-qr-name">{t("pair.newTv")}</span>
            <span class="pair-qr-note">{t("pair.fromQr")}</span>
          </div>
        </div>
      </Show>
      <form class="pair-row" onSubmit={(e) => void submit(e)}>
        <div class="pair-code" role="group" aria-label={t("pair.code")}>
          <For each={[0, 1, 2]}>{box}</For>
          <span class="pair-dash" aria-hidden="true" />
          <For each={[3, 4, 5]}>{box}</For>
        </div>
        <Button type="submit" class="pair-submit" disabled={!code() || busy()} aria-busy={busy()}>
          {t("pair.submit")}
        </Button>
      </form>
      {/* Against pairing links sent by someone else (I3): no password, so this line. */}
      <p class="pair-warning">{t("pair.inFront")}</p>
      <Show
        when={ownProfile()}
        fallback={
          <p class="pair-target">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
              <circle cx="12" cy="12" r="9" />
              <path d="M12 11v6M12 7.5v.5" />
            </svg>
            <span>{t("pair.household", { household: session.me()?.household.name ?? "" })}</span>
          </p>
        }
      >
        {(p) => (
          <div class="pair-target pair-target-profile">
            <Avatar name={p().name} color={p().color} size="s" />
            <p>{t("pair.locked", { name: p().name }) + (p().hasPin ? t("pair.lockedPin") : "")}</p>
          </div>
        )}
      </Show>
      <ErrorText message={problem()} />
      <Show when={done()}>
        <p class="pair-done" role="status">
          {t("pair.done")}
        </p>
      </Show>
      <Show when={props.onScan && hasCamera()}>
        <Button variant="outline" class="pair-scan" onClick={() => props.onScan?.()}>
          <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
            <path d="M4 8V5a1 1 0 0 1 1-1h3M16 4h3a1 1 0 0 1 1 1v3M20 16v3a1 1 0 0 1-1 1h-3M8 20H5a1 1 0 0 1-1-1v-3" />
            <rect x="8" y="8" width="8" height="8" rx="1" />
          </svg>
          {t("pair.scan")}
        </Button>
      </Show>
    </section>
  );
}
