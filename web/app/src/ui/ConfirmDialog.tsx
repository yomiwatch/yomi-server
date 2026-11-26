import { createSignal, type JSX } from "solid-js";
import { t } from "../i18n";
import { Button } from "./Button";
import { Dialog } from "./Dialog";
import { ErrorText, failureText } from "./ErrorText";

export interface ConfirmDialogProps {
  title: string;
  body: string;
  confirmLabel: string;
  /** A destructive action: Cancel gets the focus and the button is red. */
  danger?: boolean;
  /** A rejection is shown in the dialog, which stays open; success closes it. */
  onConfirm: () => Promise<void>;
  onClose: () => void;
}

/** A question with Cancel and a confirming button. */
export function ConfirmDialog(props: ConfirmDialogProps): JSX.Element {
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);

  async function confirm() {
    if (busy()) return;
    setBusy(true);
    setError(null);
    try {
      await props.onConfirm();
    } catch (e) {
      setError(failureText(e));
      setBusy(false);
      return;
    }
    props.onClose();
  }

  return (
    <Dialog title={props.title} onClose={props.onClose}>
      <p class="dialog-message">{props.body}</p>
      <ErrorText message={error()} />
      <div class="dialog-actions">
        <Button variant="outline" data-autofocus={props.danger ? "" : undefined} onClick={props.onClose}>
          {t("common.cancel")}
        </Button>
        <Button variant={props.danger ? "danger" : "primary"} disabled={busy()} onClick={() => void confirm()}>
          {props.confirmLabel}
        </Button>
      </div>
    </Dialog>
  );
}
