import { createResource, createSignal, type JSX } from "solid-js";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Button } from "../ui/Button";
import { ErrorText, failureText } from "../ui/ErrorText";
import { Field } from "../ui/Field";
import { Mark } from "../ui/Mark";

export default function SignIn(): JSX.Element {
  const session = useSession();
  const [server] = createResource(() => session.web.serverName().then((s) => s.name, () => ""));
  const [username, setUsername] = createSignal("");
  const [password, setPassword] = createSignal("");
  const [stay, setStay] = createSignal(false);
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
      <div class="brand">
        <Mark class="brand-mark" />
        <div class="brand-text">
          <span class="brand-name">Yomi</span>
          <span class="brand-server">{server() ?? ""}</span>
        </div>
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
        <div class="aside">
          <p>
            <strong>{t("signin.invite.title")}</strong> {t("signin.invite.body")}
          </p>
          <p>
            <strong>{t("signin.forgot.title")}</strong> {t("signin.forgot.body")}
          </p>
        </div>
      </main>
    </div>
  );
}
