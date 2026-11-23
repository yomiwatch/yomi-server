// The centred frame of the screens before the admin pages (canvas
// "BeheerInstellen" / "BeheerInloggen"): the Yomi mark, optional first-start
// steps, a card with a title and intro, and an optional note below.
import { For, Show, type JSX } from "solid-js";
import { t } from "../i18n";
import Icon from "./Icon";

/** The first-start steps, in order (1-based `step`). */
const setupSteps = ["setup.steps.account", "setup.steps.library", "setup.steps.tv"];

export interface AuthFrameProps {
  /** Card heading (h1); without it only the brand and children are shown. */
  title?: string;
  intro?: string;
  /** Shows the first-start steps with this one (1–3) current. */
  step?: number;
  /** A muted note below the card. */
  note?: string;
  /** Wider card (the first-start form). */
  wide?: boolean;
  children?: JSX.Element;
}

export default function AuthFrame(props: AuthFrameProps) {
  return (
    <div class="auth-page">
      <div class="brand auth-brand">
        <span class="brand-mark">
          <Icon name="play" size={20} />
        </span>
        <span class="brand-text">
          <span class="brand-name">Yomi</span>
          <span class="brand-sub">{t("nav.server")}</span>
        </span>
      </div>
      <Show when={props.step}>
        {(step) => (
          <ol class="steps" aria-label={t("setup.steps.label")}>
            <For each={setupSteps}>
              {(key, i) => (
                <li class="step" classList={{ "step-current": i() + 1 === step(), "step-done": i() + 1 < step() }} aria-current={i() + 1 === step() ? "step" : undefined}>
                  <span class="step-number">{i() + 1 < step() ? <Icon name="check" size={14} strokeWidth={3} /> : i() + 1}</span>
                  {t(key)}
                </li>
              )}
            </For>
          </ol>
        )}
      </Show>
      <main id="main" class="auth-card" classList={{ "auth-card-wide": props.wide }}>
        <Show when={props.title}>
          <header class="auth-header">
            <h1>{props.title}</h1>
            <Show when={props.intro}>
              <p class="page-intro">{props.intro}</p>
            </Show>
          </header>
        </Show>
        {props.children}
      </main>
      <Show when={props.note}>
        <p class="auth-note">{props.note}</p>
      </Show>
    </div>
  );
}
