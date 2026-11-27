// Shown to a user whose password was reset: nothing else works until they
// choose their own. The guard then carries on to ?next= or the normal flow.
import { createSignal, createUniqueId, type JSX } from "solid-js";
import { ApiError } from "@core/api/errors";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Button } from "../ui/Button";
import { ErrorText, failureText } from "../ui/ErrorText";
import { Field } from "../ui/Field";
import { Mark } from "../ui/Mark";

export default function NewPassword(): JSX.Element {
  const session = useSession();
  const hintId = createUniqueId();
  const [current, setCurrent] = createSignal("");
  const [next, setNext] = createSignal("");
  const [again, setAgain] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (busy()) return;
    if (next() !== again()) {
      setError(t("password.mismatch"));
      return;
    }
    setError(null);
    setBusy(true);
    try {
      await session.web.changePassword(current(), next());
      // The flag is cleared: start() reloads the session and the guard moves on.
      await session.start();
    } catch (err) {
      if (err instanceof ApiError && err.code === "invalid_credentials") setError(t("password.wrongCurrent"));
      else if (!session.handleAuthError(err)) setError(failureText(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div class="page signin">
      <div class="brand">
        <Mark class="brand-mark" />
        <div class="brand-text">
          <span class="brand-name">Yomi</span>
        </div>
      </div>
      <main class="card">
        <header class="card-head">
          <h1>{t("newpw.title")}</h1>
          <p>{t("newpw.intro")}</p>
        </header>
        <form class="form" onSubmit={(e) => void submit(e)}>
          <Field
            label={t("newpw.current")}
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
          <Button type="submit" disabled={busy()}>
            {t("password.save")}
          </Button>
        </form>
        <div class="aside">
          <Button variant="outline" onClick={() => void session.signOut()}>
            {t("common.signOut")}
          </Button>
        </div>
      </main>
    </div>
  );
}
