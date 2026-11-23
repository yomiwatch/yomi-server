// "Are you sure?" for destructive actions. Cancel gets the focus, so a stray
// Enter cancels instead of confirming. Pair it with createAction: pass
// `busy={action.pending()}` and `error={…errorText(action.error())}`, and
// close it yourself when the action succeeded.
import Button from "./Button";
import Dialog from "./Dialog";
import ErrorText from "./ErrorText";
import { t } from "../i18n";

export interface ConfirmDialogProps {
  open: boolean;
  title: string;
  message: string;
  confirmLabel: string;
  /** The label of the button that backs out (default "Cancel"). */
  cancelLabel?: string;
  /** Red confirm button (delete, unpair, sign out everywhere). */
  danger?: boolean;
  /** Shows progress on the confirm button and blocks a second confirm. */
  busy?: boolean;
  /** Translated error from a failed confirm. */
  error?: string;
  onConfirm: () => void;
  onClose: () => void;
}

export default function ConfirmDialog(props: ConfirmDialogProps) {
  return (
    <Dialog
      open={props.open}
      title={props.title}
      onClose={props.onClose}
      footer={
        <>
          <Button variant="secondary" data-autofocus onClick={() => props.onClose()}>
            {props.cancelLabel ?? t("common.cancel")}
          </Button>
          <Button
            variant={props.danger ? "danger" : "primary"}
            class={props.danger ? "btn-solid" : undefined}
            busy={props.busy}
            onClick={() => props.onConfirm()}
          >
            {props.confirmLabel}
          </Button>
        </>
      }
    >
      <p class="dialog-message">{props.message}</p>
      <ErrorText>{props.error}</ErrorText>
    </Dialog>
  );
}
