// First start, step 1: the first administrator. The server is called Yomi
// (renamed in Settings → General); the languages are the next step. On
// success the guard moves on to /setup/languages.
import { createSignal } from "solid-js";
import { completeSetup } from "../auth";
import AuthFrame from "../components/AuthFrame";
import Button from "../components/Button";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import { createAction } from "../forms";
import { errorText, lang, t } from "../i18n";

/** Minimum password length (the server's rule for every account; docs/api.md `password_too_short`). */
const minPasswordLength = 10;

/** Client-side checks of a new password and its repeat; translated errors. */
function checkNewPassword(password: string, repeat: string): { password?: string; repeat?: string } {
  if (password.length < minPasswordLength) return { password: t("errors.password_too_short") };
  if (password !== repeat) return { repeat: t("password.mismatch") };
  return {};
}

// Server errors shown at a field; others go below the form.
const fieldOf: Record<string, "username" | "password"> = {
  invalid_username: "username",
  password_too_short: "password",
  password_too_long: "password",
};

export default function SetupAccount() {
  const [username, setUsername] = createSignal("");
  const [password, setPassword] = createSignal("");
  const [repeat, setRepeat] = createSignal("");
  const [checks, setChecks] = createSignal<{ password?: string; repeat?: string }>({});
  const action = createAction(completeSetup);

  const serverError = (field: string) => {
    const e = action.error();
    return e && fieldOf[e.code] === field ? errorText(e) : undefined;
  };
  const otherError = () => {
    const e = action.error();
    return e && !fieldOf[e.code] ? errorText(e) : undefined;
  };

  function submit(e: SubmitEvent) {
    e.preventDefault();
    const c = checkNewPassword(password(), repeat());
    setChecks(c);
    if (c.password || c.repeat) return;
    void action.run(username().trim(), password(), lang());
  }

  return (
    <AuthFrame step={1} wide title={t("setup.title")} intro={t("setup.intro")} note={t("setup.note")}>
      <form class="form auth-form" onSubmit={submit} novalidate>
        <Field
          label={t("setup.username")}
          hint={t("setup.usernameHint")}
          autocomplete="username"
          autocapitalize="none"
          spellcheck={false}
          required
          maxLength={32}
          value={username()}
          onInput={(e) => setUsername(e.currentTarget.value)}
          error={serverError("username")}
        />
        <Field
          label={t("setup.password")}
          hint={t("setup.passwordHint")}
          type="password"
          autocomplete="new-password"
          required
          value={password()}
          onInput={(e) => setPassword(e.currentTarget.value)}
          error={checks().password ?? serverError("password")}
        />
        <Field
          label={t("setup.repeat")}
          type="password"
          autocomplete="new-password"
          required
          value={repeat()}
          onInput={(e) => setRepeat(e.currentTarget.value)}
          error={checks().repeat}
        />
        <ErrorText reserve>{otherError()}</ErrorText>
        <Button type="submit" variant="primary" class="btn-block" busy={action.pending()}>
          {t("setup.submit")}
        </Button>
      </form>
    </AuthFrame>
  );
}
