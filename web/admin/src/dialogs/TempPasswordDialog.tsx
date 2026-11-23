// Shows a new administrator's temporary password (after "Add administrator"
// or "New password") exactly once: read-only and monospace, with "Copy"
// (navigator.clipboard; when that fails the text is selected with a hint to
// press Ctrl+C / Cmd+C). The server never shows it again, so the dialog only
// closes with "Done", Escape or its close button, never by the backdrop.
// Mount it while it should be open.
import { createSignal, createUniqueId, Show } from "solid-js";
import Button from "../components/Button";
import Dialog from "../components/Dialog";
import Field from "../components/Field";
import Icon from "../components/Icon";
import { t } from "../i18n";

export interface TempPasswordDialogProps {
  username: string;
  password: string;
  onClose(): void;
}

type CopyState = "idle" | "copied" | "manual";

export default function TempPasswordDialog(props: TempPasswordDialogProps) {
  const [copy, setCopy] = createSignal<CopyState>("idle");
  const fieldId = createUniqueId();
  let input!: HTMLInputElement;

  function selectAll() {
    input.focus();
    input.setSelectionRange(0, input.value.length);
  }

  async function copyPassword() {
    try {
      if (!navigator.clipboard) throw new Error("no clipboard");
      await navigator.clipboard.writeText(props.password);
      setCopy("copied");
    } catch {
      selectAll();
      setCopy("manual");
    }
  }

  return (
    <Dialog
      open
      title={t("administrators.tempTitle")}
      onClose={() => props.onClose()}
      footer={
        <Button variant="primary" onClick={() => props.onClose()}>
          {t("administrators.done")}
        </Button>
      }
    >
      <div class="form">
        <p class="dialog-message">{t("administrators.tempIntro", { username: props.username })}</p>
        <div class="temp-password">
          <Field
            ref={input}
            id={fieldId}
            class="field-mono temp-password-field"
            label={t("administrators.tempTitle")}
            value={props.password}
            readOnly
            autocomplete="off"
            spellcheck={false}
            onFocus={() => selectAll()}
          />
          <Button variant="secondary" class="temp-password-copy" data-autofocus onClick={() => void copyPassword()}>
            {t("administrators.copy")}
          </Button>
        </div>
        <div role="status" class="temp-password-status">
          <Show when={copy() === "copied"}>
            <span class="success-text">
              <Icon name="check" size={16} />
              {t("administrators.copied")}
            </span>
          </Show>
          <Show when={copy() === "manual"}>
            <span class="field-hint">{t("administrators.copyManual")}</span>
          </Show>
        </div>
        <p class="notice">
          <Icon name="alert" size={18} />
          <span>{t("administrators.tempOnce")}</span>
        </p>
      </div>
    </Dialog>
  );
}
