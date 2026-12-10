// "Set PIN" / "Change PIN" for a profile: 4 digits, checked here before
// PUT /profiles/{id}/pin {pin}. Also exports the PIN field and its check,
// which ProfileDialog uses when it adds a profile with a PIN.
import { createSignal } from "solid-js";
import { api } from "../api/client";
import type { Profile } from "../api/types";
import Button from "../components/Button";
import Dialog from "../components/Dialog";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";

/** The error of a PIN: undefined when it is 4 digits. */
export function checkPin(pin: string): string | undefined {
  return /^\d{4}$/.test(pin) ? undefined : t("pin.invalid");
}

export interface PinFieldProps {
  pin: string;
  onPin(v: string): void;
  error?: string;
  /** Focus the field when the dialog opens. */
  autofocus?: boolean;
}

/** "PIN": masked, numeric keyboard, at most 4 characters; "one-time-code" keeps browsers from offering to save it as a password. */
export function PinField(props: PinFieldProps) {
  return (
    <Field
      type="password"
      inputmode="numeric"
      autocomplete="one-time-code"
      maxlength={4}
      pattern="[0-9]*"
      class="field-narrow"
      data-autofocus={props.autofocus ? true : undefined}
      label={t("pin.pin")}
      value={props.pin}
      error={props.error}
      onInput={(e) => props.onPin(e.currentTarget.value)}
    />
  );
}

export interface PinDialogProps {
  profile: Profile;
  /** Change an existing PIN (else set a new one): only the title differs. */
  change: boolean;
  onClose(): void;
  /** The PIN was saved; the dialog should close. */
  onSaved(): void;
}

export default function PinDialog(props: PinDialogProps) {
  const [pin, setPin] = createSignal("");
  const [error, setError] = createSignal<string>();
  const formId = `pin-form-${props.profile.id}`;

  const save = createAction((p: string) => api("PUT", `/profiles/${props.profile.id}/pin`, { pin: p }).then(() => true));

  async function submit(e?: Event) {
    e?.preventDefault();
    const problem = checkPin(pin());
    setError(problem);
    if (problem) return;
    if (await save.run(pin())) props.onSaved();
  }

  return (
    <Dialog
      open
      title={props.change ? t("pinDialog.changeTitle") : t("pinDialog.setTitle")}
      onClose={() => props.onClose()}
      footer={
        <>
          <Button variant="secondary" onClick={() => props.onClose()}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" type="submit" form={formId} busy={save.pending()}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form id={formId} class="form" onSubmit={(e) => void submit(e)} novalidate>
        <p class="dialog-message">{t("pinDialog.intro", { name: props.profile.name })}</p>
        <PinField autofocus pin={pin()} onPin={setPin} error={error()} />
        <ErrorText>{save.error() ? errorText(save.error()!) : undefined}</ErrorText>
      </form>
    </Dialog>
  );
}
