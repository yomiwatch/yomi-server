// The bar at the bottom of a settings page: "You have unsaved changes" with
// Discard and Save while something changed (or is saving), "Settings saved."
// for a moment afterwards. Put it inside the page's <form onSubmit={form.submit}>.
import { createUniqueId, Show } from "solid-js";
import { t } from "../i18n";
import type { SettingsForm } from "../settingsForm";
import Button from "./Button";
import ErrorText from "./ErrorText";

export interface SaveBarProps {
  // never: the bar does not care which changes the page saves.
  form: SettingsForm<never>;
  /** An error to show in the bar (the page picks it from form.save.error()). */
  errorText?: string;
}

export default function SaveBar(props: SaveBarProps) {
  const textId = createUniqueId();
  const f = () => props.form;
  const open = () => f().dirty() || f().save.pending();
  return (
    <Show when={open() || f().saved()}>
      <div
        class="save-bar"
        classList={{ "save-bar-dirty": open() }}
        ref={(el) => f().bindBar(el)}
        role="region"
        aria-labelledby={textId}
      >
        <Show
          when={open()}
          fallback={
            <span class="save-bar-text success-text" id={textId} ref={(el) => f().bindNotice(el)} tabindex="-1" role="status">
              {t("settings.saved")}
            </span>
          }
        >
          <span class="save-bar-text" id={textId}>
            {t("settings.unsaved")}
          </span>
          <ErrorText class="save-bar-error">{props.errorText}</ErrorText>
          <div class="save-bar-actions">
            <Button disabled={f().save.pending()} onClick={() => f().discard()}>
              {t("settings.discard")}
            </Button>
            <Button type="submit" variant="primary" busy={f().save.pending()}>
              {t("common.save")}
            </Button>
          </div>
        </Show>
      </div>
    </Show>
  );
}
