// The password confirmation before admin changes, while the setting
// adminConfirmPassword is on (see onConfirmationRequired in api/client.ts):
// <PasswordPrompt /> (in App) registers askPassword and shows the dialog
// while a request waits for it. Requests that need it at the same time
// share one dialog.
import { createSignal, createUniqueId, onCleanup, onMount, Show } from "solid-js";
import { ApiError, onConfirmationRequired, toApiError, type AskPassword } from "../api/client";
import { errorText, t } from "../i18n";
import Button from "./Button";
import Dialog from "./Dialog";
import ErrorText from "./ErrorText";
import Field from "./Field";

interface Pending {
  confirm: (password: string) => Promise<void>;
  done: (confirmed: boolean) => void;
  promise: Promise<boolean>;
}

const [pending, setPending] = createSignal<Pending | null>(null);

export const askPassword: AskPassword = (confirm) => {
  const open = pending();
  if (open) return open.promise;
  let resolve!: (confirmed: boolean) => void;
  const promise = new Promise<boolean>((r) => (resolve = r));
  const p: Pending = {
    confirm,
    promise,
    done: (confirmed) => {
      if (pending() === p) setPending(null);
      resolve(confirmed);
    },
  };
  setPending(p);
  return promise;
};

/** Registers askPassword and renders the dialog while it waits. */
export default function PasswordPrompt() {
  onMount(() => onConfirmationRequired(askPassword));
  onCleanup(() => {
    onConfirmationRequired(undefined);
    pending()?.done(false);
  });
  return <Show when={pending()}>{(p) => <PasswordDialog pending={p()} />}</Show>;
}

function PasswordDialog(props: { pending: Pending }) {
  const formId = createUniqueId();
  const [password, setPassword] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | undefined>();

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (busy()) return;
    setBusy(true);
    setError(undefined);
    try {
      await props.pending.confirm(password());
    } catch (err) {
      setBusy(false);
      const ae = toApiError(err);
      setError(ae instanceof ApiError && ae.code === "invalid_credentials" ? t("confirmPassword.wrong") : errorText(ae));
      return;
    }
    props.pending.done(true);
  }

  return (
    <Dialog
      open
      title={t("confirmPassword.title")}
      onClose={() => props.pending.done(false)}
      footer={
        <>
          <Button variant="secondary" onClick={() => props.pending.done(false)}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" type="submit" form={formId} busy={busy()}>
            {t("confirmPassword.confirm")}
          </Button>
        </>
      }
    >
      <form id={formId} class="form" onSubmit={(e) => void submit(e)}>
        <p class="dialog-message">{t("confirmPassword.body")}</p>
        <Field
          label={t("confirmPassword.field")}
          type="password"
          autocomplete="current-password"
          required
          data-autofocus=""
          value={password()}
          onInput={(e) => setPassword(e.currentTarget.value)}
        />
        <ErrorText>{error()}</ErrorText>
      </form>
    </Dialog>
  );
}
