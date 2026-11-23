// "Discard changes?" before unsaved input is lost: when a dialog is closed
// (Escape, Cancel, the close button) or the page is left (a link, Back) while
// `dirty()` is true. Create it in the component that owns the input, call
// `close()` instead of closing directly, and render `confirm` once:
//
//   const guard = createDiscardGuard(dirty, () => props.onClose());
//   <Dialog onClose={guard.close} …>…</Dialog>
//   {guard.confirm}
//
// Closing after a successful save goes around the guard (call onClose
// itself). Leaving because the session ended or on sign-out is not held up.
import { useBeforeLeave } from "@solidjs/router";
import { createSignal, type Accessor, type JSX } from "solid-js";
import { auth } from "../auth";
import { t } from "../i18n";
import ConfirmDialog from "./ConfirmDialog";

export interface DiscardGuard {
  /** Discards at once when nothing changed, else asks first. */
  close: () => void;
  /** The confirmation; put it in the component's output once. */
  confirm: JSX.Element;
}

/**
 * Guards `dirty()` input: `close()` and leaving the route ask first while it
 * is true. `discard` runs when the input is given up through `close()` (e.g.
 * the dialog's onClose); leaving the route just goes on.
 */
export function createDiscardGuard(dirty: Accessor<boolean>, discard: () => void = () => {}): DiscardGuard {
  // What happens on "Discard" while the question is open.
  const [pending, setPending] = createSignal<{ go: () => void }>();

  function close() {
    if (dirty()) setPending({ go: discard });
    else discard();
  }

  useBeforeLeave((e) => {
    // Sign-out and an expired session lead away regardless.
    if (e.defaultPrevented || !dirty() || auth().status !== "signedIn") return;
    e.preventDefault();
    setPending({ go: () => e.retry(true) });
  });

  const confirm = (
    <ConfirmDialog
      open={pending() !== undefined}
      title={t("discard.title")}
      message={t("discard.message")}
      confirmLabel={t("discard.confirm")}
      cancelLabel={t("discard.keep")}
      danger
      onConfirm={() => {
        const p = pending();
        setPending(undefined);
        p?.go();
      }}
      onClose={() => setPending(undefined)}
    />
  );

  return { close, confirm };
}
