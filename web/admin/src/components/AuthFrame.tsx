// The centred frame of the screens before the admin pages (canvas
// "BeheerInstellen" / "BeheerInloggen"): the Yomi mark, optional first-start
// steps, a card with a title and intro, and an optional note below. With a
// title it is a page: it sets the document title and takes focus after a
// page change (page.ts). The steps are never wider than the card: they
// share its width in equal columns (number above label), and on a phone only
// the current step's label shows (the others stay for screen readers).
import { children, For, Show, type JSX } from "solid-js";
import { t } from "../i18n";
import Icon from "./Icon";
import Mark from "./Mark";
import { usePage } from "./page";

/** The first-start steps, in order (1-based `step`); the TV one is last. */
const setupSteps = ["setup.steps.account", "setup.steps.library", "setup.steps.address", "setup.steps.tv"];

export interface AuthFrameProps {
  /** Card heading (h1); without it only the brand and children are shown. */
  title?: string;
  intro?: string;
  /** Shows the first-start steps with this one (1–4) current. */
  step?: number;
  /**
   * Whether the TV step is available (default true): not when the address
   * is set up later, as pairing a TV needs an address. It is then shown
   * muted, with a hint for screen readers.
   */
  tvStep?: boolean;
  /** A muted note below the card. */
  note?: string;
  /** Wider card (the first-start form). */
  wide?: boolean;
  /** Widest card (the first-start library and TV steps). */
  xwide?: boolean;
  /** Below the card, above the note (e.g. "Later" and "Next"). */
  footer?: JSX.Element;
  children?: JSX.Element;
}

export default function AuthFrame(props: AuthFrameProps) {
  // Resolved once: reading props.footer twice would build its elements twice.
  const footer = children(() => props.footer);
  let heading: HTMLHeadingElement | undefined;
  // The untitled frame is the loading screen: not a page of its own.
  if (props.title !== undefined) usePage(() => props.title ?? "", () => heading);
  return (
    <div class="auth-page">
      <div class="brand auth-brand">
        <span class="brand-mark">
          <Mark size={32} />
        </span>
        <span class="brand-text">
          <span class="brand-name">Yomi</span>
          <span class="brand-sub">{t("nav.server")}</span>
        </span>
      </div>
      <Show when={props.step}>
        {(step) => (
          <ol
            class="steps"
            classList={{ "steps-wide": props.wide, "steps-xwide": props.xwide }}
            aria-label={t("setup.steps.label")}
          >
            <For each={setupSteps}>
              {(key, i) => {
                const n = i() + 1;
                const unavailable = () => key === "setup.steps.tv" && props.tvStep === false;
                return (
                  <li
                    class="step"
                    classList={{ "step-current": n === step(), "step-done": n < step(), "step-disabled": unavailable() }}
                    aria-current={n === step() ? "step" : undefined}
                  >
                    <span class="step-number">{n < step() ? <Icon name="check" size={14} strokeWidth={3} /> : n}</span>
                    <span class="step-label">{t(key)}</span>
                    <Show when={unavailable()}>
                      <span class="sr-only"> {t("setup.steps.tvUnavailable")}</span>
                    </Show>
                  </li>
                );
              }}
            </For>
          </ol>
        )}
      </Show>
      <main id="main" class="auth-card" classList={{ "auth-card-wide": props.wide, "auth-card-xwide": props.xwide }}>
        <Show when={props.title}>
          <header class="auth-header">
            <h1 ref={heading}>{props.title}</h1>
            <Show when={props.intro}>
              <p class="page-intro">{props.intro}</p>
            </Show>
          </header>
        </Show>
        {props.children}
      </main>
      <Show when={footer()}>
        <div class="auth-footer" classList={{ "auth-footer-xwide": props.xwide }}>
          {footer()}
        </div>
      </Show>
      <Show when={props.note}>
        <p class="auth-note">{props.note}</p>
      </Show>
    </div>
  );
}
