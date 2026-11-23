// The 6-character pairing code as six boxes (two groups of three). Only the
// pairing alphabet is accepted (no 0/O/1/I), typed letters are uppercased,
// pasting a code (spaces and dashes are ignored) fills the boxes, and
// Backspace in an empty box clears the previous one. The value is always a
// contiguous string of 0..6 characters; you can only type in the first empty
// box or overwrite a filled one. Roving tabindex: only the first empty box
// (or the last box when full) is a tab stop, so Tab enters and leaves the
// group in one step; arrows and Backspace move between the boxes.
import { For } from "solid-js";
import { t } from "../i18n";

export const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789";
export const codeLength = 6;

/** Uppercases s and keeps only pairing-alphabet characters. */
export function normalizeCode(s: string): string {
  return [...s.toUpperCase()].filter((c) => codeAlphabet.includes(c)).join("");
}

export interface CodeInputProps {
  value: string;
  onInput: (value: string) => void;
  /** Accessible name of the group (default "Pairing code"). */
  label?: string;
  /** Id of an error or hint text for the group. */
  describedBy?: string;
  invalid?: boolean;
  disabled?: boolean;
}

export default function CodeInput(props: CodeInputProps) {
  const boxes: HTMLInputElement[] = [];

  // Writes the value into the boxes (also undoing a rejected keystroke,
  // which the DOM shows although the value did not change).
  function sync(value: string) {
    boxes.forEach((b, i) => {
      b.value = value[i] ?? "";
    });
  }

  function focusBox(i: number) {
    boxes[Math.max(0, Math.min(codeLength - 1, i))]?.focus();
  }

  // Puts chars at position i (overwriting) and returns the new value.
  function place(i: number, chars: string): string {
    const v = props.value;
    const at = Math.min(i, v.length);
    return (v.slice(0, at) + chars + v.slice(at + chars.length)).slice(0, codeLength);
  }

  function emit(next: string, focus: number) {
    if (next !== props.value) props.onInput(next);
    sync(next);
    focusBox(focus);
  }

  function onBoxInput(i: number, e: InputEvent & { currentTarget: HTMLInputElement }) {
    const raw = e.currentTarget.value;
    // A typed character replaces the old one: the box then holds old + new.
    const old = props.value[i] ?? "";
    const typed = old && raw.length > 1 && raw.startsWith(old) ? raw.slice(old.length) : raw;
    const chars = normalizeCode(typed);
    if (chars === "") {
      sync(props.value);
      return;
    }
    const at = Math.min(i, props.value.length);
    emit(place(at, chars), at + chars.length);
  }

  function onPaste(i: number, e: ClipboardEvent) {
    e.preventDefault();
    const chars = normalizeCode(e.clipboardData?.getData("text") ?? "");
    if (chars === "") return;
    const at = chars.length >= codeLength ? 0 : Math.min(i, props.value.length);
    emit(place(at, chars.slice(0, codeLength)), at + chars.length);
  }

  function onKeyDown(i: number, e: KeyboardEvent) {
    if (e.key === "Backspace") {
      e.preventDefault();
      const v = props.value;
      if (i < v.length) {
        emit(v.slice(0, i) + v.slice(i + 1), i);
      } else if (v.length > 0) {
        emit(v.slice(0, -1), v.length - 1);
      }
    } else if (e.key === "ArrowLeft") {
      e.preventDefault();
      focusBox(i - 1);
    } else if (e.key === "ArrowRight") {
      e.preventDefault();
      focusBox(Math.min(i + 1, props.value.length));
    }
  }

  // Keep typing contiguous: a click on a box past the end goes to the first empty one.
  function onFocus(i: number, e: FocusEvent & { currentTarget: HTMLInputElement }) {
    if (i > props.value.length) {
      focusBox(props.value.length);
      return;
    }
    e.currentTarget.select();
  }

  return (
    <div
      class="code-input"
      role="group"
      aria-label={props.label ?? t("codeInput.label")}
      aria-describedby={props.describedBy}
    >
      <For each={[0, 1]}>
        {(half) => (
          <div class="code-input-half">
            <For each={[0, 1, 2]}>
              {(j) => {
                const i = half * 3 + j;
                return (
                  <input
                    ref={(el) => (boxes[i] = el)}
                    class="code-box"
                    type="text"
                    inputmode="text"
                    autocapitalize="characters"
                    autocomplete={i === 0 ? "one-time-code" : "off"}
                    spellcheck={false}
                    maxLength={codeLength}
                    aria-label={t("codeInput.char", { n: i + 1 })}
                    aria-invalid={props.invalid ? "true" : undefined}
                    disabled={props.disabled}
                    tabindex={i === Math.min(props.value.length, codeLength - 1) ? 0 : -1}
                    value={props.value[i] ?? ""}
                    onInput={(e) => onBoxInput(i, e)}
                    onPaste={(e) => onPaste(i, e)}
                    onKeyDown={(e) => onKeyDown(i, e)}
                    onFocus={(e) => onFocus(i, e)}
                  />
                );
              }}
            </For>
          </div>
        )}
      </For>
    </div>
  );
}
