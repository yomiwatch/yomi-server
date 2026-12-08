// The frame every settings page shares: the heading (the section's name),
// loading and its error, the form with the save bar, and the question
// before leaving with unsaved input. Also the focus handling of the page
// (createPageFocus) and its errors of Save (createSaveErrors): at their
// field, or in the bar.
import { Show, type Accessor, type JSX } from "solid-js";
import type { Settings } from "../../api/types";
import Button from "../../components/Button";
import ErrorText from "../../components/ErrorText";
import PageLoading from "../../components/PageLoading";
import SaveBar from "../../components/SaveBar";
import { errorText, t } from "../../i18n";
import type { SettingsForm, SettingsSection } from "../../settingsForm";
import AppPage from "../AppPage";

/** The page's heading and form, and the control last changed. */
export interface PageFocus {
  heading?: HTMLHeadingElement;
  form?: HTMLFormElement;
  lastEdited?: HTMLElement;
  /** Where Discard puts the focus: the control last changed, else the heading. */
  afterDiscard: () => HTMLElement | undefined;
  /** Moves the focus (and the view) to the first field marked invalid. */
  firstInvalid: () => void;
}

/** Creates the focus handling of one settings page (SettingsPage fills in its elements). */
export function createPageFocus(): PageFocus {
  const f: PageFocus = {
    afterDiscard: () => (f.lastEdited?.isConnected ? f.lastEdited : f.heading),
    firstInvalid() {
      const el = f.form?.querySelector<HTMLElement>('[aria-invalid="true"]');
      if (!el) return;
      el.focus({ preventScroll: true });
      el.scrollIntoView?.({ block: "center" });
    },
  };
  return f;
}

/**
 * The errors of Save: those of `fieldOf` (code → field) show at their field,
 * the rest in the save bar. `pageInvalid` is input the page refused itself.
 */
export function createSaveErrors(form: SettingsForm<never>, fieldOf: Record<string, string>, pageInvalid: () => boolean) {
  /** The translated error of Save for this field, if any. */
  const field = (name: string) => {
    const e = form.save.error();
    return e && fieldOf[e.code] === name ? errorText(e) : undefined;
  };
  /** An error is shown at a field (the bar points there). */
  const atField = () => {
    const e = form.save.error();
    return pageInvalid() || !!(e && fieldOf[e.code]);
  };
  /** The text of the save bar's error. */
  const bar = () => {
    const e = form.save.error();
    if (e && !fieldOf[e.code]) return errorText(e);
    return atField() ? t("settings.checkFields") : undefined;
  };
  return { field, atField, bar };
}

export interface SettingsPageProps {
  section: SettingsSection;
  form: SettingsForm<never>;
  focus: PageFocus;
  /** The save bar's error. */
  barError?: string;
  /** The cards inside the form, once the settings are loaded. */
  children: (s: Accessor<Settings>) => JSX.Element;
  /** Dialogs (outside the form). */
  dialogs?: JSX.Element;
}

export default function SettingsPage(props: SettingsPageProps) {
  const form = () => props.form;
  const track = (e: Event) => (props.focus.lastEdited = e.target as HTMLElement);
  return (
    <AppPage nav="settings" section={props.section}>
      <header class="page-header">
        <h1 id="settings-page-title" ref={(el) => (props.focus.heading = el)} tabindex="-1">
          {t(`nav.settings.${props.section}`)}
        </h1>
      </header>

      <Show when={form().loadError()}>
        {(e) => (
          <div class="form-actions">
            <ErrorText>{errorText(e())}</ErrorText>
            <Button size="sm" onClick={() => void form().load()}>
              {t("common.retry")}
            </Button>
          </div>
        )}
      </Show>
      <Show when={!form().settings() && !form().loadError()}>
        <PageLoading />
      </Show>

      <Show when={form().settings()}>
        {(s) => (
          <form
            class="settings-form"
            ref={(el) => (props.focus.form = el)}
            onSubmit={(e) => void form().submit(e)}
            onInput={track}
            onChange={track}
            novalidate
          >
            {props.children(s)}
            <SaveBar form={form()} errorText={props.barError} />
          </form>
        )}
      </Show>

      {props.dialogs}
      {form().guard.confirm}
    </AppPage>
  );
}
