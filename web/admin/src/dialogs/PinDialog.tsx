// "Set PIN" / "Change PIN" for a profile: 4 digits twice, checked here
// before PUT /profiles/{id}/pin {pin}. Also exports the two PIN fields and
// their check, which ProfileDialog uses when it adds a profile with a PIN.
import { createSignal } from "solid-js";
import { api } from "../api/client";
import type { Profile } from "../api/types";
import Button from "../components/Button";
import Dialog from "../components/Dialog";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";

/** The error of a PIN and its repeat: undefined when they are fine. */
export function checkPin(pin: string, repeat: string): { pin?: string; repeat?: string } | undefined {
  if (!/^\d{4}$/.test(pin)) return { pin: t("pin.invalid") };
  if (repeat !== pin) return { repeat: t("pin.mismatch") };
  return undefined;
}

export interface PinFieldsProps {
  pin: string;
  repeat: string;
  onPin(v: string): void;
  onRepeat(v: string): void;
  errors?: { pin?: string; repeat?: string };
  /** Focus the first field when the dialog opens. */
  autofocus?: boolean;
}

/** "PIN" and "Repeat PIN": masked, numeric keyboard, at most 4 characters; "one-time-code" keeps browsers from offering to save them as a password. */
export function PinFields(props: PinFieldsProps) {
  const common = { type: "password", inputmode: "numeric" as const, autocomplete: "one-time-code", maxlength: 4, pattern: "[0-9]*", class: "field-narrow" };
  return (
    <div class="form-row">
      <Field
        {...common}
        data-autofocus={props.autofocus ? true : undefined}
        label={t("pin.pin")}
        value={props.pin}
        error={props.errors?.pin}
        onInput={(e) => props.onPin(e.currentTarget.value)}
      />
      <Field
        {...common}
        label={t("pin.repeat")}
        value={props.repeat}
        error={props.errors?.repeat}
        onInput={(e) => props.onRepeat(e.currentTarget.value)}
      />
    </div>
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
  const [repeat, setRepeat] = createSignal("");
  const [errors, setErrors] = createSignal<{ pin?: string; repeat?: string }>();
  const formId = `pin-form-${props.profile.id}`;

  const save = createAction((p: string) => api("PUT", `/profiles/${props.profile.id}/pin`, { pin: p }).then(() => true));

  async function submit(e?: Event) {
    e?.preventDefault();
    const problem = checkPin(pin(), repeat());
    setErrors(problem);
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
        <PinFields
          autofocus
          pin={pin()}
          repeat={repeat()}
          onPin={setPin}
          onRepeat={setRepeat}
          errors={errors()}
        />
        <ErrorText>{save.error() ? errorText(save.error()!) : undefined}</ErrorText>
      </form>
    </Dialog>
  );
}
