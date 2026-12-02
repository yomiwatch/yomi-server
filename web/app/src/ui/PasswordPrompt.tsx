// The password confirmation before changes to the household and to TVs (see
// api/web.ts): `askPassword` is handed to createWebApi, <PasswordPrompt />
// (in App) shows the dialog while a request waits for it. Requests that need
// it at the same time share one dialog.
import { createSignal, onCleanup, Show, type JSX } from "solid-js";
import { ApiError } from "@yomiwatch/sdk/api/errors";
import type { AskPassword } from "../api/web";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Button } from "./Button";
import { Dialog } from "./Dialog";
import { ErrorText, failureText } from "./ErrorText";
import { Field } from "./Field";

interface Pending {
  confirm: (password: string) => Promise<void>;
  done: (confirmed: boolean) => void;
  promise: Promise<boolean>;
}

const [pending, setPending] = createSignal<Pending | null>(null);

export const askPassword: AskPassword = (confirm) => {
  const open = pending();
  if (open) return open.promise;
  let done!: (confirmed: boolean) => void;
  const promise = new Promise<boolean>((resolve) => (done = resolve));
  const p: Pending = {
    confirm,
    promise,
    done: (confirmed) => {
      if (pending() === p) setPending(null);
      done(confirmed);
    },
  };
  setPending(p);
  return promise;
};

/** Renders the confirmation dialog while askPassword waits. */
export function PasswordPrompt(): JSX.Element {
  // Unmounted while a request waits (the app goes away): it is cancelled.
  onCleanup(() => pending()?.done(false));
  return <Show when={pending()}>{(p) => <PasswordDialog pending={p()} />}</Show>;
}

function PasswordDialog(props: { pending: Pending }): JSX.Element {
  const session = useSession();
  const [password, setPassword] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (busy()) return;
    setBusy(true);
    setError(null);
    try {
      await props.pending.confirm(password());
    } catch (err) {
      setBusy(false);
      if (err instanceof ApiError && err.code === "invalid_credentials") setError(t("confirmPassword.wrong"));
      else if (session.handleAuthError(err)) props.pending.done(false);
      else setError(failureText(err));
      return;
    }
    props.pending.done(true);
  }

  return (
    <Dialog title={t("confirmPassword.title")} onClose={() => props.pending.done(false)}>
      <form class="form" onSubmit={(e) => void submit(e)}>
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
        <ErrorText message={error()} />
        <div class="dialog-actions">
          <Button variant="outline" type="button" onClick={() => props.pending.done(false)}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" type="submit" disabled={busy()}>
            {t("confirmPassword.confirm")}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
