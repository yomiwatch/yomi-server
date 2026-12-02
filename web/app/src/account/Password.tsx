import { createSignal, createUniqueId, type JSX } from "solid-js";
import { ApiError } from "@yomiwatch/sdk/api/errors";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Button } from "../ui/Button";
import { ErrorText, failureText } from "../ui/ErrorText";
import { Field } from "../ui/Field";

export default function Password(): JSX.Element {
  const session = useSession();
  const hintId = createUniqueId();
  const [current, setCurrent] = createSignal("");
  const [next, setNext] = createSignal("");
  const [again, setAgain] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);
  const [done, setDone] = createSignal(false);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (busy()) return;
    setDone(false);
    if (next() !== again()) {
      setError(t("password.mismatch"));
      return;
    }
    setError(null);
    setBusy(true);
    try {
      await session.web.changePassword(current(), next());
      setCurrent("");
      setNext("");
      setAgain("");
      setDone(true);
    } catch (err) {
      // A wrong current password is a 401 like a failed sign-in, but the session stays.
      if (err instanceof ApiError && err.code === "invalid_credentials") setError(t("password.wrongCurrent"));
      else if (!session.handleAuthError(err)) setError(failureText(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section class="account-page">
      <h1>{t("password.title")}</h1>
      <form class="form account-form" onSubmit={(e) => void submit(e)}>
        <Field
          label={t("password.current")}
          type="password"
          autocomplete="current-password"
          required
          value={current()}
          onInput={(e) => setCurrent(e.currentTarget.value)}
        />
        <Field
          label={t("password.new")}
          type="password"
          autocomplete="new-password"
          required
          aria-describedby={hintId}
          value={next()}
          onInput={(e) => setNext(e.currentTarget.value)}
        />
        <p class="field-hint" id={hintId}>
          {t("password.hint")}
        </p>
        <Field
          label={t("password.repeat")}
          type="password"
          autocomplete="new-password"
          required
          value={again()}
          onInput={(e) => setAgain(e.currentTarget.value)}
        />
        <ErrorText message={error()} />
        {done() && (
          <p class="account-done" role="status">
            {t("password.done")}
          </p>
        )}
        <Button type="submit" disabled={busy()}>
          {t("password.save")}
        </Button>
      </form>
    </section>
  );
}
