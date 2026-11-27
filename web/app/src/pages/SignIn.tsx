import { createResource, createSignal, Show, type JSX } from "solid-js";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Button } from "../ui/Button";
import { ErrorText, failureText } from "../ui/ErrorText";
import { Field } from "../ui/Field";
import logoUrl from "../brand/yomi-logo.svg";

export default function SignIn(): JSX.Element {
  const session = useSession();
  const [server] = createResource(() => session.web.serverName().then((s) => s.name, () => ""));
  const [username, setUsername] = createSignal("");
  const [password, setPassword] = createSignal("");
  const [stay, setStay] = createSignal(true);
  const [error, setError] = createSignal<string | null>(null);
  const [busy, setBusy] = createSignal(false);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (busy()) return;
    setBusy(true);
    setError(null);
    try {
      // On success the status changes and the router moves on.
      await session.signIn(username().trim(), password(), stay());
    } catch (err) {
      setPassword("");
      setError(failureText(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div class="page signin">
      {/* The wordmark and, next to it behind a thin line, the server's name. */}
      <div class="brand brand-row">
        <img class="logo logo-brand" src={logoUrl} alt="Yomi" />
        <Show when={server()}>
          {(name) => (
            <>
              <span class="brand-divider" aria-hidden="true" />
              <span class="brand-server">{name()}</span>
            </>
          )}
        </Show>
      </div>
      <main class="card">
        <header class="card-head">
          <h1>{t("signin.title")}</h1>
          <p>
            <span class="only-desktop">{t("signin.sub.desktop")}</span>
            <span class="only-mobile">{t("signin.sub.mobile")}</span>
          </p>
        </header>
        <form class="form" onSubmit={submit}>
          <Field
            label={t("signin.username")}
            autocomplete="username"
            autocapitalize="none"
            spellcheck={false}
            required
            value={username()}
            onInput={(e) => setUsername(e.currentTarget.value)}
          />
          <Field
            label={t("signin.password")}
            type="password"
            autocomplete="current-password"
            required
            value={password()}
            onInput={(e) => setPassword(e.currentTarget.value)}
          />
          <label class="check">
            <input type="checkbox" checked={stay()} onChange={(e) => setStay(e.currentTarget.checked)} />
            {t("signin.stay")}
          </label>
          <ErrorText message={error()} />
          <Button type="submit" disabled={busy()}>
            {t("signin.submit")}
          </Button>
        </form>
      </main>
    </div>
  );
}
